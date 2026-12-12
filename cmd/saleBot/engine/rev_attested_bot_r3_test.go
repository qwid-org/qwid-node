package engine

// Reviewer tests, round 3 at f012f5cd (lanes/rev-attested-bot), adopted
// inverted: each REPRODUCED condition is now a failure, and the fixed
// behaviour is checked (bot review R3-A, R3-B).

import (
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/cmd/saleBot/eth"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
)

// TestRevAttestedBotR3HonestSettleReadLateTrips: the delivery is in escrow
// and settles (height 820) about 50 minutes before the settlement deadline,
// in time for the bridge. The bot is down across the deadline and restarts
// 10 minutes after it: its first read of the delivery is "settled". The
// node's credit record (CRED) says it was credited before the deadline, so
// nothing trips, nothing says "a loss", and the "signed but not settled"
// alert the restart raised gets its correction. An early ack-breaker of
// another purchase's trip does not disarm this one's day 22.
func TestRevAttestedBotR3HonestSettleReadLateTrips(t *testing.T) {
	h := newHarness(t)
	r := settleOne(t, h, 1) // stamped at 50
	deadline := r.CreatedAt + int64(RefundTimeout/time.Second)
	h.q.loc[r.QwidTxHash] = qwid.LocInEscrow // included at 100
	h.q.height = 100
	h.q.pending = []qwid.PendingTx{{Hash: r.QwidTxHash, Pool: "escrow", MaturesAt: 100 + qwid.EscrowDelayBlocks}}
	h.chain.now = deadline - 3*3600 // settles in ~2 h: no late-settle alert
	_ = h.e.Step()
	if h.al.count("may be after the settlement deadline") != 0 {
		t.Fatalf("setup: alerted late: %q", h.al.msgs)
	}
	// Bot down. On chain the delivery settles at 820, ~50 min before the
	// deadline. The bot restarts 10 min after the deadline.
	h.reopen()
	h.q.loc[r.QwidTxHash], h.q.pending = qwid.LocSettled, nil
	h.q.credit = map[[32]byte]qwid.Credit{r.QwidTxHash: {Settled: 820, SettledTime: deadline - 3000, Included: 100, IncludedTime: deadline - 3000 - 720*10}}
	h.q.height = 900
	h.chain.now = deadline + 600
	before := len(h.al.msgs)
	_ = h.e.Step()
	h.chain.now += 60
	_ = h.e.Step()
	t.Logf("state %s, tripped %v", h.rec(1).State, h.st.BreakerTripped())
	for i, m := range h.al.msgs[before:] {
		t.Logf("alert %d: %s", i+1, m)
	}
	if len(h.st.BreakerTripped()) != 0 || h.al.count("a loss") != 0 {
		t.Errorf("a delivery credited before the settlement deadline but first read settled after it (bot down) trips the breaker or is alerted as a loss")
	}
	// The restart's first alert is the store-only "signed but not settled ...
	// cancel it while it is in escrow, then refund"; the correction must
	// follow it, or the operator cancels and refunds an honest delivery.
	restart := h.al.msgs[before:]
	if len(restart) != 2 || !strings.Contains(restart[0], "purchase 1: delivery") || !strings.Contains(restart[0], "signed but not settled on QWID") || !strings.Contains(restart[0], "cancel it while it is in escrow, then refund") ||
		!strings.Contains(restart[1], `settled on QWID; it is no longer at risk of the settlement deadline; disregard the earlier "signed but not settled" alert - do not cancel or refund on it`) {
		t.Errorf("want the restart's unsettled alert, then its correction: %q", restart)
	}
	if h.rec(1).State != store.StateSettled {
		t.Errorf("state %s, want settled", h.rec(1).State)
	}
	// The operator acknowledges early to resume sales (before the purchase
	// is confirmed). It is then still unconfirmed at day 22.
	acked, err := h.st.AckBreaker()
	if err != nil {
		t.Fatal(err)
	}
	h.cfg.CheckConfirmation = func(store.Record) error { return errStatic("execution reverted: DeliveryUnproven") }
	h.reopen()
	h.chain.now = r.CreatedAt + int64(ConfirmDeadline/time.Second) + 60
	_ = h.e.Step()
	t.Logf("acked %v; at day 22 + 1 min: state %s, tripped %v", acked, h.rec(1).State, h.st.BreakerTripped())
	if h.rec(1).State == store.StateSettled && len(h.st.BreakerTripped()) == 0 {
		t.Errorf("after an early ack-breaker the purchase, still unconfirmed at day 22, never trips the breaker again")
	}
}

// TestRevAttestedBotR3SeenRejectsOnPrimaryAlone: one Refunded read from the
// primary, which the witness does not share, neither rejects nor accepts a
// Pending purchase: it stays Seen, the witness-refund alert goes out, and it
// is accepted once the primary reads Pending again.
func TestRevAttestedBotR3SeenRejectsOnPrimaryAlone(t *testing.T) {
	h := newHarness(t)
	h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) { return eth.StatusPending, nil }
	h.cfg.WitnessHeadStatus = func(uint64) (uint8, error) { return eth.StatusPending, nil }
	h.reopen()
	h.purchase(1, 500*1e8)
	h.chain.status[1] = eth.StatusRefunded // the primary alone
	_ = h.e.Step()
	if h.rec(1).State != store.StateSeen || len(h.chain.accepted) != 0 || h.al.count("the primary Ethereum RPC reads it refunded") != 1 {
		t.Errorf("one Refunded read from the primary: state %s, accepts %d, alerts %q", h.rec(1).State, len(h.chain.accepted), h.al.msgs)
	}
	h.chain.status[1] = eth.StatusPending
	_ = h.e.Step()
	t.Logf("state %s, accepts %d, alerts %q", h.rec(1).State, len(h.chain.accepted), h.al.msgs)
	if h.rec(1).State == store.StateRejected && len(h.al.msgs) == 0 {
		t.Errorf("REPRODUCED: one Refunded read from the primary rejected a Pending purchase for good, unalerted")
	}
	if h.rec(1).State != store.StateAccepted {
		t.Errorf("primary back to Pending: state %s, want accepted", h.rec(1).State)
	}

	// A refund the witness's finalized block reads too rejects, alerted.
	h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) { return eth.StatusRefunded, nil }
	h.reopen()
	h.purchase(2, 500*1e8)
	h.chain.status[2] = eth.StatusRefunded
	_ = h.e.Step()
	if h.rec(2).State != store.StateRejected || h.al.count("purchase 2: refunded on Ethereum before acceptance; record rejected") != 1 {
		t.Errorf("final refund: state %s, alerts %q", h.rec(2).State, h.al.msgs)
	}
	for _, m := range h.al.msgs {
		if strings.Contains(m, "purchase 2") && strings.Contains(m, "witness reads") {
			t.Errorf("final refund alerted as a witness disagreement: %q", m)
		}
	}
}
