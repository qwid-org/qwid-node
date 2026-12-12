package engine

// Review rev-attested-bot (audit 2026-12-09): the engine against the owner's
// 7-day proof grace (confirm until createdAt + 22 days) and the delivery
// budget's inclusion allowance. Adopted from lanes/rev-attested-bot (findings
// 1-4); the reproductions now pin the fixes, LateAcceptLocksBuyer inverted.

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/cmd/saleBot/eth"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
)

// TestRevAttestedBotConfirmInProofGrace: in attested mode confirm() succeeds
// only once two attesters approved, which they may do only 129 QWID blocks
// after the credit and by hand. QwidSale accepts confirm() until createdAt +
// REFUND_TIMEOUT + PROOF_GRACE (day 22), and a2c48ed1 moved the witness check
// (eth.Deployment.CheckConfirmation) there. A delivery that settled before
// day 15 and whose approvals land on day 15 + 1 h must still be confirmed by
// the bot: the purchase is Accepted, the witness simulation passes.
func TestRevAttestedBotConfirmInProofGrace(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 500*1e8)
	created := h.chain.purchases[0].CreatedAt
	h.step() // accept
	h.step() // build and broadcast
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	settle := int64(50 + qwid.EscrowDelayBlocks)
	h.q.height = settle
	h.step() // settled (before day 15)
	if h.rec(1).State != store.StateSettled {
		t.Fatalf("not settled: %+v", h.rec(1))
	}
	approved := false
	h.e.cfg.CheckConfirmation = func(store.Record) error {
		if !approved {
			return errors.New("confirm would revert: DeliveryUnproven (attesters have not approved yet)")
		}
		return nil
	}
	h.q.height = settle + 6
	_ = h.e.Step() // the simulation fails: no approvals yet
	if len(h.chain.confirmed) != 0 {
		t.Fatal("confirmed before the attesters approved")
	}

	// Day 15 + 1 h: inside PROOF_GRACE. Two attesters approved (129 blocks
	// after the credit, by hand); the purchase is still Accepted.
	h.chain.now = created + int64(RefundTimeout/time.Second) + 3600
	approved = true
	h.q.height = settle + 200
	_ = h.e.Step()
	t.Logf("day 15 + 1 h: status %d, confirmed %v, alerts %q", h.chain.status[1], h.chain.confirmed, h.al.msgs)
	if _, ok := h.chain.confirmed[1]; !ok {
		t.Errorf("REPRODUCED: the bot did not confirm a settled, attested delivery inside the 7-day proof grace (day 15 + 1 h); the buyer can refund on day 22 and keep the QWD")
	}
	if h.al.count("proof deadline passed; buyer can reclaim payment") > 0 && h.chain.status[1] == eth.StatusAccepted {
		t.Errorf("REPRODUCED: the bot tells the operator the buyer can reclaim the payment at day 15, but an Accepted purchase refunds only from day 22")
	}
}

// TestRevAttestedBotDeadlineAlertDay15: AlertDeadlines warns that "the buyer
// can refund in N minutes" counted to day 15, for a settled (so Accepted)
// purchase that refunds only from day 22.
func TestRevAttestedBotDeadlineAlertDay15(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 500*1e8)
	created := h.chain.purchases[0].CreatedAt
	h.step()
	h.step()
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	h.step()
	h.e.cfg.CheckConfirmation = func(store.Record) error { return errors.New("DeliveryUnproven") }
	h.chain.now = created + int64(RefundTimeout/time.Second) - 1800 // day 15 - 30 min
	h.e.AlertDeadlines()
	t.Logf("alerts at day 15 - 30 min: %q", h.al.msgs)
	for _, m := range h.al.msgs {
		if strings.Contains(m, "the buyer can refund in 30 minutes") {
			t.Errorf("REPRODUCED: deadline alert counts to day 15 for an Accepted purchase (refund opens on day 22): %q", m)
		}
	}
}

// TestRevAttestedBotLateInclusionUnnoticed: the budget floor counts an
// inclusion allowance of 180 blocks, but nothing bounds the inclusion of a
// delivery the bot broadcast: past the accept deadline the bot stops
// re-broadcasting a pending delivery and waits silently; the transaction stays
// includable for MaxTransactionAgeBlocks (8,640) after its stamp. Here it is
// included two hours before day 15 and settles after it - no alert before the
// credit, and the operator learns of it only when it is too late to cancel
// in escrow.
func TestRevAttestedBotLateInclusionUnnoticed(t *testing.T) {
	h := newHarness(t)
	h.cfg.AcceptMargin = 9915 * time.Second // the attested floor, as main.go sets it at the least
	h.reopen()
	h.purchase(1, 500*1e8)
	created := h.chain.purchases[0].CreatedAt
	h.step() // accept
	h.step() // build and broadcast, stamped at height 50
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocPending
	// The pool holds it (gas price 1, the cheapest) while the clock passes the
	// last moment a settlement before day 15 is likely.
	h.chain.now = created + int64(RefundTimeout/time.Second) - 9915 + 60
	h.q.height = 50 + 6000
	before := len(h.al.msgs)
	h.step()
	pendingAlerts := h.al.msgs[before:]
	// Included now (still within its age): in escrow until after day 15.
	h.q.loc[r.QwidTxHash] = qwid.LocInEscrow
	h.chain.now = created + int64(RefundTimeout/time.Second) - 2*3600
	h.q.height = 50 + 6500
	h.step()
	escrowAlerts := h.al.msgs[before:]
	t.Logf("alerts while pending past the budget: %q; while in escrow settling after day 15: %q", pendingAlerts, escrowAlerts)
	if !strings.Contains(strings.Join(pendingAlerts, "\n"), "is not included at height 6050") {
		t.Errorf("REPRODUCED: a delivery still pooled past the inclusion allowance raised no alert: %q", pendingAlerts)
	}
	if !strings.Contains(strings.Join(escrowAlerts, "\n"), "may be after the settlement deadline") {
		t.Errorf("REPRODUCED: a delivery still pooled past the budget, then included so that it settles after day 15, raised no alert while it could still be cancelled in escrow")
	}
}

// TestRevAttestedBotLateAcceptLocksBuyer (inverted): accept() may be sent
// only until acceptFinality before acceptDeadline, so an accept() sent in
// the last minutes (a bot that was down) is not sent at all and the purchase
// refunds from day 15; an accept() sent before that cutoff whose finality
// still lands after acceptDeadline is alerted once for ownerRefund.
func TestRevAttestedBotLateAcceptLocksBuyer(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 500*1e8)
	created := h.chain.purchases[0].CreatedAt
	deadline := created + int64((RefundTimeout-4*time.Hour)/time.Second)
	h.chain.now = deadline - 60
	h.step()
	if r := h.rec(1); r.State != store.StateSeen || len(h.chain.accepted) != 0 || h.al.count("purchase 1 not accepted: within 4h20m0s of the refund timeout") != 1 {
		t.Fatalf("accept() sent a minute before the delivery deadline: %+v accepted=%v alerts %q", r, h.chain.accepted, h.al.msgs)
	}

	h = newHarness(t)
	h.purchase(1, 500*1e8)
	created = h.chain.purchases[0].CreatedAt
	deadline = created + int64((RefundTimeout-4*time.Hour)/time.Second)
	h.chain.now = deadline - int64(acceptFinality/time.Second) - 1 // the last second accept() is sent
	h.chain.finStatus = map[uint64]uint8{1: eth.StatusPending}     // accept() mined, not yet final
	h.step()
	if h.rec(1).State != store.StateAccepted {
		t.Fatalf("not accepted at the last second: %+v", h.rec(1))
	}
	h.chain.now = deadline - 1 // still not final: no build, no alert
	h.step()
	if h.b.calls != 0 || h.al.count("past its delivery deadline") != 0 {
		t.Fatalf("builds %d, alerts %q", h.b.calls, h.al.msgs)
	}
	h.chain.now = deadline + 60 // final 21 minutes after it was sent
	delete(h.chain.finStatus, 1)
	h.step()
	h.chain.now += 3600
	h.step()
	t.Logf("state %s, builds %d, alerts %q", h.rec(1).State, h.b.calls, h.al.msgs)
	if h.b.calls != 0 || h.al.count("purchase 1: accepted on Ethereum but past its delivery deadline (4h0m0s before day 15) with no delivery built") != 1 || h.al.count("ownerRefund it now") != 1 {
		t.Errorf("REPRODUCED: accept() final after the delivery deadline: builds %d, alerts %q - want no build and one ownerRefund alert", h.b.calls, h.al.msgs)
	}
}
