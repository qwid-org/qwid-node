package nonceServices

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/tcpip"
)

// AUD5-3B-FINAL C1 (ruling R18): a producer applies its own block only in
// the `bl` handler. Stage 3B removed the node's own dial on the nonce topic
// (handshake v2 refuses our key there), which used to bring the block back
// to it; the block now travels to this node over the self-nonce link, the
// one that already carries its own nonces.

// selfIPForOwnBlock is this node's self-nonce address in these tests.
var selfIPForOwnBlock = [4]byte{127, 0, 0, 1}

// frameReader collects the frames written to one end of a pipe: their
// bodies, decoded from the length-prefixed wire format.
type frameReader struct {
	mu     sync.Mutex
	bodies [][]byte
}

func readFrames(t *testing.T, conn net.Conn) *frameReader {
	t.Helper()
	fr := &frameReader{}
	go func() {
		for {
			hdr := make([]byte, 8)
			if _, err := io.ReadFull(conn, hdr); err != nil {
				return
			}
			if !bytes.Equal(hdr[:4], common.MessageInitialization[:]) {
				return
			}
			body := make([]byte, binary.BigEndian.Uint32(hdr[4:]))
			if _, err := io.ReadFull(conn, body); err != nil {
				return
			}
			fr.mu.Lock()
			fr.bodies = append(fr.bodies, body)
			fr.mu.Unlock()
		}
	}()
	return fr
}

// blocks returns the bodies of the `bl` messages received so far.
func (fr *frameReader) blocks() [][]byte {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	var out [][]byte
	for _, b := range fr.bodies {
		if ok, m := message.CheckValidMessage(b); ok && string(m.GetHead()) == "bl" {
			out = append(out, b)
		}
	}
	return out
}

// waitBlocks waits until fr holds want `bl` messages (or the timeout).
func (fr *frameReader) waitBlocks(want int, timeout time.Duration) [][]byte {
	deadline := time.Now().Add(timeout)
	for {
		got := fr.blocks()
		if len(got) >= want || time.Now().After(deadline) {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// sendPath registers a pipe as the send path under key on topic and
// returns the reader of its far end.
func sendPath(t *testing.T, topic [2]byte, key [4]byte) *frameReader {
	t.Helper()
	near, far := net.Pipe()
	remove := tcpip.ConnectForTest(topic, key, near)
	t.Cleanup(func() { remove(); far.Close() })
	return readFrames(t, far)
}

// withSendLoops gives the nonce and self-nonce send channels of this test
// their own LoopSend (the node's InitNonceService does the same).
func withSendLoops(t *testing.T) {
	t.Helper()
	services.SendMutexNonce.Lock()
	savedNonce, savedSelf := services.SendChanNonce, services.SendChanSelfNonce
	services.SendChanNonce = make(chan []byte, 100)
	services.SendChanSelfNonce = make(chan []byte, 100)
	nonceChan, selfChan := services.SendChanNonce, services.SendChanSelfNonce
	services.SendMutexNonce.Unlock()
	go tcpip.LoopSend(nonceChan, tcpip.NonceTopic)
	go tcpip.LoopSend(selfChan, tcpip.SelfNonceTopic)
	savedIP := tcpip.MyIPSelfNonce
	tcpip.MyIPSelfNonce = selfIPForOwnBlock
	t.Cleanup(func() {
		tcpip.MyIPSelfNonce = savedIP
		services.SendMutexNonce.Lock()
		services.SendChanNonce, services.SendChanSelfNonce = savedNonce, savedSelf
		services.SendMutexNonce.Unlock()
	})
}

// TestOwnBlockReachesThisNodeWithoutNoncePeers: a lone validator - no peer
// on the nonce topic - still gets its own block back over the self-nonce
// link, and the `bl` handler applies it.
func TestOwnBlockReachesThisNodeWithoutNoncePeers(t *testing.T) {
	c, charges := wiredNode(t)
	withSendLoops(t)
	if n := len(tcpip.GetPeersConnected(tcpip.NonceTopic)); n != 0 {
		t.Fatalf("setup: %d nonce-topic peer(s) registered", n)
	}
	self := sendPath(t, tcpip.SelfNonceTopic, selfIPForOwnBlock)
	h := c.Tip.GetHeader().Height
	bl := liveNext(t, c)
	n := countLive(t)

	services.BroadcastBlock(bl)

	got := self.waitBlocks(1, 5*time.Second)
	if len(got) != 1 {
		t.Fatalf("own block delivered %d time(s) on the self-nonce link, want 1", len(got))
	}
	// The receiving end of the link hands the frame to OnMessage.
	OnMessage(selfIPForOwnBlock, got[0])
	if n.funds != 1 || common.GetHeight() != h+1 {
		t.Fatalf("own block not applied (funds calls %d, height %d, want %d)", n.funds, common.GetHeight(), h+1)
	}
	if *charges != 0 {
		t.Fatalf("own address charged %d time(s)", *charges)
	}
}

// TestOwnBlockToEachPeerOnceAndToSelfOnce: with peers, each peer gets the
// block once on the nonce topic and this node once on the self-nonce link;
// a second copy at a height already held is ignored.
func TestOwnBlockToEachPeerOnceAndToSelfOnce(t *testing.T) {
	c, charges := wiredNode(t)
	withSendLoops(t)
	peerA, peerB := [4]byte{198, 51, 100, 41}, [4]byte{198, 51, 100, 42}
	a := sendPath(t, tcpip.NonceTopic, peerA)
	b := sendPath(t, tcpip.NonceTopic, peerB)
	self := sendPath(t, tcpip.SelfNonceTopic, selfIPForOwnBlock)
	h := c.Tip.GetHeader().Height
	bl := liveNext(t, c)
	n := countLive(t)

	services.BroadcastBlock(bl)

	gotSelf := self.waitBlocks(1, 5*time.Second)
	a.waitBlocks(1, 5*time.Second)
	b.waitBlocks(1, 5*time.Second)
	time.Sleep(300 * time.Millisecond) // a duplicate would have arrived by now
	for name, fr := range map[string]*frameReader{"peer A": a, "peer B": b, "self": self} {
		if got := len(fr.blocks()); got != 1 {
			t.Errorf("%s got the block %d time(s), want 1", name, got)
		}
	}
	if len(gotSelf) == 0 {
		t.FailNow()
	}
	OnMessage(selfIPForOwnBlock, gotSelf[0])
	OnMessage(selfIPForOwnBlock, gotSelf[0]) // a second copy: height already held
	if n.funds != 1 || common.GetHeight() != h+1 {
		t.Fatalf("own block applied %d time(s), height %d, want once at %d", n.funds, common.GetHeight(), h+1)
	}
	if n.resets != 0 || *charges != 0 {
		t.Fatalf("resets %d, charges %d", n.resets, *charges)
	}
	// The `bl` handler sends no block on: nothing echoes it to the peers.
	time.Sleep(200 * time.Millisecond)
	if len(a.blocks()) != 1 || len(b.blocks()) != 1 {
		t.Fatalf("applying the block sent it on (peer A %d, peer B %d)", len(a.blocks()), len(b.blocks()))
	}
}
