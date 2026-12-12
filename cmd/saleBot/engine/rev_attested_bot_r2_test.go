package engine

// Reviewer tests, round 2 at 9f9cacdc (lanes/rev-attested-bot), adopted:
// each reproduction now pins its fix (R2-A to R2-D).

import (
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/cmd/saleBot/eth"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
)

// TestRevAttestedBotR2CorrectionAfterDeadline: a delivery in escrow that the
// bot alerted as unsettled (day 15 - 1 h) and as late (PEND: settles at 820)
// settles at day 15 + 10 min, after the settlement deadline - the bridge never
// recognizes it, the buyer keeps the QWD and refunds from day 22. The
// correction then says it "is no longer at risk of the settlement deadline"
// and not to cancel or refund on the earlier alert: the bot cannot tell when
// it settled, and here it settled too late.
func TestRevAttestedBotR2CorrectionAfterDeadline(t *testing.T) {
	h := newHarness(t)
	r := settleOne(t, h, 1) // stamped at 50
	deadline := r.CreatedAt + int64(RefundTimeout/time.Second)
	h.q.loc[r.QwidTxHash] = qwid.LocInEscrow // included at 100
	h.q.height = 100
	h.q.pending = []qwid.PendingTx{{Hash: r.QwidTxHash, Pool: "escrow", MaturesAt: 100 + qwid.EscrowDelayBlocks}}
	h.chain.now = deadline - 1800 // day 15 - 30 min
	_ = h.e.Step()
	if h.al.count("may be after the settlement deadline") != 1 || h.al.count("signed but not settled on QWID") != 1 {
		t.Fatalf("setup: %q", h.al.msgs)
	}
	before := len(h.al.msgs)
	h.q.loc[r.QwidTxHash], h.q.pending = qwid.LocSettled, nil
	h.q.height = 100 + qwid.EscrowDelayBlocks
	h.chain.now = deadline + 600 // first read settled 10 minutes after the deadline
	_ = h.e.Step()
	h.chain.now += int64(credWait / time.Second) // no credit time from the node: the clock decides
	_ = h.e.Step()
	h.chain.now += 60
	_ = h.e.Step()
	if h.rec(1).State != store.StateSettled {
		t.Fatalf("state %s", h.rec(1).State)
	}
	t.Logf("alerts after the settlement: %q", h.al.msgs[before:])
	for _, m := range h.al.msgs[before:] {
		if strings.Contains(m, "no longer at risk of the settlement deadline") {
			t.Errorf("REPRODUCED: read settled only after the settlement deadline (PEND said it settles after it), the correction says %q", m)
		}
	}
	if h.al.count("first read settled on QWID after the settlement deadline") != 1 || h.al.count("the bridge will not recognize it") != 1 {
		t.Errorf("want the late-settlement alert: %q", h.al.msgs[before:])
	}
	if tripped := h.st.BreakerTripped(); len(tripped) != 1 || tripped[0] != 1 {
		t.Errorf("breaker not tripped at the late settlement: %v", tripped)
	}
}

// TestRevAttestedBotR2LyingPrimarySilencesLateSettle: in escrow, a primary
// that reads the purchase Refunded (the witness does not) sends signed() to
// `continue` before escrowDeadline: the late-settle alert, the one that
// still leaves the escrow window to cancel, is never raised. The
// witness-refund alert is.
func TestRevAttestedBotR2LyingPrimarySilencesLateSettle(t *testing.T) {
	for _, lie := range []bool{false, true} {
		h := newHarness(t)
		h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) { return eth.StatusAccepted, nil }
		h.cfg.WitnessHeadStatus = func(uint64) (uint8, error) { return eth.StatusAccepted, nil }
		h.reopen()
		r := settleOne(t, h, 1)
		h.q.loc[r.QwidTxHash] = qwid.LocInEscrow
		h.q.height = 100
		h.q.pending = []qwid.PendingTx{{Hash: r.QwidTxHash, Pool: "escrow", MaturesAt: 700}}
		h.chain.now = r.CreatedAt + int64(RefundTimeout/time.Second) - int64(eth.BlocksSecondsBound(600))
		if lie {
			h.chain.status[1] = eth.StatusRefunded
		}
		_ = h.e.Step()
		h.chain.now += 60
		_ = h.e.Step()
		late := h.al.count("may be after the settlement deadline")
		t.Logf("lie %v: alerts %q", lie, h.al.msgs)
		if late != 1 {
			t.Errorf("REPRODUCED (lie %v): no late-settle alert; witness-refund alerts %d", lie, h.al.count("the witness reads status"))
		}
	}
}

// TestRevAttestedBotR2LyingPrimaryRejectsAccepted: accepted() moves an
// Accepted record to Rejected (terminal) on the primary's latest read of
// Refunded alone - no witness, no finality (refundFinal guards only Signed
// and Settled). A lying primary thus stops the delivery and the
// undelivered alert for good while the purchase stays Accepted on chain,
// refundable by the buyer only from day 22.
func TestRevAttestedBotR2LyingPrimaryRejectsAccepted(t *testing.T) {
	h := newHarness(t)
	h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) { return eth.StatusAccepted, nil }
	h.cfg.WitnessHeadStatus = func(uint64) (uint8, error) { return eth.StatusAccepted, nil }
	h.reopen()
	h.purchase(1, 500*1e8)
	h.chain.finStatus = map[uint64]uint8{1: eth.StatusPending}
	h.step()
	if h.rec(1).State != store.StateAccepted {
		t.Fatalf("setup %+v", h.rec(1))
	}
	h.chain.status[1] = eth.StatusRefunded // the primary lies; the witness reads Accepted
	_ = h.e.Step()
	h.chain.status[1] = eth.StatusAccepted // the lie stops
	delete(h.chain.finStatus, 1)
	created := h.rec(1).CreatedAt
	h.chain.now = created + int64((RefundTimeout-4*time.Hour)/time.Second) + 60
	_ = h.e.Step()
	t.Logf("state %s, builds %d, alerts %q", h.rec(1).State, h.b.calls, h.al.msgs)
	if h.rec(1).State == store.StateRejected || h.al.count("the witness reads status 2 at its head") != 1 {
		t.Errorf("REPRODUCED: one Refunded read from the primary rejected an Accepted purchase for good: state %s, alerts %q", h.rec(1).State, h.al.msgs)
	}
	if h.al.count("purchase 1: accepted on Ethereum but past its delivery deadline") != 1 {
		t.Errorf("the purchase stayed Accepted past its delivery deadline without the ownerRefund alert: %q", h.al.msgs)
	}
}

// TestRevAttestedBotR2BreakerMissesRefundedSettled: a delivery settled and
// then refunded (the buyer keeps both) is halted by settled() once the
// witness's finalized block reads it refunded; the breaker, judged on the
// bot's clock from Signed/Settled records only, never trips for it when that
// happens before the bot's clock reaches day 22 (a clock 20 minutes slow;
// likewise an ownerRefund of a settled delivery by mistake).
func TestRevAttestedBotR2BreakerMissesRefundedSettled(t *testing.T) {
	h := newHarness(t)
	h.cfg.WitnessFinalizedStatus = func(id uint64) (uint8, error) { return h.chain.status[id], nil }
	skew := int64(0)
	h.cfg.Clock = func() time.Time { return time.Unix(h.chain.now-skew, 0) }
	h.reopen()
	h.e.cfg.CheckConfirmation = func(store.Record) error { return errStatic("DeliveryUnproven") }
	r := settleOne(t, h, 1)
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	_ = h.e.Step()
	if h.rec(1).State != store.StateSettled {
		t.Fatalf("setup %s", h.rec(1).State)
	}
	skew = 20 * 60
	h.chain.now = r.CreatedAt + int64(ConfirmDeadline/time.Second) + 15*60 // refund final on Ethereum
	h.chain.status[1] = eth.StatusRefunded
	_ = h.e.Step()
	skew = 0
	h.chain.now += 3600
	_ = h.e.Step()
	t.Logf("state %s, tripped %v, alerts %q", h.rec(1).State, h.st.BreakerTripped(), h.al.msgs)
	if len(h.st.BreakerTripped()) == 0 || h.rec(1).State != store.StateHalted {
		t.Errorf("REPRODUCED: settled, then refunded (halted %q): the breaker never trips", h.rec(1).Note)
	}
}

type errStatic string

func (e errStatic) Error() string { return string(e) }

// R2-C, the other two transitions and a real refund: AcceptSent and Foreign
// records move to Rejected only on the witness's finalized Refunded, and
// every move to Rejected on a refund is alerted once.
func TestRejectOnlyOnFinalRefund(t *testing.T) {
	for _, parked := range []bool{false, true} {
		h := newHarness(t)
		fin := uint8(eth.StatusPending)
		h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) { return fin, nil }
		h.cfg.WitnessHeadStatus = func(uint64) (uint8, error) { return fin, nil }
		h.reopen()
		h.purchase(1, 500*1e8)
		h.chain.acceptErr = errStatic("rpc down")
		_ = h.e.Step() // AcceptSent
		h.chain.acceptErr = nil
		want := store.StateAcceptSent
		if parked {
			r := h.rec(1)
			r.State, r.Note = store.StateForeign, "test"
			if err := h.st.Put(r); err != nil {
				t.Fatal(err)
			}
			want = store.StateForeign
		}
		h.chain.status[1] = eth.StatusRefunded // the primary alone
		_ = h.e.Step()
		if h.rec(1).State != want || h.al.count("record rejected") != 0 {
			t.Fatalf("parked %v: rejected on the primary alone: %s, %q", parked, h.rec(1).State, h.al.msgs)
		}
		fin = eth.StatusRefunded
		_ = h.e.Step()
		_ = h.e.Step()
		if h.rec(1).State != store.StateRejected || h.al.count("purchase 1: refunded on Ethereum") != 1 {
			t.Errorf("parked %v: final refund: %s, %q", parked, h.rec(1).State, h.al.msgs)
		}
	}
}

// R2-D, signed(): a delivery read settled for the first time while the
// purchase's refund is final is halted and trips the breaker.
func TestBreakerTripsOnRefundedSignedHalt(t *testing.T) {
	h := newHarness(t)
	h.cfg.WitnessFinalizedStatus = func(id uint64) (uint8, error) { return h.chain.status[id], nil }
	h.reopen()
	r := settleOne(t, h, 1)
	h.chain.status[1] = eth.StatusRefunded
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	_ = h.e.Step()
	if h.rec(1).State != store.StateHalted || len(h.st.BreakerTripped()) != 1 {
		t.Errorf("state %s, tripped %v, alerts %q", h.rec(1).State, h.st.BreakerTripped(), h.al.msgs)
	}
}

// W2/W3 (R2-E): the attested witness-sim alert waits 24 h for the
// attesters, the signed-off default.
func TestAttesterAllowancePinned(t *testing.T) {
	if AttesterAllowance != 24*time.Hour {
		t.Fatalf("AttesterAllowance %v, want 24h", AttesterAllowance)
	}
}
