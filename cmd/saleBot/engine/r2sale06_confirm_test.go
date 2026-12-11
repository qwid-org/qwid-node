package engine

// Adopted from lane r4-web (audit run 4, 731543a): saleBot engine after 7099ae3.
//
// TestResearchR4WebDeliveryHookBeforeBuild: R2-SALE-06's delivery side. The
// engine asks Config.CheckDelivery (main.go wires it to the independent
// -eth-witness-rpc, eth.Deployment.CheckDelivery) before it builds a delivery.
// Guard: the CheckDelivery call in accepted() (engine.go:542-547).
//
// R2-SALE-06's confirm side. settled() took the purchase status and the
// confirm receipt from the primary RPC only and stored Confirmed (terminal).
// Now it stores Confirmed only once the witness (Config.WitnessFinalizedStatus)
// reads Confirmed at its finalized block, and when the witness does not see a
// confirm() the primary reports (Config.WitnessHeadStatus) it alerts and
// confirms through the witness checks (storeConfirmed's send):
// TestResearchR4WebConfirmTrustsPrimary (lane r4-web) and the sale06
// review's TestRevSale06* (lane rev-sale06).

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/cmd/saleBot/eth"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
)

func r4WitnessHarness(t *testing.T, check func(store.Record) error) *harness {
	h := newHarness(t)
	h.cfg.CheckDelivery = check
	h.reopen()
	return h
}

func TestResearchR4WebDeliveryHookBeforeBuild(t *testing.T) {
	// The primary RPC reports a purchase the witness does not know.
	var asked []uint64
	h := r4WitnessHarness(t, func(r store.Record) error {
		asked = append(asked, r.ID)
		return errors.New("independent Ethereum view disagrees on purchase 1")
	})
	h.purchase(1, 500*1e8)
	h.step() // accept (primary)
	err := h.e.Step()
	r := h.rec(1)
	t.Logf("witness refuses: step err %v; record %s; builds %d; broadcasts %d; hook asked for %v", err, r.State, h.b.calls, len(h.q.broadcasts), asked)
	if h.b.calls != 0 || len(h.q.broadcasts) != 0 || r.State != store.StateAccepted {
		t.Errorf("R2-SALE-06 delivery side: a delivery was built although the witness refused it")
	}
	if len(asked) == 0 {
		t.Errorf("the witness hook was never asked before building")
	}

	// Control: the witness agrees.
	h2 := r4WitnessHarness(t, func(store.Record) error { return nil })
	h2.purchase(1, 500*1e8)
	h2.step()
	h2.step()
	if h2.b.calls != 1 || h2.rec(1).State != store.StateSigned {
		t.Fatalf("control: builds %d, state %s", h2.b.calls, h2.rec(1).State)
	}

	// The re-broadcast of a still-pending delivery is gated too (engine.go:632).
	refuse := false
	var asked3 int
	h3 := r4WitnessHarness(t, func(store.Record) error {
		asked3++
		if refuse {
			return errors.New("witness: purchase refunded")
		}
		return nil
	})
	h3.purchase(1, 500*1e8)
	h3.step()
	h3.step()
	r3 := h3.rec(1)
	h3.q.loc[r3.QwidTxHash] = qwid.LocPending
	refuse = true
	before := len(h3.q.broadcasts)
	_ = h3.e.Step()
	t.Logf("re-broadcast with the witness refusing: broadcasts %d -> %d, hook calls %d", before, len(h3.q.broadcasts), asked3)
	if len(h3.q.broadcasts) != before {
		t.Errorf("a pending delivery was re-broadcast although the witness refused it")
	}
}

// r4LyingPrimary answers as a dishonest or faulty RPC provider would: the
// purchase reads Confirmed although no confirm() was ever mined.
type r4LyingPrimary struct {
	*fakeChain
	truth   map[uint64]uint8
	confirm int
}

func (c *r4LyingPrimary) Confirm(id uint64, h [32]byte) error {
	c.confirm++
	return nil // a receipt the provider made up; the true chain is unchanged
}

func TestResearchR4WebConfirmTrustsPrimary(t *testing.T) {
	var hookCalls int
	for _, mode := range []string{"status", "receipt"} {
		h := r4WitnessHarness(t, func(store.Record) error { hookCalls++; return nil })
		lying := &r4LyingPrimary{fakeChain: h.chain, truth: map[uint64]uint8{}}
		h.cfg.WitnessFinalizedStatus = func(id uint64) (uint8, error) { return lying.truth[id], nil }
		h.e = New(h.cfg, h.st, lying, h.q, h.b.build, h.al)
		h.e.stamp = fakeStamp
		h.purchase(1, 500*1e8)
		created := h.chain.purchases[0].CreatedAt
		h.step() // accept
		h.step() // build and broadcast (witness agrees)
		r := h.rec(1)
		h.q.loc[r.QwidTxHash] = qwid.LocSettled
		h.q.height = 50 + qwid.EscrowDelayBlocks
		h.step() // settled
		h.q.height += 6
		lying.truth[1] = eth.StatusAccepted // what an honest node would answer
		if mode == "status" {
			h.chain.status[1] = eth.StatusConfirmed // the provider lies about the status
		}
		before := hookCalls
		h.step()
		r = h.rec(1)
		t.Logf("%s: stored %s; confirm() sent %d; witness hook calls during confirm %d; true chain status %d",
			mode, r.State, lying.confirm, hookCalls-before, lying.truth[1])
		// The witness never sees it: one alert long before day 15 - at once
		// when the primary reads Confirmed, witnessSeen after the bot's own
		// confirm() when only the receipt is made up - and never Confirmed.
		h.chain.now += int64(witnessSeen / time.Second)
		h.step()
		h.step()
		if n := h.al.count("the witness does not"); n != 1 || h.rec(1).State != store.StateSettled {
			t.Errorf("%s: %d witness alerts (want 1), state %s: %q", mode, n, h.rec(1).State, h.al.msgs)
		}
		// Day 15: the buyer refunds the still-Accepted purchase on the true chain.
		h.chain.now = created + int64(RefundTimeout/time.Second)
		h.chain.status[1] = eth.StatusRefunded
		h.step()
		r = h.rec(1)
		t.Logf("%s, after the buyer's refund at day 15: stored %s; alerts %q", mode, r.State, h.al.msgs)
		if r.State == store.StateConfirmed && lying.truth[1] == eth.StatusAccepted {
			refundAlert := false
			for _, m := range h.al.msgs {
				refundAlert = refundAlert || strings.Contains(m, "refund")
			}
			if !refundAlert {
				t.Errorf("R2-SALE-06 CONFIRM SIDE REPRODUCED (%s): settled() stored the terminal Confirmed from the primary RPC alone while the purchase stayed Accepted; the buyer's refund at day 15 goes unnoticed and the buyer keeps the QWD", mode)
			}
		}
	}
}

// revChain wraps the fake chain (sale06 review): lieStatus makes Status answer
// Confirmed whatever the true chain says; fakeReceipt makes Confirm answer
// success without changing the chain (a swallowed transaction, a made-up
// receipt).
type revChain struct {
	*fakeChain
	lieStatus   bool
	fakeReceipt bool
	confirmErrs int // Confirm fails this many times first (not counted)
	confirms    int
}

func (c *revChain) Status(id uint64) (uint8, error) {
	if c.lieStatus {
		return eth.StatusConfirmed, nil
	}
	return c.fakeChain.Status(id)
}

func (c *revChain) Confirm(id uint64, h [32]byte) error {
	if c.confirmErrs > 0 {
		c.confirmErrs--
		return errors.New("insufficient funds for gas")
	}
	c.confirms++
	if c.fakeReceipt {
		return nil
	}
	return c.fakeChain.Confirm(id, h)
}

// revSettled brings purchase 1 to Settled with SettleConfirmations passed and
// the witness hook reading the true chain (finalized == head in the fake).
func revSettled(t *testing.T) (*harness, *revChain, int64) {
	h := newHarness(t)
	rc := &revChain{fakeChain: h.chain}
	h.cfg.WitnessFinalizedStatus = func(id uint64) (uint8, error) { return rc.fakeChain.status[id], nil }
	h.e = New(h.cfg, h.st, rc, h.q, h.b.build, h.al)
	h.e.stamp = fakeStamp
	h.purchase(1, 500*1e8)
	created := h.chain.purchases[0].CreatedAt
	h.step() // accept
	h.step() // build, broadcast
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	h.step() // settled
	if h.rec(1).State != store.StateSettled {
		t.Fatalf("setup: state %s", h.rec(1).State)
	}
	h.q.height += 6
	return h, rc, created
}

// Sale06 review F1: a primary that reads Confirmed (no confirm() ever mined)
// ended every confirm attempt, with no alert while the purchase could still be
// confirmed. Now the bot alerts at once and confirms through the witness.
// Guard: storeConfirmed's send (the default case) and the fall-through in
// settled().
func TestRevSale06LyingStatusEndsConfirmSilently(t *testing.T) {
	h, rc, created := revSettled(t)
	rc.lieStatus = true
	deadline := created + int64(RefundTimeout/time.Second)
	for now := h.chain.now; now < deadline; now += 3600 {
		h.chain.now = now
		h.step()
	}
	h.chain.now = deadline - 1
	h.step()
	before := len(h.al.msgs)
	t.Logf("until the deadline: confirms sent %d, alerts %d, state %s, true status %d",
		rc.confirms, before, h.rec(1).State, h.chain.status[1])
	if rc.confirms == 0 && before == 0 {
		t.Errorf("R2-SALE-06 HARM STILL REPRODUCED: the primary's Confirmed stopped every confirm() and no alert was raised before the refund deadline; the buyer keeps the QWD and the refund")
	}
	if rc.confirms != 1 || h.chain.status[1] != eth.StatusConfirmed || h.rec(1).State != store.StateConfirmed {
		t.Errorf("want one confirm() mined and stored: confirms %d, true status %d, state %s", rc.confirms, h.chain.status[1], h.rec(1).State)
	}
	if n := h.al.count("the witness does not"); n != 1 || before != 1 {
		t.Errorf("want exactly one alert naming the disagreement, got %d of %d: %q", n, before, h.al.msgs)
	}
}

// Sale06 review F2: a primary that fakes the confirm receipt: the bot
// re-sends confirm() every pass and alerts once, witnessSeen after its first
// confirm(), that the witness does not see it. Guard: the default case of
// storeConfirmed on the receipt path.
func TestRevSale06FakeReceiptNoAlertBeforeDeadline(t *testing.T) {
	h, rc, created := revSettled(t)
	rc.fakeReceipt = true
	deadline := created + int64(ConfirmDeadline/time.Second)
	passes := 0
	for now := h.chain.now; now < deadline; now += 3600 {
		h.chain.now = now
		h.step()
		passes++
		if passes == 1 && len(h.al.msgs) != 0 {
			t.Errorf("alerted on the pass that sent confirm(): %q", h.al.msgs)
		}
	}
	t.Logf("passes %d, confirms sent %d, alerts before deadline %q", passes, rc.confirms, h.al.msgs)
	if len(h.al.msgs) == 0 {
		t.Errorf("no alert before the deadline although the witness never read the confirm the primary reported mined (%d times)", rc.confirms)
	}
	if n := h.al.count("the witness does not"); n != 1 {
		t.Errorf("want exactly one disagreement alert, got %q", h.al.msgs)
	}
	// D2: the purchase still unconfirmed an hour before the deadline is
	// alerted before the buyer can refund.
	if n := h.al.count("not stored as confirmed; the buyer can refund in"); n != 1 {
		t.Errorf("want one deadline alert before the deadline, got %q", h.al.msgs)
	}
	if rc.confirms != passes || h.rec(1).State != store.StateSettled {
		t.Errorf("confirms %d over %d passes, state %s", rc.confirms, passes, h.rec(1).State)
	}
}

// One alert per purchase and kind (sale06 review: no repeated alert; since
// the follow-up review's N1 each kind has its own key, so one cannot hide
// another): the primary lies Confirmed, the bot confirms, the witness sees it
// at its head but its finalized block never moves - the disagreement alert
// once, then the finality alert once.
func TestWitnessAlertsOncePerKind(t *testing.T) {
	h, rc, _ := revSettled(t)
	h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) { return eth.StatusAccepted, nil }
	h.cfg.WitnessHeadStatus = func(id uint64) (uint8, error) { return rc.fakeChain.status[id], nil }
	h.e = New(h.cfg, h.st, rc, h.q, h.b.build, h.al)
	h.e.stamp = fakeStamp
	rc.lieStatus = true
	for i := 0; i < 4; i++ {
		h.step()
		h.chain.now += 3600
	}
	if rc.confirms != 1 || h.chain.status[1] != eth.StatusConfirmed || h.rec(1).State != store.StateSettled {
		t.Fatalf("confirms %d, true status %d, state %s", rc.confirms, h.chain.status[1], h.rec(1).State)
	}
	if len(h.al.msgs) != 2 || h.al.count("the witness does not") != 1 || h.al.count("at its head but not at its finalized block") != 1 {
		t.Fatalf("want one alert of each kind, got %q", h.al.msgs)
	}
}

// The witness clock starts at the first confirm() that succeeds, not at an
// attempt that failed (confirmer out of gas): the witness gets its
// witnessSeen grace on the pass that confirms.
func TestWitnessClockStartsAtFirstMinedConfirm(t *testing.T) {
	h, rc, _ := revSettled(t)
	h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) { return eth.StatusAccepted, nil }
	h.cfg.WitnessHeadStatus = func(uint64) (uint8, error) { return eth.StatusAccepted, nil } // lags a block
	h.e = New(h.cfg, h.st, rc, h.q, h.b.build, h.al)
	h.e.stamp = fakeStamp
	rc.confirmErrs = 1
	if err := h.e.Step(); err == nil || h.rec(1).ConfirmSince != 0 {
		t.Fatalf("failed confirm: err %v, ConfirmSince %d", err, h.rec(1).ConfirmSince)
	}
	h.chain.now += 3600
	h.step()
	if rc.confirms != 1 || h.rec(1).ConfirmSince != h.chain.now || len(h.al.msgs) != 0 {
		t.Fatalf("confirms %d, ConfirmSince %d (now %d), alerts %q", rc.confirms, h.rec(1).ConfirmSince, h.chain.now, h.al.msgs)
	}
}

// Sale06 review F1 (the head half) and D1/D2: the witness sees confirm() at
// its head but not at its finalized block. Silent within witnessFinalityAlert
// of the confirm() on the bot's own clock, then one alert - also after a
// restart, since the clock (Record.ConfirmSince) is in the store.
func TestWitnessFinalityStallAlertsAfterRestart(t *testing.T) {
	h := newHarness(t)
	h.cfg.WitnessFinalizedStatus = h.chain.FinalizedStatus
	h.cfg.WitnessHeadStatus = h.chain.Status
	h.reopen()
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	h.step()
	h.q.height += 6
	h.chain.finStatus = map[uint64]uint8{1: eth.StatusAccepted} // the witness's finalized block lags
	sent := h.chain.now
	h.step() // confirm() mined at the head
	if len(h.chain.confirmed) != 1 || h.rec(1).ConfirmSince != sent {
		t.Fatalf("confirms %d, ConfirmSince %d, want %d", len(h.chain.confirmed), h.rec(1).ConfirmSince, sent)
	}
	h.chain.now = sent + int64(witnessFinalityAlert/time.Second) - 1
	h.step()
	if len(h.al.msgs) != 0 {
		t.Fatalf("alerted within Ethereum finality: %q", h.al.msgs)
	}
	h.reopen() // a restart keeps the clock
	h.chain.now++
	h.step()
	h.step()
	if n := h.al.count("not at its finalized block"); n != 1 || len(h.al.msgs) != 1 {
		t.Fatalf("want one finality alert after the restart, got %q", h.al.msgs)
	}
	if len(h.chain.confirmed) != 1 || h.rec(1).State != store.StateSettled {
		t.Fatalf("confirms %d, state %s", len(h.chain.confirmed), h.rec(1).State)
	}
	delete(h.chain.finStatus, 1)
	h.step()
	if h.rec(1).State != store.StateConfirmed {
		t.Fatalf("state %s once final", h.rec(1).State)
	}
}

// Adopted from the dcfd294e review (lane rev-sale06, scratch-dcfd, D1), on
// the bot's clock: a bot restarted more often than the alert bound still
// alerts, because the clock (Record.ConfirmSince) is in the store. The
// witness sees confirm() at its head; its finalized block never moves.
func TestRevDcfdRestartResetsClock(t *testing.T) {
	h, rc, _ := revSettled(t)
	h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) { return eth.StatusAccepted, nil }
	h.cfg.WitnessHeadStatus = func(id uint64) (uint8, error) { return rc.fakeChain.status[id], nil }
	h.e = New(h.cfg, h.st, rc, h.q, h.b.build, h.al)
	h.e.stamp = fakeStamp
	h.step() // confirm() mined
	for i := 0; i < 4; i++ {
		h.q.height += 300
		h.chain.now += 50 * 60
		h.step()
		// restart
		h.e = New(h.cfg, h.st, rc, h.q, h.b.build, h.al)
		h.e.stamp = fakeStamp
		h.step()
	}
	t.Logf("200 minutes without finality across 4 restarts: alerts %q", h.al.msgs)
	if n := h.al.count("not at its finalized block"); n == 0 {
		t.Errorf("no witness alert after 200 minutes because every restart reset the clock")
	}
}

// D2: a settled purchase that cannot be confirmed for a reason the witness
// alerts do not see (here the confirmer cannot pay gas) is alerted once
// graceAlertMargin before the refund deadline, not at it.
func TestUnconfirmedAlertBeforeDeadline(t *testing.T) {
	h, rc, created := revSettled(t)
	rc.confirmErrs = 1 << 30
	deadline := created + int64(ConfirmDeadline/time.Second)
	// A pass a minute before the margin, then one at it (AlertDeadlines
	// scans at most once a minute of the bot's clock, R2-SALE-06 R4).
	h.chain.now = deadline - int64(graceAlertMargin/time.Second) - 60
	_ = h.e.Step()
	if n := h.al.count("the buyer can refund in"); n != 0 {
		t.Fatalf("alerted early: %q", h.al.msgs)
	}
	h.chain.now += 60
	_ = h.e.Step()
	_ = h.e.Step()
	if n := h.al.count("the buyer can refund in 1440 minutes"); n != 1 {
		t.Fatalf("want one deadline alert, got %q", h.al.msgs)
	}
	// D2: an unreachable QWID node does not hold the alert back (Step stops
	// at its first QWID read; the main loop skips Step while the node is
	// unreachable and calls AlertDeadlines alone).
	h.reopen()
	h.q.refreshErr = errors.New("node down")
	_ = h.e.Step()
	h.reopen()
	h.e.AlertDeadlines()
	if n := h.al.count("the buyer can refund in"); n != 3 {
		t.Fatalf("no deadline alert while the QWID node is down: %q", h.al.msgs)
	}
}

// Sale06 review F4: witness reads that fail - after a mined confirm() or
// before sending one - keep the record settled (fail-closed) and alert once
// witnessDownAlert after the first failure; a success re-arms the alert.
func TestWitnessDownAlertsOnce(t *testing.T) {
	h := newHarness(t)
	down := true
	read := func(id uint64) (uint8, error) {
		if down {
			return 0, errors.New("dial tcp: i/o timeout")
		}
		return h.chain.status[id], nil
	}
	h.cfg.WitnessFinalizedStatus = read
	h.cfg.WitnessHeadStatus = read
	h.reopen()
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	h.step()
	h.q.height += 6
	start := h.chain.now
	err := h.e.Step() // confirm() mined; the witness read fails
	if err == nil || !strings.Contains(err.Error(), "confirm() mined per the primary RPC; witness read") {
		t.Fatalf("Step error %v", err)
	}
	h.chain.now = start + int64(witnessDownAlert/time.Second) - 1
	_ = h.e.Step()
	if len(h.al.msgs) != 0 {
		t.Fatalf("alerted before witnessDownAlert: %q", h.al.msgs)
	}
	h.chain.now++
	_ = h.e.Step()
	_ = h.e.Step()
	if n := h.al.count("witness Ethereum RPC reads have failed"); n != 1 || len(h.al.msgs) != 1 {
		t.Fatalf("want one witness-down alert, got %q", h.al.msgs)
	}
	if h.rec(1).State != store.StateSettled {
		t.Fatalf("state %s while the witness is down", h.rec(1).State)
	}
	down = false
	h.step()
	if h.rec(1).State != store.StateConfirmed {
		t.Fatalf("state %s once the witness answers", h.rec(1).State)
	}

	// Before sending: a pre-send check that fails sends nothing, with a text
	// that says confirm() was not sent. It counts toward the alert only while
	// the witness's status read fails too (down); a witness that answers and
	// refuses (the proof not relayed yet) raises no down alert.
	for _, down := range []bool{true, false} {
		h2 := newHarness(t)
		h2.cfg.CheckConfirmation = func(store.Record) error { return errors.New("witness check failed") }
		h2.cfg.WitnessFinalizedStatus = func(id uint64) (uint8, error) {
			if down {
				return 0, errors.New("dial tcp: i/o timeout")
			}
			return h2.chain.status[id], nil
		}
		h2.reopen()
		h2.purchase(1, 1e8)
		h2.step()
		h2.step()
		r = h2.rec(1)
		h2.q.loc[r.QwidTxHash] = qwid.LocSettled
		h2.q.height = 50 + qwid.EscrowDelayBlocks
		h2.step()
		h2.q.height += 6
		if err := h2.e.Step(); err == nil || !strings.Contains(err.Error(), "confirm() not sent; pre-send check") {
			t.Fatalf("down %v: Step error %v", down, err)
		}
		h2.chain.now += int64(witnessDownAlert / time.Second)
		_ = h2.e.Step()
		want := 0
		if down {
			want = 1
		}
		if len(h2.chain.confirmed) != 0 || h2.al.count("witness Ethereum RPC reads have failed") != want {
			t.Fatalf("down %v: confirms %d, alerts %q", down, len(h2.chain.confirmed), h2.al.msgs)
		}
	}
}

// F4 residual: a witness whose status reads work but which keeps refusing or
// failing the confirm() simulation alerts once per purchase, on the witness
// key, witnessFinalityAlert after the first failure on the bot's clock, also
// across a restart; a passing simulation clears the clock. Guard: the
// CheckFailSince clock in confirmCheckFailed.
func TestWitnessSimulationFailingAlertsOnce(t *testing.T) {
	h := newHarness(t)
	failing := true
	h.cfg.CheckConfirmation = func(store.Record) error {
		if failing {
			return errors.New("execution reverted: DeliveryUnproven")
		}
		return nil
	}
	h.cfg.WitnessFinalizedStatus = func(id uint64) (uint8, error) { return h.chain.status[id], nil }
	h.reopen()
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	h.step()
	h.q.height += 6
	start := h.chain.now
	_ = h.e.Step() // the first refused simulation starts the clock
	h.chain.now = start + int64(witnessFinalityAlert/time.Second) - 1
	_ = h.e.Step()
	if n := h.al.count("refused or failed the confirm() simulation"); n != 0 {
		t.Fatalf("alerted early: %q", h.al.msgs)
	}
	h.reopen() // the clock is kept in the store
	h.chain.now++
	_ = h.e.Step()
	_ = h.e.Step()
	if n := h.al.count("has failed for 60 minutes, last because the witness Ethereum RPC, which answers, refused or failed the confirm() simulation"); n != 1 || len(h.chain.confirmed) != 0 || h.rec(1).State != store.StateSettled {
		t.Fatalf("alerts %q, confirms %d, state %s", h.al.msgs, len(h.chain.confirmed), h.rec(1).State)
	}
	failing = false
	h.step()
	if got := h.rec(1); got.State != store.StateConfirmed || got.CheckFailSince != 0 {
		t.Fatalf("state %s, clock %d once the simulation passes", got.State, got.CheckFailSince)
	}
}

// The honest path: confirm() is mined, the witness reads it final only later.
// The record stays settled, no second confirm() is sent, and it is stored
// Confirmed once the witness's finalized block shows it.
func TestConfirmedStoredOnlyOnceWitnessFinal(t *testing.T) {
	h := newHarness(t)
	witness := eth.StatusAccepted
	h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) { return witness, nil }
	h.cfg.WitnessHeadStatus = h.chain.Status
	h.reopen()
	h.purchase(1, 1e8)
	h.step()
	h.step()
	r := h.rec(1)
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	h.step()
	h.q.height += 6
	h.step() // confirm() mined; the witness's finalized block is older
	h.step()
	if len(h.chain.confirmed) != 1 || h.rec(1).State != store.StateSettled {
		t.Fatalf("before the witness's finality: confirms %d, state %s", len(h.chain.confirmed), h.rec(1).State)
	}
	witness = eth.StatusConfirmed
	h.step()
	if h.rec(1).State != store.StateConfirmed || len(h.chain.confirmed) != 1 || len(h.al.msgs) != 0 {
		t.Fatalf("after the witness's finality: state %s, confirms %d, alerts %q", h.rec(1).State, len(h.chain.confirmed), h.al.msgs)
	}
}
