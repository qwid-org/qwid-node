package syncServices

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// NETWORK-02: the bodies a verified run header lists are charged, when bx
// stores them, to the delegated account that produced the header (1 here),
// never to the bucket of unlisted expectations (0).
func TestRunBodiesChargedToTheHeadersProducer(t *testing.T) {
	chain, k, _ := withBodyFetch(t)
	batch, bodies := bodyBatch(t, k, chain[60], 2, 0xD5)
	before1, before0 := transactionsPool.PoolsTx.RunCharged(1), transactionsPool.PoolsTx.RunCharged(0)
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, 5), batch))
	transactionServices.OnMessage(bodyServer, n01Bx(bodies...))
	want := 0
	for _, b := range bodies {
		want += len(b.GetBytes())
	}
	if got := transactionsPool.PoolsTx.RunCharged(1) - before1; got != want {
		t.Fatalf("the producer's account is charged %d bytes for the run's bodies, want %d", got, want)
	}
	if got := transactionsPool.PoolsTx.RunCharged(0) - before0; got != 0 {
		t.Fatalf("%d bytes of listed run bodies were charged to no producer", got)
	}
}

// The floor follows the batch's server: a configured server's run lists
// its bodies with the floor, any other server's without.
func TestRunFloorFollowsTheBatchServer(t *testing.T) {
	for _, configured := range []bool{false, true} {
		chain, k, _ := withBodyFetch(t)
		batch, bodies := bodyBatch(t, k, chain[60], 2, 0xD6)
		saved := configuredServer
		configuredServer = func(addr [4]byte) bool { return configured && addr == requestedPeer }
		recordHeaderRequest(requestedPeer, 60, 70)
		OnMessage(requestedPeer, shMessage(heightsFrom(61, 5), batch))
		configuredServer = saved
		for _, b := range bodies {
			h := b.Hash.GetBytes()
			if !transactionServices.RunBodyExpected(h) {
				t.Fatalf("configured %v: a missing body was not expected", configured)
			}
			if got := transactionServices.RunBodyFloor(h); got != configured {
				t.Fatalf("configured server %v: the body's floor is %v", configured, got)
			}
		}
		transactionServices.ClearExpectedTxBodies()
	}
}

// When the run cannot take the bodies of the header right above our tip -
// the expectation set is full of other runs' hashes, or other producers'
// runs fill the run's bytes - that header is fetched through its server's
// fallback slot: its bodies are expected, requested, stored and charged to
// the fallback tally, the run's tally untouched. Without it such runs hold
// our height for as long as they are served.
func TestRunHeadThroughFallbackSlotWhenRunRoomShort(t *testing.T) {
	for _, why := range []string{"expectation set full", "run bytes short"} {
		chain, k, _ := withBodyFetch(t)
		transactionsPool.PoolsTx.ClearBodyChargesForTest()
		batch, bodies := bodyBatch(t, k, chain[60], 2, 0xD7)
		short := why == "run bytes short"
		if !short {
			filler := make([][]byte, common.MaxBatchBodies())
			for i := range filler {
				h := make([]byte, common.HashLength)
				binary.BigEndian.PutUint64(h, uint64(i)+1)
				h[31] = 0xEE
				filler[i] = h
			}
			if got := len(transactionServices.ListRunBodies(9, false, filler)); got != len(filler) {
				t.Fatalf("fixture: the set took %d of %d hashes", got, len(filler))
			}
		}
		saved := runRoomShort
		runRoomShort = func(bool) bool { return short }
		before := transactionsPool.PoolsTx.RunCharged(1)
		recordHeaderRequest(requestedPeer, 60, 70)
		OnMessage(requestedPeer, shMessage(heightsFrom(61, 5), batch))
		runRoomShort = saved
		if !transactionServices.FallbackSlotHolds(requestedPeer, batch[0].BlockHash) {
			t.Fatalf("%s: the header above our tip got no fallback slot", why)
		}
		missingTxMutex.Lock()
		_, requested := fallbackMissing[requestedPeer]
		missingTxMutex.Unlock()
		if !requested {
			t.Fatalf("%s: its bodies were not requested through the slot", why)
		}
		for _, b := range bodies {
			if !transactionServices.BodyExpected(b.Hash.GetBytes()) || transactionServices.RunBodyExpected(b.Hash.GetBytes()) {
				t.Fatalf("%s: body %x expected %v, in the run set %v - want the slot's only", why, b.Hash.GetBytes()[:8],
					transactionServices.BodyExpected(b.Hash.GetBytes()), transactionServices.RunBodyExpected(b.Hash.GetBytes()))
			}
		}
		transactionServices.OnMessage(bodyServer, n01Bx(bodies...))
		for _, b := range bodies {
			if !inD0(b) {
				t.Fatalf("%s: body %x was not stored", why, b.Hash.GetBytes()[:8])
			}
		}
		if got := transactionsPool.PoolsTx.RunCharged(1) - before; got != 0 {
			t.Fatalf("%s: the run's tally was charged %d bytes", why, got)
		}
		transactionServices.ClearExpectedTxBodies()
	}
}

// batchWithLaterMissing is a verified run 61..65 whose first block and the
// one after it each list one missing body.
func batchWithLaterMissing(t *testing.T, k *h2Key, tip blocks.Block, headMark, laterMark byte) (batch []blocks.Block, head, later []transactionsDefinition.Transaction) {
	t.Helper()
	head = []transactionsDefinition.Transaction{n01Body(t, headMark)}
	later = []transactionsDefinition.Transaction{n01Body(t, laterMark)}
	first := h2BlockWithTxs(t, k, tip, 0, []common.Hash{head[0].Hash})
	second := h2BlockWithTxs(t, k, first, 0, []common.Hash{later[0].Hash})
	return append([]blocks.Block{first, second}, h2Branch(t, k, second, 3, 0)...), head, later
}

// saturateProducerBytes stores one run body that fills payer's own run
// allowance. The shared room still holds two more allowances.
func saturateProducerBytes(t *testing.T, payer int, marker byte) common.Hash {
	t.Helper()
	body := n01Body(t, marker)
	size := len(body.GetBytes())
	if size < int(common.NumberOfHashesInBucket+1) {
		t.Fatalf("fixture: a body of %d bytes makes one block of allowance zero", size)
	}
	saved := transactionsPool.RunPayerBytes
	transactionsPool.RunPayerBytes = func() int { return size }
	t.Cleanup(func() { transactionsPool.RunPayerBytes = saved })
	stored, full, err := transactionsPool.PoolsTx.StoreRunBody(body, []int{payer}, false, transactionsPool.ProvisionalOrigin{}, false, time.Now())
	if err != nil || !stored || full {
		t.Fatalf("fixture: filling producer %d: stored %v full %v err %v", payer, stored, full, err)
	}
	if transactionsPool.PoolsTx.RunRoomShort(false) {
		t.Fatal("fixture: the shared run room is short; only this producer's allowance should be full")
	}
	t.Cleanup(func() { transactionsPool.PoolsTx.ForgetSolicitedBodies([]common.Hash{body.Hash}) })
	return body.Hash
}

// saturateProducerMarks stores one provisional run body with the producer's
// mark share set to one. Its bytes do not fill the allowance.
func saturateProducerMarks(t *testing.T, payer int, marker byte) common.Hash {
	t.Helper()
	saved := transactionsPool.ProvisionalRunShare
	transactionsPool.ProvisionalRunShare = func() int { return 1 }
	t.Cleanup(func() { transactionsPool.ProvisionalRunShare = saved })
	body := n01Body(t, marker)
	stored, full, err := transactionsPool.PoolsTx.StoreRunBody(body, []int{payer}, false, transactionsPool.ProvisionalOrigin{}, false, time.Now())
	if err != nil || !stored || full {
		t.Fatalf("fixture: filling producer %d's marks: stored %v full %v err %v", payer, stored, full, err)
	}
	if transactionsPool.PoolsTx.RunRoomShort(false) {
		t.Fatal("fixture: the shared run room is short; only this producer's marks should be full")
	}
	t.Cleanup(func() { transactionsPool.PoolsTx.ForgetSolicitedBodies([]common.Hash{body.Hash}) })
	return body.Hash
}

// saturateFallbackBytes stores one fallback body. The fallback allowance is
// one maximal block, so any charge leaves no room for another.
func saturateFallbackBytes(t *testing.T, payer int, marker byte) {
	t.Helper()
	body := n01Body(t, marker)
	stored, full, err := transactionsPool.PoolsTx.StoreFallbackBody(body, []transactionsPool.FallbackPayer{{Payer: payer, Slot: [4]byte{9, 9, 9, 9}}}, transactionsPool.ProvisionalOrigin{FromSlot: true}, false, 10, time.Now())
	if err != nil || !stored || full {
		t.Fatalf("fixture: filling producer %d's fallback allowance: stored %v full %v err %v", payer, stored, full, err)
	}
	t.Cleanup(func() { transactionsPool.PoolsTx.ForgetSolicitedBodies([]common.Hash{body.Hash}) })
}

func requestsInclude(calls []bodyRequest, hash []byte) bool {
	for _, c := range calls {
		for _, h := range c.hashes {
			if bytes.Equal(h, hash) {
				return true
			}
		}
	}
	return false
}

// A producer whose own run allowance is full, while the shared room is not,
// used to leave the header above our tip on the run: storage refused every
// body and the node asked again. The header is fetched through the fallback
// slot and the bodies are stored there. Bytes and marks are separate: either
// one being full is enough.
func TestRunHeadThroughFallbackWhenProducerRunRoomShort(t *testing.T) {
	for _, why := range []string{"bytes", "marks"} {
		t.Run(why, func(t *testing.T) {
			chain, k, _ := withBodyFetch(t)
			transactionsPool.PoolsTx.ClearBodyChargesForTest()
			if why == "bytes" {
				saturateProducerBytes(t, 1, 0xE1)
			} else {
				saturateProducerMarks(t, 1, 0xE2)
			}
			batch, bodies := bodyBatch(t, k, chain[60], 2, 0xE4)
			before := transactionsPool.PoolsTx.RunCharged(1)
			recordHeaderRequest(requestedPeer, 60, 70)
			OnMessage(requestedPeer, shMessage(heightsFrom(61, 5), batch))
			if !transactionServices.FallbackSlotHolds(requestedPeer, batch[0].BlockHash) {
				t.Fatalf("%s: the header above our tip got no fallback slot", why)
			}
			missingTxMutex.Lock()
			_, requested := fallbackMissing[requestedPeer]
			missingTxMutex.Unlock()
			if !requested {
				t.Fatalf("%s: its bodies were not requested through the slot", why)
			}
			transactionServices.OnMessage(bodyServer, n01Bx(bodies...))
			for _, b := range bodies {
				if !inD0(b) {
					t.Fatalf("%s: body %x was not stored", why, b.Hash.GetBytes()[:8])
				}
			}
			if got := transactionsPool.PoolsTx.RunCharged(1) - before; got != 0 {
				t.Fatalf("%s: the run's tally was charged %d bytes for the header's bodies", why, got)
			}
			t.Cleanup(func() {
				hs := make([]common.Hash, len(bodies))
				for i := range bodies {
					hs[i] = bodies[i].Hash
				}
				transactionsPool.PoolsTx.ForgetSolicitedBodies(hs)
			})
		})
	}
}

// A header above the one at our tip is not asked for while its producer
// cannot take another block on the run. Releasing that charge, as inclusion
// and the sweep do, lets the next batch ask.
func TestHeaderAboveTipWaitsForProducerRoom(t *testing.T) {
	chain, k, _ := withBodyFetch(t)
	transactionsPool.PoolsTx.ClearBodyChargesForTest()
	filler := saturateProducerBytes(t, 1, 0xE3)
	batch, _, later := batchWithLaterMissing(t, k, chain[60], 0xE5, 0xE6)
	calls := recordBodyRequests(t)
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, 5), batch))
	if requestsInclude(*calls, later[0].Hash.GetBytes()) {
		t.Fatal("a header above our tip was asked for while its producer had no run room")
	}
	transactionsPool.PoolsTx.ForgetSolicitedBodies([]common.Hash{filler})
	*calls = nil
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, 5), batch))
	if !requestsInclude(*calls, later[0].Hash.GetBytes()) {
		t.Fatal("once the producer's run room was released, the header above our tip was still not asked for")
	}
}

// The header above our tip keeps a request when its producer has no run room
// and the fallback slot cannot take the bodies. A header above that one does
// not: asking on neither path would stall the tip.
func TestRunHeadStillRequestedWhenFallbackCannotTakeIt(t *testing.T) {
	for _, why := range []string{"slot refused", "fallback full"} {
		t.Run(why, func(t *testing.T) {
			chain, k, _ := withBodyFetch(t)
			transactionsPool.PoolsTx.ClearBodyChargesForTest()
			saturateProducerBytes(t, 1, 0xE7)
			if why == "slot refused" {
				restore := transactionServices.SetSyncPeerConnectedForTest(func([4]byte) bool { return false })
				t.Cleanup(restore)
			} else {
				saturateFallbackBytes(t, 1, 0xE8)
			}
			batch, head, later := batchWithLaterMissing(t, k, chain[60], 0xE9, 0xEA)
			calls := recordBodyRequests(t)
			recordHeaderRequest(requestedPeer, 60, 70)
			OnMessage(requestedPeer, shMessage(heightsFrom(61, 5), batch))
			if transactionServices.FallbackSlotHolds(requestedPeer, batch[0].BlockHash) {
				t.Fatalf("%s: the header above our tip took a fallback slot that cannot store its bodies", why)
			}
			if !requestsInclude(*calls, head[0].Hash.GetBytes()) {
				t.Fatalf("%s: the header above our tip was not asked for on the run", why)
			}
			if requestsInclude(*calls, later[0].Hash.GetBytes()) {
				t.Fatalf("%s: a header above it was asked for while its producer had no run room", why)
			}
		})
	}
}

// The header above our tip keeps its fallback slot after part of its bodies
// arrived there. Those bodies are charged to the producer's fallback
// allowance, which then reads as full; the next batch must not move the
// header back to the run, where its producer has no room.
func TestRunHeadKeepsSlotAfterPartialDelivery(t *testing.T) {
	chain, k, _ := withBodyFetch(t)
	transactionsPool.PoolsTx.ClearBodyChargesForTest()
	saturateProducerBytes(t, 1, 0xEB)
	batch, bodies := bodyBatch(t, k, chain[60], 2, 0xEC)
	calls := recordBodyRequests(t)
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, 5), batch))
	if !transactionServices.FallbackSlotHolds(requestedPeer, batch[0].BlockHash) {
		t.Fatal("fixture: the header above our tip got no fallback slot")
	}
	transactionServices.OnMessage(bodyServer, n01Bx(bodies[0]))
	if !inD0(bodies[0]) {
		t.Fatal("fixture: the first body was not stored through the slot")
	}
	t.Cleanup(func() { transactionsPool.PoolsTx.ForgetSolicitedBodies([]common.Hash{bodies[0].Hash, bodies[1].Hash}) })

	*calls = nil
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, 5), batch))
	rest := bodies[1].Hash.GetBytes()
	if !transactionServices.FallbackSlotHolds(requestedPeer, batch[0].BlockHash) {
		t.Fatal("after a partial delivery the header above our tip lost its fallback slot")
	}
	if transactionServices.RunBodyExpected(rest) || requestsInclude(*calls, rest) {
		t.Fatal("after a partial delivery the rest of the header's bodies were asked for on the run")
	}
	transactionServices.OnMessage(bodyServer, n01Bx(bodies[1]))
	if !inD0(bodies[1]) {
		t.Fatal("the rest of the header's bodies was not stored through the slot")
	}
}
