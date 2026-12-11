package engine

// R2-SALE-02 review (review-final/sale02.md) of bc73edc1: the reviewer's
// tests (lane rev-sale02), adapted to the node's void block (RPC VOID).

import (
	"testing"

	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
	"github.com/qwid-org/qwid-node/common"
)

// revSale02Qwid applies blocks between the pass's cached STAT read and a
// given delivery's DETS read, as a sync batch can.
type revSale02Qwid struct {
	*fakeQwid
	bumpOn [32]byte
	bumpTo int64
}

var _ qwid.Client = (*revSale02Qwid)(nil)

func (q *revSale02Qwid) Location(h [32]byte) (qwid.Location, error) {
	if h == q.bumpOn && q.bumpTo != 0 {
		q.height, q.bumpTo = q.bumpTo, 0
	}
	return q.fakeQwid.Location(h)
}

// F3: the count started at the height cached earlier in the pass, below the
// block that voided the delivery. Now it starts at that block. Guard: the
// anchor c in signed()'s LocVoided case.
func TestRevSale02AnchorBelowVoidBlock(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.purchase(2, 1e8)
	h.step()
	h.step()
	r1, r2 := h.rec(1), h.rec(2)
	if r1.State != store.StateSigned || r2.State != store.StateSigned {
		t.Fatalf("setup: %v %v", r1.State, r2.State)
	}
	// Delivery 1 is not on chain (unknown): its pass reads STAT first.
	h.void(r2.QwidTxHash, 1021)
	h.q.height = 1000
	w := &revSale02Qwid{fakeQwid: h.q, bumpOn: r2.QwidTxHash, bumpTo: 1021}
	h.e = New(h.cfg, h.st, h.chain, w, h.b.build, h.al)
	h.e.stamp = fakeStamp
	h.step()
	if got := h.rec(2).VoidedHeight; got != 1021 {
		t.Errorf("anchor %d, not the cancellation's block 1021; the halt comes at depth %d", got, got+common.MaxForkRewindDepth+1-1021)
	}
	h.q.height = 1021 + common.MaxForkRewindDepth
	h.step()
	if got := h.rec(2); got.State != store.StateSigned {
		t.Fatalf("halted at depth %d", h.q.height-1021)
	}
}

// F2: a rewind drops the cancellation and the adopted branch carries it again
// higher up while the bot reads nothing. The count follows the block the node
// holds now. Guard: the anchor c (the stored first sighting halts here).
func TestRevSale02ReVoidBetweenPolls(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.void(r.QwidTxHash, 1000)
	h.q.height = 1000
	h.step()
	// Unseen: fork rewind to 995, the branch has the cancellation in 1125
	// and its tip is 1129. DETS reads "cancelled" before and after.
	h.void(r.QwidTxHash, 1125)
	h.q.height = 1000 + common.MaxForkRewindDepth + 1
	h.step()
	if got := h.rec(1); got.State == store.StateHalted || got.VoidedHeight != 1125 {
		t.Fatalf("at %d: %v, anchor %d; the cancellation in force (block 1125) is %d blocks deep", h.q.height, got.State, got.VoidedHeight, h.q.height-1125)
	}
	h.q.height = 1125 + common.MaxForkRewindDepth + 1
	h.step()
	if got := h.rec(1); got.State != store.StateHalted {
		t.Fatalf("not halted once final: %v", got.State)
	}
}

// F5: a settled reading after a void was confirmed after SettleConfirmations
// blocks while a rewind could still restore the cancellation. Guard: the
// depth in settled().
func TestRevSale02ConfirmAfterVoidNotFinal(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.void(r.QwidTxHash, 50+qwid.EscrowDelayBlocks)
	h.q.height = 50 + qwid.EscrowDelayBlocks
	h.step()
	h.q.loc[r.QwidTxHash] = qwid.LocSettled // a branch without the cancellation
	h.step()
	h.q.height += 6
	h.step()
	if got := h.rec(1); got.State == store.StateConfirmed {
		t.Fatalf("confirmed 6 blocks after a settlement that followed a void")
	}
}

// F5, F3's shape on the settled path: a fork that undid the void during the
// pass, above the height the pass read first. The 129 blocks count from the
// tip after the DETS read. Guard: the fresh height read in signed()'s
// LocSettled case.
func TestSettledAfterVoidCountsFromAFreshHeight(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.purchase(2, 1e8)
	h.step()
	h.step()
	r2 := h.rec(2)
	h.void(r2.QwidTxHash, 1000)
	h.q.height = 1000
	h.step()
	// Delivery 1 is not on chain: its pass reads STAT (1040) first; the
	// node then adopts a branch without the cancellation, up to 1100.
	h.q.loc[r2.QwidTxHash] = qwid.LocSettled
	h.q.height = 1040
	w := &revSale02Qwid{fakeQwid: h.q, bumpOn: r2.QwidTxHash, bumpTo: 1100}
	h.e = New(h.cfg, h.st, h.chain, w, h.b.build, h.al)
	h.e.stamp = fakeStamp
	h.step()
	if got := h.rec(2); got.State != store.StateSettled || got.SettledHeight != 1100 {
		t.Fatalf("state %v, settled at %d, not at the tip after the read (1100)", got.State, got.SettledHeight)
	}
}

// Sound (Q1): the anchor is persisted; a restart neither resets nor
// shortens the count.
func TestRevSale02AnchorSurvivesRestart(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.void(r.QwidTxHash, 1000)
	h.q.height = 1000
	h.step()
	h.reopen()
	h.q.height = 1000 + common.MaxForkRewindDepth
	h.step()
	if got := h.rec(1); got.State != store.StateSigned || got.VoidedHeight != 1000 {
		t.Fatalf("after restart: %v at %d", got.State, got.VoidedHeight)
	}
	h.q.height++
	h.step()
	if got := h.rec(1); got.State != store.StateHalted {
		t.Fatalf("state %v", got.State)
	}
}

// A node that cannot say which block voided the delivery (an older node, a
// read fault, DETS and VOID disagreeing) halts nothing, however long, and the
// bot alerts once. Guard: the err check before the anchor. The record keeps
// VoidBlockUnknown, never a block (R2-SALE-02 follow-up N1).
func TestVoidBlockUnknownNeverHalts(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocVoided // no void block: VOID answers an error
	h.q.height = 1000
	_ = h.e.Step()
	h.q.height += 10 * common.MaxForkRewindDepth
	_ = h.e.Step()
	if got := h.rec(1); got.State != store.StateSigned || got.VoidedHeight != store.VoidBlockUnknown {
		t.Fatalf("decided on an unknown void block: %v at %d", got.State, got.VoidedHeight)
	}
	if n := h.al.count("does not say in which block"); n != 1 {
		t.Fatalf("alerts: %q", h.al.msgs)
	}
}
