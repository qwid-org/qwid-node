package engine

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
	"github.com/qwid-org/qwid-node/common"
)

func signedDelivery(t *testing.T) (*harness, int64) {
	t.Helper()
	h := newHarness(t)
	h.purchase(1, 500*1e8)
	h.step()
	stamp := h.q.height
	h.step()
	signed := h.rec(1)
	if signed.State != store.StateSigned {
		t.Fatalf("not signed: %+v", signed)
	}
	return h, stamp
}

func TestExpiredDeliveryNotHaltedWhenRewindSequenceChanges(t *testing.T) {
	h, stamp := signedDelivery(t)
	h.q.loc[h.rec(1).QwidTxHash] = qwid.LocUnknown
	h.q.height = stamp + common.MaxTransactionAgeBlocks + common.MaxForkRewindDepth + 1
	h.q.rewindSeqs = []uint64{4, 6}
	if err := h.e.Step(); err == nil {
		t.Fatal("sequence changed and the pass still acted")
	}
	if r := h.rec(1); r.State != store.StateSigned || r.Note != "" {
		t.Fatalf("record changed: %+v", r)
	}
}

func TestExpiredDeliveryNotHaltedWhenRewindSequenceOdd(t *testing.T) {
	h, stamp := signedDelivery(t)
	h.q.loc[h.rec(1).QwidTxHash] = qwid.LocUnknown
	h.q.height = stamp + common.MaxTransactionAgeBlocks + common.MaxForkRewindDepth + 1
	h.q.rewindSeqs = []uint64{5, 5}
	if err := h.e.Step(); err == nil {
		t.Fatal("odd sequence and the pass still acted")
	}
	if r := h.rec(1); r.State != store.StateSigned {
		t.Fatalf("record changed: %+v", r)
	}
}

func TestExpiredDeliveryHaltedWhenRewindSequenceStable(t *testing.T) {
	h, stamp := signedDelivery(t)
	h.q.loc[h.rec(1).QwidTxHash] = qwid.LocUnknown
	h.q.height = stamp + common.MaxTransactionAgeBlocks + common.MaxForkRewindDepth + 1
	h.q.rewindSeqs = []uint64{4, 4}
	h.step()
	r := h.rec(1)
	if r.State != store.StateHalted || r.Note != "delivery expired unincluded - safe to ownerRefund" {
		t.Fatalf("after a stable sequence: %+v", r)
	}
}

func TestSettledDeliveryNotStoredWhenRewindSequenceChanges(t *testing.T) {
	h, stamp := signedDelivery(t)
	signed := h.rec(1)
	h.q.loc[signed.QwidTxHash] = qwid.LocSettled
	h.q.height = stamp + qwid.EscrowDelayBlocks
	// Pass height, the expiry check, then the move to settled.
	h.q.rewindSeqs = []uint64{4, 4, 6}
	if err := h.e.Step(); err == nil {
		t.Fatal("sequence changed and the pass still stored settled")
	}
	if r := h.rec(1); r.State != store.StateSigned {
		t.Fatalf("record changed: %+v", r)
	}
}

func TestVoidedDeliveryNotHaltedWhenRewindSequenceChanges(t *testing.T) {
	h, _ := signedDelivery(t)
	signed := h.rec(1)
	const voidBlock = 1000
	h.void(signed.QwidTxHash, voidBlock)
	h.q.height = voidBlock + common.MaxForkRewindDepth + 1
	h.q.rewindSeqs = []uint64{4, 6}
	if err := h.e.Step(); err == nil {
		t.Fatal("sequence changed and the pass still halted a void")
	}
	if r := h.rec(1); r.State != store.StateSigned || r.VoidedHeight != 0 {
		t.Fatalf("record changed: %+v", r)
	}
}

// A rewind that starts after one record's decision and before the next
// record's status read must stop the next record: the sequence is read again
// for every decision, never once for the pass.
func TestRewindBetweenRecordsStopsTheLaterOne(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 500*1e8)
	h.purchase(2, 500*1e8)
	h.step()
	stamp := h.q.height
	h.step()
	for _, id := range []uint64{1, 2} {
		if r := h.rec(id); r.State != store.StateSigned {
			t.Fatalf("purchase %d not signed: %+v", id, r)
		}
		h.q.loc[h.rec(id).QwidTxHash] = qwid.LocUnknown
	}
	h.q.height = stamp + common.MaxTransactionAgeBlocks + common.MaxForkRewindDepth + 1
	// Pass height, record 1's decision, then record 2's after a rewind began.
	h.q.rewindSeqs = []uint64{4, 4, 5}
	if err := h.e.Step(); err == nil {
		t.Fatal("a rewind began between the records and the pass reported nothing")
	}
	if r := h.rec(1); r.State != store.StateHalted {
		t.Fatalf("record 1, decided before the rewind: %+v", r)
	}
	if r := h.rec(2); r.State != store.StateSigned {
		t.Fatalf("record 2 acted on a height from before the rewind: %+v", r)
	}
}

// An upgraded bot beside a node without TIPS (qwid.RPCClient.Tip and Height
// fail): an expired delivery is not halted, a settled one is not stored, a
// voided one is not halted.
func TestOlderNodeLeavesEveryDeliveryAlone(t *testing.T) {
	older := errors.New("TIPS: the node does not report its rewind sequence - upgrade the node")
	cases := map[string]func(h *harness, stamp int64, hash [32]byte){
		"expired": func(h *harness, stamp int64, hash [32]byte) {
			h.q.loc[hash] = qwid.LocUnknown
			h.q.height = stamp + common.MaxTransactionAgeBlocks + common.MaxForkRewindDepth + 1
		},
		"settled": func(h *harness, stamp int64, hash [32]byte) {
			h.q.loc[hash] = qwid.LocSettled
			h.q.height = stamp + qwid.EscrowDelayBlocks
		},
		"voided": func(h *harness, stamp int64, hash [32]byte) {
			h.void(hash, 1000)
			h.q.height = 1000 + common.MaxForkRewindDepth + 1
		},
	}
	for name, set := range cases {
		t.Run(name, func(t *testing.T) {
			h, stamp := signedDelivery(t)
			set(h, stamp, h.rec(1).QwidTxHash)
			h.q.heightErr = older
			if err := h.e.Step(); err == nil {
				t.Fatal("the pass reported nothing beside a node without TIPS")
			}
			if r := h.rec(1); r.State != store.StateSigned || r.VoidedHeight != 0 || r.SettledHeight != 0 {
				t.Fatalf("record changed: %+v", r)
			}
		})
	}
}
