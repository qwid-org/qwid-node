package engine

// Adopted from the review of the R2-SALE-02 follow-up (fc320da5,
// review-final/sale02-followup.md): UnansweredVoidThenSettled (N1) and
// VoidBlockOverflow (N2, inverted) failed on it and now pin the fixes; the
// other two held (VoidErrorDoesNotBlockOthers now expects the N1 mark). The
// tests from TestSettleNeedsCleanVoidAnswer on came with the fixes (N1 and
// F5(b), N3, N6).

import (
	"errors"
	"math"
	"testing"

	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
	"github.com/qwid-org/qwid-node/common"
)

// N1: the delivery reads voided (DETS) while VOID gives no answer (an older
// node, a read fault, a race). The record remembers it read voided, so the
// settlement that follows a rewind is confirmed 129 blocks after it, not
// -confirmations.
func TestRevSale02FUUnansweredVoidThenSettled(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocVoided // no voidAt: VOID answers an error
	h.q.height = 50 + qwid.EscrowDelayBlocks
	_ = h.e.Step()
	if got := h.rec(1); got.VoidedHeight != store.VoidBlockUnknown {
		t.Fatalf("read voided, VOID unanswered: VoidedHeight %d", got.VoidedHeight)
	}
	h.q.loc[r.QwidTxHash] = qwid.LocSettled // a rewind dropped the cancellation
	h.step()
	settled := h.q.height
	h.q.height = settled + 6
	h.step()
	if got := h.rec(1); got.State == store.StateConfirmed {
		t.Fatalf("read voided (VOID unanswered), then confirmed %d blocks after settlement", h.q.height-settled)
	}
	h.q.height = settled + common.MaxForkRewindDepth
	h.step()
	if len(h.chain.confirmed) != 0 {
		t.Fatalf("confirmed %d blocks after settlement", h.q.height-settled)
	}
	h.q.height++
	h.step()
	if got := h.rec(1); got.State != store.StateConfirmed {
		t.Fatalf("not confirmed 129 blocks after settlement: %v", got.State)
	}
}

// A VOID failure for one purchase does not hold back another purchase's
// confirm (Step collects the error and goes on); the failing one keeps the
// N1 mark.
func TestRevSale02FUVoidErrorDoesNotBlockOthers(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.purchase(2, 1e8)
	h.step()
	h.step()
	r1, r2 := h.rec(1), h.rec(2)
	h.q.loc[r1.QwidTxHash] = qwid.LocVoided // VOID errors for this one
	h.q.loc[r2.QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	_ = h.e.Step()
	h.q.height += h.e.cfg.SettleConfirmations
	_ = h.e.Step()
	if got := h.rec(2); got.State != store.StateConfirmed {
		t.Fatalf("purchase 2: %v", got.State)
	}
	if got := h.rec(1); got.State != store.StateSigned || got.VoidedHeight != store.VoidBlockUnknown {
		t.Fatalf("purchase 1: %v at %d", got.State, got.VoidedHeight)
	}
}

// N2 (inverted): a void block the node reports far above any tip is no
// answer - nothing halts, the record keeps the N1 mark and the alert names
// it. It used to be taken as it was, and c + 128 overflowed: halted at once.
func TestRevSale02FUVoidBlockOverflowNeverHalts(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.void(r.QwidTxHash, math.MaxInt64-5)
	h.q.height = 1000
	_ = h.e.Step()
	got := h.rec(1)
	if got.State != store.StateSigned || got.VoidedHeight != store.VoidBlockUnknown {
		t.Fatalf("void block above the tip: %v at %d", got.State, got.VoidedHeight)
	}
	if h.al.count("above the node's tip 1000") != 1 {
		t.Fatalf("alerts: %q", h.al.msgs)
	}
}

// A void block one above the tip (a block being applied, whose void record
// VOID reads before the block is stored) halts nothing and leaves the
// 129-block rule on the settlement.
func TestRevSale02FUVoidAboveTipWaits(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.void(r.QwidTxHash, 1001)
	h.q.height = 1000
	h.step()
	if got := h.rec(1); got.State != store.StateSigned || got.VoidedHeight != 1001 {
		t.Fatalf("%v at %d", got.State, got.VoidedHeight)
	}
}

// N1 and F5(b): a delivery DETS reads settled moves to Settled only after
// VOID answers that the node holds no void record. A VOID fault - or an older
// node, which answers "Invalid signature with length 0" - moves nothing and
// alerts once; DETS reads an unreadable void record as none.
func TestSettleNeedsCleanVoidAnswer(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	h.q.voidErr = errors.New(`unexpected VOID reply "Invalid signature with length 0"`)
	for i := 0; i < 3; i++ {
		if err := h.e.Step(); err == nil {
			t.Fatal("a VOID fault passed without an error")
		}
		h.q.height += 10
	}
	if got := h.rec(1); got.State != store.StateSigned {
		t.Fatalf("moved to %v without a clean VOID answer", got.State)
	}
	if h.al.count(`no clean "no void record" answer`) != 1 || h.al.count("not moving it to settled") != 1 {
		t.Fatalf("alerts: %q", h.al.msgs)
	}
	h.q.voidErr = nil
	h.step()
	if got := h.rec(1); got.State != store.StateSettled {
		t.Fatalf("clean VOID answer: %v", got.State)
	}
}

// A void record VOID holds while DETS read the delivery settled (a rewind
// between the two reads) is no clean answer either.
func TestVoidRecordDETSDidNotShowBlocksSettle(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	h.q.voidLeft = map[[32]byte]int64{r.QwidTxHash: h.q.height}
	_ = h.e.Step()
	if got := h.rec(1); got.State != store.StateSigned {
		t.Fatalf("moved to %v while VOID holds a void record", got.State)
	}
	if h.al.count("VOID holds a void record in block") != 1 {
		t.Fatalf("alerts: %q", h.al.msgs)
	}
}

// N1 and F5(b): confirm() is sent only after a clean VOID answer read after
// the depth was reached, whatever the answer was at settlement.
func TestConfirmNeedsCleanVoidAnswer(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	h.step()
	if got := h.rec(1); got.State != store.StateSettled {
		t.Fatalf("not settled: %v", got.State)
	}
	h.q.voidErr = errors.New("VOID: cannot read the void record: read fault")
	h.q.height += h.e.cfg.SettleConfirmations + 10
	for i := 0; i < 3; i++ {
		_ = h.e.Step()
	}
	if len(h.chain.confirmed) != 0 {
		t.Fatal("confirmed without a clean VOID answer")
	}
	if h.al.count("not confirming") != 1 {
		t.Fatalf("alerts: %q", h.al.msgs)
	}
	h.q.voidErr = nil
	h.step()
	if got := h.rec(1); got.State != store.StateConfirmed {
		t.Fatalf("clean VOID answer: %v", got.State)
	}
}

// The settle-time and confirm-time VOID alerts have their own keys: a VOID
// fault at settlement, then one at confirmation, alerts twice (as the sale06
// review's N1: one key must not hide a later, different alert).
func TestVoidAlertAtSettleDoesNotHideConfirmAlert(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	h.q.voidErr = errors.New("VOID: cannot read the void record: read fault")
	_ = h.e.Step()
	h.q.voidErr = nil
	h.step()
	if got := h.rec(1); got.State != store.StateSettled {
		t.Fatalf("not settled: %v", got.State)
	}
	h.q.voidErr = errors.New("VOID: cannot read the void record: read fault")
	h.q.height += h.e.cfg.SettleConfirmations + 10
	_ = h.e.Step()
	if len(h.chain.confirmed) != 0 {
		t.Fatal("confirmed without a clean VOID answer")
	}
	if h.al.count("not moving it to settled") != 1 || h.al.count("not confirming") != 1 {
		t.Fatalf("alerts: %q", h.al.msgs)
	}
}

// N3: an unincluded delivery is halted "safe to ownerRefund" only once a
// fork rewind can no longer bring back a block at stamp + 8640 that included
// it: at stamp + 8640 + 129, not + 10.
func TestExpiryHaltWaitsForForkDepth(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	stamp := h.q.height
	h.step()
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocUnknown
	for _, d := range []int64{common.ExpiryMarginBlocks + 1, common.MaxForkRewindDepth} {
		h.q.height = stamp + common.MaxTransactionAgeBlocks + d
		h.step()
		if got := h.rec(1); got.State != store.StateSigned {
			t.Fatalf("halted at stamp + 8640 + %d: %v", d, got.Note)
		}
	}
	h.q.height++
	h.step()
	if got := h.rec(1); got.State != store.StateHalted {
		t.Fatalf("at stamp + 8640 + %d: %v", h.q.height-stamp-common.MaxTransactionAgeBlocks, got.State)
	}
}

// N6: the void block is judged against a height read BEFORE it; a height
// read after it can make a young void look final (blocks applied between
// the two reads).
func TestVoidJudgedOnHeightReadBefore(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.void(r.QwidTxHash, 1000)
	h.q.height = 1010
	h.q.onVoid = func() { h.q.height += 2 * common.MaxForkRewindDepth }
	_ = h.e.Step()
	if got := h.rec(1); got.State == store.StateHalted {
		t.Fatalf("void in block 1000 judged final on a height read after it (%d)", h.q.height)
	}
}

// Verification of a6cd1457, Info: a sync batch can apply the voiding block
// and more between the bot's height read and VOID, so an honest void block is
// refused once. The alert says the node may still be syncing, not "upgrade
// the node", and is keyed by the void block: a later refusal of another block
// alerts again. Once the height catches up the void block is stored.
func TestVoidBlockAboveTipWhileSyncing(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.void(r.QwidTxHash, 1002)
	h.q.height = 1000
	_ = h.e.Step()
	_ = h.e.Step()
	if n := h.al.count("may still be syncing"); n != 1 || h.al.count("upgrade the node") != 0 {
		t.Fatalf("alerts: %q", h.al.msgs)
	}
	h.void(r.QwidTxHash, 1003)
	_ = h.e.Step()
	if n := h.al.count("VOID names block 1003, above the node's tip 1000"); n != 1 {
		t.Fatalf("a refusal of another block did not alert: %q", h.al.msgs)
	}
	h.q.height = 1003
	_ = h.e.Step()
	if got := h.rec(1); got.State != store.StateSigned || got.VoidedHeight != 1003 {
		t.Fatalf("after catching up: %v at %d", got.State, got.VoidedHeight)
	}
}
