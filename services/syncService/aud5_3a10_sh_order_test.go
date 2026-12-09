package syncServices

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/tcpip"
)

// AUD5-3A-10, X-2: the sh handler checks that it asked the peer for headers
// before it decodes a single one; an unsolicited batch - a late answer
// included - is dropped without a charge.

// countShCharges counts every sync charge (the penalizePeer,
// penalizeBatchSource and penalizeForkSource seams) for the test.
func countShCharges(t *testing.T) *int {
	t.Helper()
	n := 0
	savedPeer, savedBatch, savedFork := penalizePeer, penalizeBatchSource, penalizeForkSource
	penalizePeer = func([4]byte) { n++ }
	penalizeBatchSource = func([4]byte) { n++ }
	penalizeForkSource = func([4]byte) { n++ }
	t.Cleanup(func() { penalizePeer, penalizeBatchSource, penalizeForkSource = savedPeer, savedBatch, savedFork })
	return &n
}

// rawSh is an sh message with the given index and header items as they are,
// so a header item can be bytes that decode to nothing.
func rawSh(indices []int64, headers [][]byte) []byte {
	m := message.TransactionsMessage{
		BaseMessage:       message.BaseMessage{Head: []byte("sh"), ChainID: common.GetChainID()},
		TransactionsBytes: map[[2]byte][][]byte{},
	}
	for _, i := range indices {
		m.TransactionsBytes[[2]byte{'I', 'H'}] = append(m.TransactionsBytes[[2]byte{'I', 'H'}], common.GetByteInt64(i))
	}
	m.TransactionsBytes[[2]byte{'H', 'V'}] = headers
	return m.GetBytes()
}

func TestUnsolicitedShNotDecoded(t *testing.T) {
	withChainAt30(t)
	charges := countShCharges(t)
	peer := [4]byte{198, 51, 100, 10}
	clearHeaderRequests(peer)
	before := shHeadersDecoded.Load()

	OnMessage(peer, rawSh([]int64{31, 32}, [][]byte{{0xDE, 0xAD}, {0xBE, 0xEF}}))

	if got := shHeadersDecoded.Load() - before; got != 0 {
		t.Fatalf("an unsolicited sh had %d header(s) decoded; it must be dropped before any decode", got)
	}
	if *charges != 0 {
		t.Fatalf("an unsolicited sh charged its peer %d time(s)", *charges)
	}
	assertChainIntact(t, 30)
}

// Review Focus 5: an honest answer arriving after its request's TTL is
// dropped as unsolicited - never charged.
func TestLateShAnswerNotCharged(t *testing.T) {
	chain := withChainAt30(t)
	charges := countShCharges(t)
	peer := [4]byte{198, 51, 100, 11}
	clearHeaderRequests(peer)
	t.Cleanup(func() { clearHeaderRequests(peer) })
	addHeaderRequest(peer, headerRequest{from: 30, to: 40, at: time.Now().Add(-headerRequestTTL - time.Second)})
	next := unsignedTestBlock(t, 31, chain[30].BlockHash, 1_000_000_000, 31*150000)
	before := shHeadersDecoded.Load()

	OnMessage(peer, shMessage([]int64{30, 31}, []blocks.Block{chain[30], next}))

	if *charges != 0 {
		t.Fatalf("a late sh answer charged its peer %d time(s)", *charges)
	}
	if got := shHeadersDecoded.Load() - before; got != 0 {
		t.Fatalf("a late sh answer had %d header(s) decoded", got)
	}
	assertChainIntact(t, 30)
}

// The answer to a live request is decoded and applied as before.
func TestSolicitedShStillApplies(t *testing.T) {
	r := syncWiredRun(t, 3)
	before := shHeadersDecoded.Load()
	syncAbove(t, r, 0, 3) // fails unless the node reaches P+3
	if got := shHeadersDecoded.Load() - before; got != 4 {
		t.Fatalf("a solicited batch of 4 headers had %d decoded", got)
	}
	r.CheckTip(t, "synced")
}

// The empty/mismatched-count charge is unchanged, and it needs no decode.
func TestMismatchedShStillChargedWithoutDecode(t *testing.T) {
	withChainAt30(t)
	charges := countShCharges(t)
	peer := [4]byte{198, 51, 100, 12}
	clearHeaderRequests(peer)
	before := shHeadersDecoded.Load()

	OnMessage(peer, rawSh([]int64{31, 32}, [][]byte{{0xDE, 0xAD}}))

	if *charges != 1 {
		t.Fatalf("a sh with 2 indices and 1 header charged %d time(s), want 1", *charges)
	}
	if got := shHeadersDecoded.Load() - before; got != 0 {
		t.Fatalf("a mismatched sh had %d header(s) decoded", got)
	}
}

// The request record is bounded per peer (maxOutstandingHeaderRequests) and
// in total (maxHeaderRequestPeers): expired records go first, then the peer
// whose newest request is the oldest.
func TestHeaderRequestRecordBound(t *testing.T) {
	pendingHeaderRequestsMutex.Lock()
	saved := pendingHeaderRequests
	pendingHeaderRequests = map[[4]byte][]headerRequest{}
	pendingHeaderRequestsMutex.Unlock()
	savedConnected := syncConnectedPeers
	syncConnectedPeers = func() map[[4]byte]bool { return nil } // none connected: stalest out
	t.Cleanup(func() {
		syncConnectedPeers = savedConnected
		pendingHeaderRequestsMutex.Lock()
		pendingHeaderRequests = saved
		pendingHeaderRequestsMutex.Unlock()
	})
	peerN := func(i int) [4]byte { return [4]byte{198, 18, byte(i >> 8), byte(i)} }

	// Per peer: the oldest of five goes.
	for i := 0; i < maxOutstandingHeaderRequests+1; i++ {
		recordHeaderRequest(peerN(0), int64(i), int64(i)+20)
	}
	pendingHeaderRequestsMutex.Lock()
	if n := len(pendingHeaderRequests[peerN(0)]); n != maxOutstandingHeaderRequests {
		t.Fatalf("one peer holds %d requests, want %d", n, maxOutstandingHeaderRequests)
	}
	pendingHeaderRequestsMutex.Unlock()

	// In total: one peer more than the bound, the stalest peer evicted.
	for i := 1; i <= maxHeaderRequestPeers; i++ {
		addHeaderRequest(peerN(i), headerRequest{from: 1, to: 20, at: time.Now().Add(time.Duration(i) * time.Millisecond)})
	}
	pendingHeaderRequestsMutex.Lock()
	n := len(pendingHeaderRequests)
	_, firstKept := pendingHeaderRequests[peerN(0)]
	_, lastKept := pendingHeaderRequests[peerN(maxHeaderRequestPeers)]
	pendingHeaderRequestsMutex.Unlock()
	if n != maxHeaderRequestPeers {
		t.Fatalf("%d peers hold request records, want the bound %d", n, maxHeaderRequestPeers)
	}
	if firstKept || !lastKept {
		t.Fatalf("eviction kept the stalest peer (%v) or dropped the newest (%v)", firstKept, !lastKept)
	}

	// Expired records go before any live one.
	pendingHeaderRequestsMutex.Lock()
	pendingHeaderRequests[peerN(5)] = []headerRequest{{from: 1, to: 20, at: time.Now().Add(-headerRequestTTL - time.Second)}}
	pendingHeaderRequestsMutex.Unlock()
	recordHeaderRequest(peerN(9999), 1, 20)
	pendingHeaderRequestsMutex.Lock()
	_, expiredKept := pendingHeaderRequests[peerN(5)]
	_, liveKept := pendingHeaderRequests[peerN(1)]
	n = len(pendingHeaderRequests)
	pendingHeaderRequestsMutex.Unlock()
	if expiredKept || !liveKept || n != maxHeaderRequestPeers {
		t.Fatalf("expired kept %v, stalest live kept %v, %d peers", expiredKept, liveKept, n)
	}
}

// Fix round 1: the request's TTL covers the slowest answer the transport
// lets an honest peer deliver - a MaxMsgSizeSync frame at the sender's
// deadline plus the receiver's slack - with a margin for the queues.
func TestHeaderRequestTTLCoversSlowestFrame(t *testing.T) {
	frame := tcpip.FrameDeliveryBound(int64(common.MaxMsgSizeSync))
	if headerRequestTTL < frame+headerRequestTTLMargin {
		t.Fatalf("headerRequestTTL %v is below the frame bound %v plus the margin %v", headerRequestTTL, frame, headerRequestTTLMargin)
	}
	if headerRequestTTL < 7*time.Minute {
		t.Fatalf("headerRequestTTL %v, want at least 7 min", headerRequestTTL)
	}
}

// An honest answer arriving 5 minutes after its request is accepted and
// decoded.
func TestShAnswerAfterFiveMinutesAccepted(t *testing.T) {
	chain := withChainAt30(t)
	countShCharges(t)
	peer := [4]byte{198, 51, 100, 13}
	clearHeaderRequests(peer)
	t.Cleanup(func() { clearHeaderRequests(peer) })
	addHeaderRequest(peer, headerRequest{from: 30, to: 40, at: time.Now().Add(-5 * time.Minute)})
	before := shHeadersDecoded.Load()

	OnMessage(peer, shMessage([]int64{29, 30}, []blocks.Block{chain[29], chain[30]}))

	if got := shHeadersDecoded.Load() - before; got != 0 {
		// [29, 30] is not inside [30, 40]: refused, the record stays.
		t.Fatalf("a batch outside the request was decoded (%d)", got)
	}
	OnMessage(peer, shMessage([]int64{30}, []blocks.Block{chain[30]}))
	if got := shHeadersDecoded.Load() - before; got != 1 {
		t.Fatalf("an answer 5 minutes after its request had %d header(s) decoded, want 1 (accepted)", got)
	}
}

// A pending record never holds back the next request to the same peer: a
// lost request is asked again after headerRequestMinInterval, as before the
// TTL grew.
func TestReAskAfterLostRequestNotDelayedByTTL(t *testing.T) {
	withChainAt30(t)
	ch := withSyncSendChannel(t)
	peer := [4]byte{198, 51, 100, 14}
	clearHeaderRequests(peer)
	t.Cleanup(func() { clearHeaderRequests(peer) })
	withFreshMissingTx(t)
	lastHeaderRequestMutex.Lock()
	lastHeaderRequest[peer] = headerRequestMark{at: time.Now().Add(-headerRequestMinInterval - 100*time.Millisecond)}
	lastHeaderRequestMutex.Unlock()
	t.Cleanup(func() {
		lastHeaderRequestMutex.Lock()
		delete(lastHeaderRequest, peer)
		lastHeaderRequestMutex.Unlock()
	})
	// The lost request: recorded, never answered.
	recordHeaderRequest(peer, 30, 50)

	SendGetHeaders(peer, 50)

	select {
	case <-ch:
	default:
		t.Fatal("a pending record held back the re-ask after headerRequestMinInterval")
	}
	pendingHeaderRequestsMutex.Lock()
	n := len(pendingHeaderRequests[peer])
	pendingHeaderRequestsMutex.Unlock()
	if n != 2 {
		t.Fatalf("%d records after the re-ask, want 2", n)
	}
}

// A full table evicts a peer with no live sync connection before the
// stalest connected one (whose large answer may be in flight).
func TestHeaderRequestEvictionPrefersDisconnected(t *testing.T) {
	pendingHeaderRequestsMutex.Lock()
	saved := pendingHeaderRequests
	pendingHeaderRequests = map[[4]byte][]headerRequest{}
	pendingHeaderRequestsMutex.Unlock()
	savedConnected := syncConnectedPeers
	stalest, idle := [4]byte{198, 19, 0, 1}, [4]byte{198, 19, 0, 2}
	syncConnectedPeers = func() map[[4]byte]bool {
		m := map[[4]byte]bool{}
		for i := 0; i <= maxHeaderRequestPeers; i++ {
			if a := ([4]byte{198, 19, byte(i >> 8), byte(i)}); a != idle {
				m[a] = true
			}
		}
		return m
	}
	t.Cleanup(func() {
		syncConnectedPeers = savedConnected
		pendingHeaderRequestsMutex.Lock()
		pendingHeaderRequests = saved
		pendingHeaderRequestsMutex.Unlock()
	})
	now := time.Now()
	for i := 1; i <= maxHeaderRequestPeers; i++ {
		addHeaderRequest([4]byte{198, 19, byte(i >> 8), byte(i)}, headerRequest{from: 1, to: 20, at: now.Add(time.Duration(i) * time.Millisecond)})
	}
	addHeaderRequest([4]byte{198, 19, 1, 1}, headerRequest{from: 1, to: 20, at: now.Add(time.Second)})
	pendingHeaderRequestsMutex.Lock()
	_, stalestKept := pendingHeaderRequests[stalest]
	_, idleKept := pendingHeaderRequests[idle]
	n := len(pendingHeaderRequests)
	pendingHeaderRequestsMutex.Unlock()
	if !stalestKept || idleKept || n != maxHeaderRequestPeers {
		t.Fatalf("stalest connected kept %v, disconnected kept %v, %d peers", stalestKept, idleKept, n)
	}
}

func TestSolicitedHeaderIndicesMustBeConsecutive(t *testing.T) {
	r := syncWiredRun(t, 3)
	from := common.GetHeight()
	anchor, err := blocks.LoadBlock(from)
	if err != nil {
		t.Fatal(err)
	}
	peer := requestedPeer
	headers := append([]blocks.Block{anchor}, r.Above...)
	for _, indices := range [][]int64{{from, from + 2, from + 1, from + 3}, {from, from + 1, from + 1, from + 3}} {
		calls := 0
		original := penalizePeer
		penalizePeer = func([4]byte) { calls++ }
		func() {
			defer func() { penalizePeer = original }()
			recordHeaderRequest(peer, from, from+3)
			OnMessage(peer, shMessage(indices, headers))
		}()
		if calls != 1 || common.GetHeight() != from {
			t.Fatalf("indices %v, charges %d, height %d", indices, calls, common.GetHeight())
		}
	}
}
