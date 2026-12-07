package syncServices

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/services/transactionServices"
)

// Stage 3B task 7 (design section 5 items 3 and 7): an empty sh ends the
// catch-up grace only for a request made at or after the grace opened, and a
// header request is recorded - request record, throttle - only when its
// frame entered the peer's send queue.

// withGraceOpenedBy applies one verified batch from requestedPeer that opens
// the catch-up grace, and returns the grace's start (the record clock, which
// the test does not advance). The handler's own follow-up request is left in
// place.
func withGraceOpenedBy(t *testing.T) (start time.Time, out chan []byte) {
	start, out, _, _ = withGraceAndChain(t)
	return start, out
}

// withGraceAndChain is withGraceOpenedBy that also returns our blocks 60..65
// (an honest "shorter other chain" answer: nothing above our height 66) and
// the record clock.
func withGraceAndChain(t *testing.T) (start time.Time, out chan []byte, below []blocks.Block, clock *n01Clock) {
	t.Helper()
	start, out, below, clock, _ = withGraceChainAndKey(t)
	return start, out, below, clock
}

// withGraceChainAndKey is withGraceAndChain that also returns the producer
// key of the chain.
func withGraceChainAndKey(t *testing.T) (start time.Time, out chan []byte, below []blocks.Block, clock *n01Clock, k *h2Key) {
	t.Helper()
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	out = withN01Node(t)
	withFreshMissingTx(t)
	clock = withN01Clock(t)
	withAppliedFunds(t)
	forgetHeaderRequests(requestedPeer)
	t.Cleanup(func() { forgetHeaderRequests(requestedPeer) })
	b1 := h2Branch(t, k, chain[60], 6, 0) // 61..66
	recordHeaderRequest(requestedPeer, 60, 72)
	OnMessage(requestedPeer, shMessage(heightsFrom(60, 7), append([]blocks.Block{chain[60]}, b1...)))
	if h := common.GetHeight(); h != 66 {
		t.Fatalf("height %d after the batch, want 66", h)
	}
	assertBehindAndSyncing(t, "after the batch opened the grace", true)
	below = append([]blocks.Block{chain[60]}, b1[:5]...)
	return clock.Now(), out, below, clock, k
}

func TestEmptyShAgainstPreGraceRecordKeepsGrace(t *testing.T) {
	start, _ := withGraceOpenedBy(t)
	clearHeaderRequests(requestedPeer)
	addHeaderRequest(requestedPeer, headerRequest{from: 66, to: 86, at: start.Add(-5 * time.Second)})

	OnMessage(requestedPeer, shMessage(nil, nil))
	assertBehindAndSyncing(t, "after an empty answer matched to a request from before the grace", true)
	if left := pendingAts(requestedPeer); len(left) != 0 {
		t.Fatalf("records left %v: the pre-grace record was not consumed", left)
	}

	addHeaderRequest(requestedPeer, headerRequest{from: 66, to: 86, at: start.Add(time.Second)})
	OnMessage(requestedPeer, shMessage(nil, nil))
	assertBehindAndSyncing(t, "after an empty answer to a request made inside the grace", false)
}

// The request the handler sends when the grace opens is answered at once: an
// honest serving peer's fresh empty answer ends the grace without waiting for
// CatchUpGrace.
func TestFreshEmptyAnswerEndsGraceAtOnce(t *testing.T) {
	_, out := withGraceOpenedBy(t)
	select {
	case <-out:
	default:
		t.Fatal("the handler sent no header request when the grace opened")
	}
	if !hasHeaderRequest(requestedPeer) {
		t.Fatal("the grace's own request was not recorded")
	}
	OnMessage(requestedPeer, shMessage(nil, nil))
	assertBehindAndSyncing(t, "after the serving peer's empty answer to the grace's request", false)
}

// withHeaderRequestEnqueue replaces the synchronous enqueue; accept decides
// whether a frame is taken and sent counts the frames taken.
func withHeaderRequestEnqueue(t *testing.T, accept *bool) *int {
	t.Helper()
	sent := 0
	saved := enqueueHeaderRequest
	enqueueHeaderRequest = func(addr [4]byte, msg []byte) bool {
		if *accept {
			sent++
		}
		return *accept
	}
	t.Cleanup(func() { enqueueHeaderRequest = saved })
	return &sent
}

func TestDroppedHeaderRequestLeavesNoRecord(t *testing.T) {
	withChainAt30(t)
	withFreshMissingTx(t)
	peer := [4]byte{198, 51, 100, 71}
	forgetHeaderRequests(peer)
	t.Cleanup(func() { forgetHeaderRequests(peer) })
	accept := false
	sent := withHeaderRequestEnqueue(t, &accept)

	SendGetHeaders(peer, 50)
	if hasHeaderRequest(peer) {
		t.Fatal("a request whose frame was dropped left a request record")
	}
	lastHeaderRequestMutex.Lock()
	_, armed := lastHeaderRequest[peer]
	lastHeaderRequestMutex.Unlock()
	if armed {
		t.Fatal("a request whose frame was dropped armed the throttle")
	}

	// A previous mark is restored, not lost.
	prev := headerRequestMark{at: time.Now().Add(-2 * headerRequestMinInterval)}
	lastHeaderRequestMutex.Lock()
	lastHeaderRequest[peer] = prev
	lastHeaderRequestMutex.Unlock()
	SendGetHeaders(peer, 50)
	lastHeaderRequestMutex.Lock()
	got := lastHeaderRequest[peer]
	lastHeaderRequestMutex.Unlock()
	if !got.at.Equal(prev.at) {
		t.Fatalf("throttle mark %v after a dropped request, want the previous %v", got.at, prev.at)
	}

	accept = true
	SendGetHeaders(peer, 50)
	if *sent != 1 {
		t.Fatalf("%d frames queued right after the drop, want 1 (not throttled)", *sent)
	}
	if !hasHeaderRequest(peer) {
		t.Fatal("a queued request left no record")
	}
	SendGetHeaders(peer, 50)
	if *sent != 1 {
		t.Fatal("a queued request did not arm the throttle")
	}
}

func TestForkHeaderRequestNotArmedWhenDropped(t *testing.T) {
	withChainAt30(t)
	peer := [4]byte{198, 51, 100, 72}
	forgetHeaderRequests(peer)
	lastForkHeaderRequestMutex.Lock()
	delete(lastForkHeaderRequest, peer)
	lastForkHeaderRequestMutex.Unlock()
	t.Cleanup(func() {
		forgetHeaderRequests(peer)
		lastForkHeaderRequestMutex.Lock()
		delete(lastForkHeaderRequest, peer)
		lastForkHeaderRequestMutex.Unlock()
	})
	accept := false
	sent := withHeaderRequestEnqueue(t, &accept)

	sendForkHeaderRequest(peer, 20, 30, nil)
	if hasHeaderRequest(peer) {
		t.Fatal("a fork request whose frame was dropped left a request record")
	}
	lastForkHeaderRequestMutex.Lock()
	_, armed := lastForkHeaderRequest[peer]
	lastForkHeaderRequestMutex.Unlock()
	if armed {
		t.Fatal("a fork request whose frame was dropped armed the fork limiter")
	}

	accept = true
	sendForkHeaderRequest(peer, 20, 30, nil)
	if *sent != 1 {
		t.Fatalf("%d fork frames queued right after the drop, want 1", *sent)
	}
	if matched, fork := takeHeaderRequest(peer, 20, 30); !matched || !fork {
		t.Fatal("a queued fork request left no fork record")
	}
	sendForkHeaderRequest(peer, 20, 30, nil)
	if *sent != 1 {
		t.Fatal("a queued fork request did not arm the fork limiter")
	}
}

// Task 6's review: the records are keyed by peer handle; once the handle is
// another node's, a record of the first node is absent for the second.
func TestHeaderRequestRecordOfEvictedHandleIgnored(t *testing.T) {
	_, toB := handleOfA(t)
	forgetHeaderRequests(staleHandle)
	t.Cleanup(func() { forgetHeaderRequests(staleHandle) })
	recordHeaderRequest(staleHandle, 60, 70)
	recordForkHeaderRequest(staleHandle, 40, 60)
	toB()

	if matched, _ := takeHeaderRequest(staleHandle, 61, 65); matched {
		t.Fatal("B's answer matched A's request")
	}
	if _, ok := takeAnyHeaderRequest(staleHandle); ok {
		t.Fatal("B's empty answer matched A's request")
	}
	if hasHeaderRequest(staleHandle) {
		t.Fatal("A's records stayed under the handle B holds now")
	}

	// A record of B's own is kept and matched; A's are dropped when B's is added.
	addHeaderRequest(staleHandle, headerRequest{from: 60, to: 70, at: time.Now(), owner: staleNodeID(1)})
	recordHeaderRequest(staleHandle, 60, 70)
	pendingHeaderRequestsMutex.Lock()
	n := len(pendingHeaderRequests[staleHandle])
	pendingHeaderRequestsMutex.Unlock()
	if n != 1 {
		t.Fatalf("%d records under the handle, want B's one", n)
	}
	if matched, _ := takeHeaderRequest(staleHandle, 61, 65); !matched {
		t.Fatal("B's answer did not match B's own request")
	}
}

func TestThrottleOfEvictedHandleDoesNotDelayNewOwner(t *testing.T) {
	_, toB := handleOfA(t)
	forgetHeaderRequests(staleHandle)
	lastForkHeaderRequestMutex.Lock()
	delete(lastForkHeaderRequest, staleHandle)
	lastForkHeaderRequestMutex.Unlock()
	t.Cleanup(func() {
		forgetHeaderRequests(staleHandle)
		lastForkHeaderRequestMutex.Lock()
		delete(lastForkHeaderRequest, staleHandle)
		lastForkHeaderRequestMutex.Unlock()
	})
	withFreshMissingTx(t)
	if _, ok := allowHeaderRequest(staleHandle); !ok {
		t.Fatal("A's first request refused")
	}
	if _, ok := allowForkHeaderRequest(staleHandle, 40); !ok {
		t.Fatal("A's first fork request refused")
	}
	if _, ok := allowHeaderRequest(staleHandle); ok {
		t.Fatal("A's second request within the interval allowed")
	}
	toB()
	if _, ok := allowHeaderRequest(staleHandle); !ok {
		t.Fatal("A's throttle delayed B's first request")
	}
	if _, ok := allowForkHeaderRequest(staleHandle, 40); !ok {
		t.Fatal("A's fork limiter delayed B's first fork request")
	}
}

// Fix round 1, ruling R16: the honest grace end is a NON-empty answer with
// nothing above our height ("shorter other chain"); it too ends the grace
// only for a request made since the grace opened.

func pendingAts(addr [4]byte) []time.Time {
	pendingHeaderRequestsMutex.Lock()
	defer pendingHeaderRequestsMutex.Unlock()
	out := []time.Time{}
	for _, r := range pendingHeaderRequests[addr] {
		out = append(out, r.at)
	}
	return out
}

func TestShorterChainAnswerToPreGraceRecordKeepsGrace(t *testing.T) {
	start, _, below, _ := withGraceAndChain(t)
	clearHeaderRequests(requestedPeer)
	addHeaderRequest(requestedPeer, headerRequest{from: 60, to: 80, at: start.Add(-5 * time.Second)})

	OnMessage(requestedPeer, shMessage(heightsFrom(60, len(below)), below))
	assertBehindAndSyncing(t, "after a shorter-chain answer to a request from before the grace", true)
	if left := pendingAts(requestedPeer); len(left) != 0 {
		t.Fatalf("records left %v: the matched record was not consumed", left)
	}
}

func TestShorterChainAnswerToInGraceRecordEndsGrace(t *testing.T) {
	start, _, below, _ := withGraceAndChain(t)
	clearHeaderRequests(requestedPeer)
	addHeaderRequest(requestedPeer, headerRequest{from: 60, to: 80, at: start.Add(time.Second)})

	OnMessage(requestedPeer, shMessage(heightsFrom(60, len(below)), below))
	assertBehindAndSyncing(t, "after a shorter-chain answer to a request made inside the grace", false)
}

// Requests are re-sent for the same range: with an older twin and the
// grace's own request both matching, one honest answer ends the grace.
func TestShorterChainAnswerPrefersTheInGraceTwin(t *testing.T) {
	start, _, below, _ := withGraceAndChain(t)
	clearHeaderRequests(requestedPeer)
	older := start.Add(-5 * time.Second)
	addHeaderRequest(requestedPeer, headerRequest{from: 60, to: 80, at: older})
	addHeaderRequest(requestedPeer, headerRequest{from: 60, to: 80, at: start.Add(time.Second)})

	OnMessage(requestedPeer, shMessage(heightsFrom(60, len(below)), below))
	assertBehindAndSyncing(t, "after one honest answer with an older twin pending", false)
	if left := pendingAts(requestedPeer); len(left) != 1 || !left[0].Equal(older) {
		t.Fatalf("records left %v, want the older twin only", left)
	}
}

// The empty path shares the selection: with an older and an in-grace record,
// the in-grace one is taken.
func TestEmptyAnswerPrefersTheInGraceRecord(t *testing.T) {
	start, _ := withGraceOpenedBy(t)
	clearHeaderRequests(requestedPeer)
	addHeaderRequest(requestedPeer, headerRequest{from: 66, to: 86, at: start.Add(-5 * time.Second)})
	addHeaderRequest(requestedPeer, headerRequest{from: 66, to: 86, at: start.Add(time.Second)})

	OnMessage(requestedPeer, shMessage(nil, nil))
	assertBehindAndSyncing(t, "after an empty answer with an in-grace record pending", false)
}

// A re-armed grace has a new start: a shorter-chain answer to a request of
// the previous grace does not end it; one to a request of the new grace does.
func TestReArmedGraceNotEndedByAnswerToPreviousGrace(t *testing.T) {
	start, _, below, clock := withGraceAndChain(t)
	clearHeaderRequests(requestedPeer)
	inFirst := start.Add(time.Second)
	addHeaderRequest(requestedPeer, headerRequest{from: 60, to: 80, at: inFirst})

	// A new verified batch re-arms and, once reached, opens a new grace.
	clock.advance(3 * time.Second)
	h := common.GetHeight()
	common.SetVerifiedAhead(common.VerifiedAheadNow(), h+10, common.VerifiedAheadNow().Add(time.Minute))
	common.SetHeight(h + 10)
	if !common.StartCatchUpGrace(requestedPeer) {
		t.Fatal("the second grace did not open")
	}
	common.SetHeight(h)
	second := clock.Now()

	OnMessage(requestedPeer, shMessage(heightsFrom(60, len(below)), below))
	assertBehindAndSyncing(t, "after an answer to a request of the previous grace", true)

	addHeaderRequest(requestedPeer, headerRequest{from: 60, to: 80, at: second})
	OnMessage(requestedPeer, shMessage(heightsFrom(60, len(below)), below))
	assertBehindAndSyncing(t, "after an answer to a request of the new grace", false)
}

// Ruling R16, the other half (final review I2), at the handler: a verified
// batch far above us answering a request made BEFORE the grace opened still
// arms the record - the request time decides only whether it ends the grace
// - and the record keeps the node behind once the grace has expired.
func TestVerifiedBatchAgainstPreGraceRecordArmsRecord(t *testing.T) {
	start, _, _, clock, k := withGraceChainAndKey(t)
	transactionServices.ClearExpectedTxBodies()
	t.Cleanup(transactionServices.ClearExpectedTxBodies)
	tip, err := blocks.LoadBlock(66)
	if err != nil {
		t.Fatal(err)
	}
	// 67..71, the first listing bodies we do not hold: verified, not applied.
	batch, _ := bodyBatch(t, k, tip, 2, 0x51)
	clearHeaderRequests(requestedPeer)
	addHeaderRequest(requestedPeer, headerRequest{from: 66, to: 86, at: start.Add(-5 * time.Second)})

	OnMessage(requestedPeer, shMessage(heightsFrom(67, len(batch)), batch))
	if got := common.VerifiedAhead(); got != 71 {
		t.Fatalf("VerifiedAhead() = %d, want 71: a batch answering a pre-grace request did not arm the record", got)
	}
	if s, ok := common.CatchUpGraceStartFor(requestedPeer); !ok || !s.Equal(start) {
		t.Fatal("a batch answering a request from before the grace ended it")
	}
	clock.advance(common.CatchUpGrace + time.Second)
	if _, ok := common.CatchUpGraceStartFor(requestedPeer); ok {
		t.Fatal("setup: the grace did not expire")
	}
	releaseLapsedSyncMode()
	assertBehindAndSyncing(t, "after the grace, with the record armed by the pre-grace answer", true)
}
