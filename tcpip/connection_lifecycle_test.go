package tcpip

import (
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

func resetConnectionLifecycleTestState(topic [2]byte, ip [4]byte) {
	PeersMutex.Lock()
	if conn := tcpConnections[topic][ip]; conn != nil {
		_ = conn.Close()
	}
	delete(tcpConnections[topic], ip)
	delete(acceptedConnections[topic], ip)
	if oc := outboundConns[topic][ip]; oc != nil {
		_ = oc.Close()
	}
	delete(outboundConns[topic], ip)
	var key [6]byte
	copy(key[:2], topic[:])
	copy(key[2:], ip[:])
	delete(peersConnected, key)
	PeersMutex.Unlock()
	endDial(topic, ip)
}

func TestPublishAcceptedConnDoesNotCloseOutboundReceiveStream(t *testing.T) {
	topic := SyncTopic
	ip := [4]byte{10, 20, 30, 40}
	resetConnectionLifecycleTestState(topic, ip)
	t.Cleanup(func() { resetConnectionLifecycleTestState(topic, ip) })

	outbound, outboundPeer := net.Pipe()
	accepted, acceptedPeer := net.Pipe()
	defer outboundPeer.Close()
	defer acceptedPeer.Close()

	PeersMutex.Lock()
	tcpConnections[topic][ip] = outbound
	PeersMutex.Unlock()
	publishAcceptedConn(topic, ip, common.Address{}, accepted)

	// The outbound side remains the subscriber's receive stream even though the
	// accepted side replaced it as the LoopSend target.
	assertPipeWorks(t, outbound, outboundPeer)
	PeersMutex.RLock()
	got := tcpConnections[topic][ip]
	PeersMutex.RUnlock()
	if got != accepted {
		t.Fatal("accepted connection must become the send target")
	}
}

func assertPipeWorks(t *testing.T, writer, reader net.Conn) {
	t.Helper()
	_ = writer.SetWriteDeadline(time.Now().Add(time.Second))
	_ = reader.SetReadDeadline(time.Now().Add(time.Second))
	done := make(chan error, 1)
	go func() {
		buf := make([]byte, 1)
		_, err := reader.Read(buf)
		done <- err
	}()
	if _, err := writer.Write([]byte{1}); err != nil {
		t.Fatalf("connection was unexpectedly closed: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("peer could not read: %v", err)
	}
}

// A recycle must terminate the outbound receive loop's stream even when that
// stream is NOT the registered send path (an accepted connection occupied
// tcpConnections at dial time). Before this, the receive loop survived a
// recycle on its healthy old stream, kept holding the dialing-dedup slot, and
// every fresh dial died with "connection already active or pending" — leaving
// the topic with no send path at all.
func TestRecycleClosesUnregisteredOutboundReceiveStream(t *testing.T) {
	topic := TransactionTopic
	ip := [4]byte{10, 20, 30, 42}
	resetConnectionLifecycleTestState(topic, ip)
	t.Cleanup(func() { resetConnectionLifecycleTestState(topic, ip) })

	outbound, outboundPeer := net.Pipe()
	accepted, _ := net.Pipe()
	defer outboundPeer.Close()

	publishAcceptedConn(topic, ip, common.Address{}, accepted)
	PeersMutex.Lock()
	if _, ok := outboundConns[topic]; !ok {
		outboundConns[topic] = make(map[[4]byte]net.Conn)
	}
	outboundConns[topic][ip] = outbound
	PeersMutex.Unlock()

	RecycleTopicConnection(topic, RefOf(ip))

	// The outbound stream must now be closed: a read on its peer end returns
	// an error instead of blocking on a healthy pipe.
	_ = outboundPeer.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 1)
	if _, err := outboundPeer.Read(buf); err == nil {
		t.Fatal("outbound receive stream must be closed by the recycle")
	} else if nerr, ok := err.(net.Error); ok && nerr.Timeout() {
		t.Fatal("outbound receive stream still open after recycle (read timed out instead of failing)")
	}
	PeersMutex.RLock()
	_, still := outboundConns[topic][ip]
	PeersMutex.RUnlock()
	if still {
		t.Fatal("recycle must unregister the outbound receive stream")
	}
	// Drain the reconnect notification so other tests see a clean channel.
	select {
	case <-ChanPeer:
	case <-time.After(time.Second):
		t.Fatal("recycle must push a reconnect notification")
	}
}

func TestBeginDialDeduplicatesTopicAndIP(t *testing.T) {
	topic := SyncTopic
	ip := [4]byte{10, 20, 30, 41}
	endDial(topic, ip)
	if beginDial(topic, ip) != "" {
		t.Fatal("first dial should be admitted")
	}
	if beginDial(topic, ip) == "" {
		t.Fatal("parallel duplicate dial should be rejected")
	}
	endDial(topic, ip)
	if beginDial(topic, ip) != "" {
		t.Fatal("dial should be admitted after previous lifecycle ends")
	}
	endDial(topic, ip)
}

// Stage 3B: only a signature that does not verify under the presented key
// and an oversized handshake frame charge the peer, matched by type, never by
// the text of an error.
func TestHandshakePenaltyOnlyForSignatureAndOversize(t *testing.T) {
	for _, err := range []error{
		fmt.Errorf("handshake: responder: %w", ErrHandshakeSignature),
		fmt.Errorf("handshake: %w: 16385 > 16384", ErrHandshakeFrameTooLarge),
	} {
		if !handshakePenalised(err) {
			t.Fatalf("%v must charge the peer", err)
		}
	}
	for _, err := range []error{
		nil,
		io.EOF,
		errors.New("read: connection reset by peer"),
		errors.New("handshake: responder signature invalid"), // text alone charges nobody
		errors.New("handshake: frame length 99999 exceeds max 1024"),
		fmt.Errorf("x: %w", ErrHandshakeVersion),
		fmt.Errorf("x: %w", ErrHandshakeTopic),
		fmt.Errorf("x: %w", ErrHandshakeNetwork),
		fmt.Errorf("x: %w", ErrHandshakeKEM),
		fmt.Errorf("x: %w", ErrHandshakeSelf),
		fmt.Errorf("x: %w", ErrHandshakeNotSelf),
		fmt.Errorf("x: %w", ErrHandshakeMalformed),
		fmt.Errorf("x: %w", ErrHandshakeNoChainTag),
	} {
		if handshakePenalised(err) {
			t.Fatalf("%v must not charge the peer", err)
		}
	}
}
