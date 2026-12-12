package engine

import (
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
