package engine

// Adopted from the review of the sale06 follow-up (7db5f1c0, findings N1 to
// N8): the tests that failed on it (N1 to N5) now pin the fix, the
// PrimaryRefunded one inverted; the others pin rules that held, among them
// the gaps G3 (WitnessDownReArms) and G7 (WitnessStatusPath). The tests from
// TestRev3SignedRefundNeedsWitness on came with the fixes (N3 in signed() and
// settled(), N7, N2 in signed()).

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/cmd/saleBot/eth"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
)

// rev3Chain lets a test replace the primary's Status and Confirm and see each
// Confirm that the primary reports mined.
type rev3Chain struct {
	*revChain
	status    func(id uint64) (uint8, error)
	confirm   func(id uint64) error
	onConfirm func()
}

func (c *rev3Chain) Status(id uint64) (uint8, error) {
	if c.status != nil {
		return c.status(id)
	}
	return c.revChain.Status(id)
}

func (c *rev3Chain) Confirm(id uint64, h [32]byte) error {
	if c.confirm != nil {
		return c.confirm(id)
	}
	err := c.revChain.Confirm(id, h)
	if err == nil && c.onConfirm != nil {
		c.onConfirm()
	}
	return err
}

// rev3Restart reopens the store file and starts a new Engine on chain, as a
// process restart does (alerted map and memory clocks empty).
func rev3Restart(t *testing.T, h *harness, chain eth.Chain) {
	t.Helper()
	st, err := store.Open(h.path)
	if err != nil {
		t.Fatal(err)
	}
	h.st = st
	h.e = New(h.cfg, st, chain, h.q, h.b.build, h.al)
	h.e.stamp = fakeStamp
}

// rev3SettledN brings purchases 1..n (one creation time) to Settled, with
// SettleConfirmations passed, on the honest fake chain.
func rev3SettledN(t *testing.T, n int) *harness {
	h := newHarness(t)
	h.cfg.WitnessFinalizedStatus = h.chain.FinalizedStatus
	h.cfg.WitnessHeadStatus = h.chain.Status
	h.reopen()
	for i := 1; i <= n; i++ {
		h.purchase(uint64(i), 1e8)
	}
	h.step()
	h.step()
	for i := 1; i <= n; i++ {
		h.q.loc[h.rec(uint64(i)).QwidTxHash] = qwid.LocSettled
	}
	h.q.height = 50 + qwid.EscrowDelayBlocks
	h.step()
	for i := 1; i <= n; i++ {
		if st := h.rec(uint64(i)).State; st != store.StateSettled {
			t.Fatalf("setup: purchase %d %s", i, st)
		}
	}
	h.q.height += 6
	return h
}

// F1 re-check, strongest primary: it reads Confirmed AND swallows every
// confirm(). The bot alerts at once, keeps sending confirm() through the
// witness checks, and raises the deadline alert; it never stores Confirmed.
// The QWID height stays fixed (D2: no QWID clock any more).
func TestRev3F1LyingAndSwallowingPrimary(t *testing.T) {
	h, rc, created := revSettled(t)
	rc.lieStatus, rc.fakeReceipt = true, true
	deadline := created + int64(ConfirmDeadline/time.Second)
	start := h.chain.now
	h.step()
	first := append([]string(nil), h.al.msgs...)
	for now := start + 60; now < deadline; now += 600 {
		h.chain.now = now
		_ = h.e.Step()
	}
	t.Logf("first pass alerts %q; until the deadline: confirms %d, alerts %q, state %s, true status %d",
		first, rc.confirms, h.al.msgs, h.rec(1).State, h.chain.status[1])
	if len(first) != 1 || h.al.count("the witness does not") != 1 {
		t.Errorf("want the disagreement alert on the first pass and once only")
	}
	if h.al.count("the buyer can refund in") != 1 {
		t.Errorf("want one deadline alert")
	}
	if h.rec(1).State != store.StateSettled || rc.confirms < 2 {
		t.Errorf("state %s, confirms %d", h.rec(1).State, rc.confirms)
	}
}

// F2 re-check at the bound: a made-up receipt is alerted exactly witnessSeen
// after the first confirm(), not before; the QWID height never moves (D2).
func TestRev3F2AlertAtWitnessSeen(t *testing.T) {
	h, rc, _ := revSettled(t)
	rc.fakeReceipt = true
	t0 := h.chain.now
	height := h.q.height
	h.step()
	h.chain.now = t0 + int64(witnessSeen/time.Second) - 1
	h.step()
	early := len(h.al.msgs)
	h.chain.now++
	h.step()
	t.Logf("confirms %d, alerts before %d, after %q, ConfirmSince %d (t0 %d), QWID height %d -> %d", rc.confirms, early, h.al.msgs, h.rec(1).ConfirmSince, t0, height, h.q.height)
	if early != 0 || h.al.count("the witness does not") != 1 {
		t.Errorf("want no alert before witnessSeen and one at it")
	}
}

// D1 re-check: the fake-receipt primary with a restart every minute; the
// clock is in the store, so the alert still comes at witnessSeen.
func TestRev3D1RestartEveryMinute(t *testing.T) {
	h, rc, _ := revSettled(t)
	rc.fakeReceipt = true
	t0 := h.chain.now
	h.step()
	alertAt := int64(-1)
	for i := 1; i <= 4; i++ {
		rev3Restart(t, h, rc)
		h.chain.now = t0 + int64(60*i)
		_ = h.e.Step()
		if alertAt < 0 && h.al.count("the witness does not") > 0 {
			alertAt = h.chain.now - t0
		}
	}
	t.Logf("4 restarts over 4 minutes: confirms %d, first alert at t0+%d s, alerts %d (one per restart once due: alertOnce is memory-only), ConfirmSince %d (t0 %d)",
		rc.confirms, alertAt, h.al.count("the witness does not"), h.rec(1).ConfirmSince, t0)
	if alertAt != int64(witnessSeen/time.Second) {
		t.Errorf("alert at %d s, want at witnessSeen: the restarts reset the witness clock", alertAt)
	}
}

// D2 re-check: the deadline alert needs neither chain nor the QWID node: a
// pass that stops at the encryption refresh (node down) still raises it.
func TestRev3D2DeadlineAlertNodeDown(t *testing.T) {
	h, _, created := revSettled(t)
	deadline := created + int64(ConfirmDeadline/time.Second)
	h.q.refreshErr = errors.New("node down")
	h.chain.now = deadline - int64(graceAlertMargin/time.Second) - 60 // scans at most once a minute (R4)
	err1 := h.e.Step()
	before := len(h.al.msgs)
	h.chain.now += 60
	err2 := h.e.Step()
	t.Logf("step errors %v / %v; alerts before the margin %d, at it %q", err1, err2, before, h.al.msgs)
	if before != 0 || h.al.count("the buyer can refund in 1440 minutes") != 1 {
		t.Errorf("want the deadline alert exactly graceAlertMargin before the deadline with the node down")
	}
}

// F4 re-check: the witness's status reads fail; alert at witnessDownAlert on
// the bot's clock, fail-closed meanwhile.
func TestRev3F4WitnessDownAlerts(t *testing.T) {
	h, rc, _ := revSettled(t)
	rc.lieStatus = true
	h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) { return 0, errors.New("dial tcp: i/o timeout") }
	rev3Restart(t, h, rc)
	t0 := h.chain.now
	var errs []string
	for i := 0; i <= 5; i++ {
		h.chain.now = t0 + int64(60*i)
		if err := h.e.Step(); err != nil {
			errs = append(errs, err.Error())
		}
		if i == 4 && len(h.al.msgs) != 0 {
			t.Errorf("alert before witnessDownAlert: %q", h.al.msgs)
		}
	}
	t.Logf("first error %q; alerts %q; confirms %d; state %s", errs[0], h.al.msgs, rc.confirms, h.rec(1).State)
	if h.al.count("witness Ethereum RPC reads have failed") != 1 || rc.confirms != 0 || h.rec(1).State != store.StateSettled {
		t.Errorf("want one witness-down alert, nothing sent, still settled")
	}
}

// F4: the down alert is re-armed by a witness success (the commit's test
// covers one outage only).
func TestRev3WitnessDownReArms(t *testing.T) {
	h, rc, _ := revSettled(t)
	down := true
	h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) {
		if down {
			return 0, errors.New("timeout")
		}
		return eth.StatusAccepted, nil // finality stalled: never stored
	}
	h.cfg.WitnessHeadStatus = func(id uint64) (uint8, error) { return h.chain.status[id], nil }
	rev3Restart(t, h, rc)
	t0 := h.chain.now
	for s := int64(0); s <= 900; s += 60 {
		h.chain.now = t0 + s
		down = s < 360 || s >= 420
		_ = h.e.Step()
	}
	n := h.al.count("reads have failed")
	t.Logf("outages t0..t0+300 and t0+420..t0+900: down alerts %d; confirms %d; alerts %q", n, rc.confirms, h.al.msgs)
	if n != 2 {
		t.Errorf("want one down alert per outage, got %d", n)
	}
}

// F4 residual: a witness that answers one read in five never raises the down
// alert (each success restarts the clock).
func TestRev3WitnessFlappingNoDownAlert(t *testing.T) {
	h, rc, _ := revSettled(t)
	reads := 0
	h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) {
		reads++
		if reads%5 != 0 {
			return 0, errors.New("timeout")
		}
		return eth.StatusAccepted, nil
	}
	h.cfg.WitnessHeadStatus = func(id uint64) (uint8, error) { return h.chain.status[id], nil }
	rev3Restart(t, h, rc)
	t0 := h.chain.now
	for s := int64(0); s <= 7200; s += 60 {
		h.chain.now = t0 + s
		_ = h.e.Step()
	}
	t.Logf("2 h, 4 of 5 witness reads failing: down alerts %d, all alerts %q", h.al.count("reads have failed"), h.al.msgs)
	// Known limit (N8, runbook): one success restarts the down clock; the
	// per-purchase finality alert still comes.
	if h.al.count("at its head but not at its finalized block") != 1 {
		t.Errorf("want the finality alert while the witness flaps")
	}
}

// The witness-status path (no commit test): the primary reads Confirmed, the
// witness's finalized block reads Refunded. One alert, nothing sent, nothing
// stored.
func TestRev3WitnessStatusPath(t *testing.T) {
	h, rc, _ := revSettled(t)
	rc.lieStatus = true
	h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) { return eth.StatusRefunded, nil }
	rev3Restart(t, h, rc)
	for i := 0; i < 5; i++ {
		h.chain.now += 600
		h.step()
	}
	t.Logf("alerts %q, confirms %d, state %s", h.al.msgs, rc.confirms, h.rec(1).State)
	if h.al.count("at its finalized block; not stored as confirmed") != 1 || len(h.al.msgs) != 1 || rc.confirms != 0 || h.rec(1).State != store.StateSettled {
		t.Errorf("want one witness-status alert, no confirm(), still settled")
	}
}

// Store compatibility: a store written before 7db5f1c0 (no ConfirmSince, no
// CheckFailSince) holding a settled purchase whose confirm() is mined (the
// witness sees it at its head only). The first pass starts the finality clock
// without an alert or a send; the finality alert comes an hour later.
func TestRev3OldStoreFile(t *testing.T) {
	h, rc, _ := revSettled(t)
	h.chain.status[1] = eth.StatusConfirmed // mined by the old binary
	if err := h.st.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(h.path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for _, v := range raw["Records"].(map[string]any) {
		delete(v.(map[string]any), "ConfirmSince")
		delete(v.(map[string]any), "CheckFailSince")
	}
	if b, err = json.Marshal(raw); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) { return eth.StatusAccepted, nil }
	h.cfg.WitnessHeadStatus = func(id uint64) (uint8, error) { return h.chain.status[id], nil }
	rev3Restart(t, h, rc)
	t0 := h.chain.now
	h.step()
	first := len(h.al.msgs)
	since := h.rec(1).ConfirmSince
	h.chain.now = t0 + int64(witnessFinalityAlert/time.Second)
	h.step()
	t.Logf("old file: first pass alerts %d, confirms %d, ConfirmSince %d (t0 %d); an hour on: %q, state %s", first, rc.confirms, since, t0, h.al.msgs, h.rec(1).State)
	if first != 0 || rc.confirms != 0 || since != t0 || h.al.count("at its head but not at its finalized block") != 1 || h.rec(1).State != store.StateSettled {
		t.Errorf("old store file read wrong")
	}
}

// N1: the simulation alert (an honest purchase whose delivery proof takes
// over an hour to relay) and the F2 disagreement alert for a later made-up
// receipt have keys of their own: one does not hide the other.
func TestRev3CheckFailAlertKeepsDisagreement(t *testing.T) {
	h, rc, created := revSettled(t)
	relayed := false
	h.cfg.CheckConfirmation = func(store.Record) error {
		if !relayed {
			return errors.New("execution reverted: DeliveryUnproven")
		}
		return nil
	}
	rev3Restart(t, h, rc)
	t0 := h.chain.now
	for now := t0; now <= t0+3600; now += 300 {
		h.chain.now = now
		_ = h.e.Step()
	}
	simAlert := h.al.count("refused or failed the confirm() simulation")
	// The proof is relayed; from now on the primary fakes every receipt.
	relayed, rc.fakeReceipt = true, true
	deadline := created + int64(RefundTimeout/time.Second)
	relayAt := h.chain.now + 60
	firstOther := int64(-1)
	for now := relayAt; now < deadline; now += 300 {
		h.chain.now = now
		_ = h.e.Step()
		if firstOther < 0 && len(h.al.msgs) > simAlert {
			firstOther = now
		}
	}
	t.Logf("simulation alerts %d; confirms after relay %d; disagreement alerts %d; next alert %d min after the relay, %d min before the deadline; alerts %q",
		simAlert, rc.confirms, h.al.count("the witness does not"), (firstOther-relayAt)/60, (deadline-firstOther)/60, h.al.msgs)
	if simAlert != 1 || h.al.count("the witness does not") != 1 || firstOther-relayAt > int64(witnessSeen/time.Second)+300 {
		t.Errorf("LOST ALERT: the made-up receipts (%d confirm() never mined) raised no disagreement alert in time", rc.confirms)
	}
}

// N2: confirm()s stuck unmined (a gas spike: WaitMined runs to the
// primary's 5-minute timeout) make one pass over 13 settled purchases last 65
// minutes; the deadline is checked before each record too, so the alert due
// graceAlertMargin before the refund deadline comes in that pass, not after
// it.
func TestRev3DeadlineAlertLateOnSlowPass(t *testing.T) {
	const n = 13
	h := rev3SettledN(t, n)
	created := h.rec(1).CreatedAt
	deadline := created + int64(ConfirmDeadline/time.Second)
	stuck := &rev3Chain{revChain: &revChain{fakeChain: h.chain}, confirm: func(uint64) error {
		h.chain.now += 300
		return errors.New("confirm 0xabc: context deadline exceeded")
	}}
	rev3Restart(t, h, stuck)
	deadline -= int64(graceAlertMargin / time.Second) // the alert is due here
	h.chain.now = deadline - 60
	alertAt := int64(0)
	for pass := 0; pass < 3; pass++ {
		start := h.chain.now
		_ = h.e.Step()
		t.Logf("pass %d: deadline%+d s .. deadline%+d s", pass, start-deadline, h.chain.now-deadline)
		if alertAt == 0 && h.al.count("the buyer can refund in") > 0 {
			alertAt = start
		}
	}
	t.Logf("deadline alerts %d, first raised at deadline%+d s; alerts %q", h.al.count("the buyer can refund in"), alertAt-deadline, h.al.msgs)
	if alertAt >= deadline || h.al.count("the buyer can refund in") != n || h.al.count("refund in 0 minutes") != 0 {
		t.Errorf("LATE: the deadline alert for %d purchases came %d s after it was due (the first pass, 65 minutes long, started 1 min before)", n, alertAt-deadline)
	}
}

// N3 (pre-existing on dev): the primary alone reads Refunded; the witness
// reads Accepted at its finalized block and its head. The settled record is
// not halted: one alert, and once the primary tells the truth it is confirmed.
func TestRev3PrimaryRefundedDoesNotHaltAlone(t *testing.T) {
	h, rc, _ := revSettled(t)
	h.cfg.WitnessHeadStatus = func(id uint64) (uint8, error) { return h.chain.status[id], nil }
	lying := &rev3Chain{revChain: rc, status: func(uint64) (uint8, error) { return eth.StatusRefunded, nil }}
	rev3Restart(t, h, lying)
	h.step()
	lying.status = nil // the primary tells the truth again
	h.step()
	h.step()
	t.Logf("state %s, note %q, confirms %d, true status %d, alerts %q", h.rec(1).State, h.rec(1).Note, rc.confirms, h.chain.status[1], h.al.msgs)
	if h.rec(1).State != store.StateConfirmed || rc.confirms != 1 || h.al.count("reads it refunded, the witness reads status 2") != 1 {
		t.Errorf("HALTED ON THE PRIMARY'S WORD: want one alert and the purchase confirmed")
	}
}

// N4: after a reorg drops a mined confirm() that the witness had read at its
// head (both RPCs agree), the bot confirms again; the witness's head one
// block behind the primary's receipt gets the witnessSeen grace again,
// measured from the re-send.
func TestRev3ResendAfterReorgNoGrace(t *testing.T) {
	h, rc, _ := revSettled(t)
	lag := 0
	h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) { return eth.StatusAccepted, nil }
	h.cfg.WitnessHeadStatus = func(id uint64) (uint8, error) {
		if lag > 0 {
			lag--
			return eth.StatusAccepted, nil
		}
		return h.chain.status[id], nil
	}
	c := &rev3Chain{revChain: rc, onConfirm: func() { lag = 1 }}
	rev3Restart(t, h, c)
	t0 := h.chain.now
	h.step() // confirm() mined; the witness lags one read: grace
	first := len(h.al.msgs)
	h.chain.now += 30
	h.step() // the witness sees it at its head: finality wait
	h.chain.now = t0 + 600
	h.chain.status[1] = eth.StatusAccepted // a reorg drops it on both RPCs
	h.step()                               // confirm() again; the witness lags one read
	t.Logf("first confirm: alerts %d (grace); after the re-send at t0+600: confirms %d, ConfirmSince %d (t0 %d), alerts %q", first, rc.confirms, h.rec(1).ConfirmSince, t0, h.al.msgs)
	if first != 0 || rc.confirms != 2 || h.al.count("the witness does not") != 0 || h.rec(1).ConfirmSince != t0+600 {
		t.Errorf("FALSE ALERT: an honest re-send after a reorg alerted at once (the first confirm() with the same lag had the grace) because ConfirmSince kept the first confirm()")
	}
}

// N5: a delivery signed and broadcast whose escrow has not settled when the
// QWID node goes down (or the QWID chain stalls) stays signed; it is alerted
// an hour before the refund deadline, while an escrow cancellation can still
// stop it.
func TestRev3DeadlineAlertMissesSignedRecord(t *testing.T) {
	for _, mode := range []string{"node down", "chain stalled"} {
		h := newHarness(t)
		h.cfg.WitnessFinalizedStatus = h.chain.FinalizedStatus
		h.cfg.WitnessHeadStatus = h.chain.Status
		h.reopen()
		h.purchase(1, 500*1e8)
		created := h.chain.purchases[0].CreatedAt
		h.step() // accept
		h.step() // build, broadcast
		h.q.loc[h.rec(1).QwidTxHash] = qwid.LocInEscrow
		h.step()
		if st := h.rec(1).State; st != store.StateSigned {
			t.Fatalf("setup: %s", st)
		}
		if mode == "node down" {
			h.q.refreshErr = errors.New("node down")
		}
		deadline := created + int64(RefundTimeout/time.Second)
		for now := h.chain.now; now < deadline; now += 600 {
			h.chain.now = now
			_ = h.e.Step()
		}
		t.Logf("%s: state %s at the deadline, alerts %q", mode, h.rec(1).State, h.al.msgs)
		if h.rec(1).State != store.StateSigned || h.al.count("signed but not settled on QWID; it can be confirmed only if it settles within") != 1 {
			t.Errorf("%s: NO ALERT before the refund deadline for a broadcast delivery still in escrow", mode)
		}
	}
}

// N3 in signed(): the primary alone reads Refunded while the delivery is in
// escrow and once it settles - no "cancel it" alert, no halt, one
// disagreement alert. With the witness's finalized block reading Refunded
// too, both come as before.
func TestRev3SignedRefundNeedsWitness(t *testing.T) {
	for _, witnessToo := range []bool{false, true} {
		h := newHarness(t)
		h.cfg.WitnessFinalizedStatus = h.chain.FinalizedStatus
		h.cfg.WitnessHeadStatus = h.chain.Status
		h.reopen()
		h.purchase(1, 500*1e8)
		h.step() // accept
		h.step() // build, broadcast
		h.q.loc[h.rec(1).QwidTxHash] = qwid.LocInEscrow
		h.step()
		if st := h.rec(1).State; st != store.StateSigned {
			t.Fatalf("setup: %s", st)
		}
		var chain eth.Chain = &rev3Chain{revChain: &revChain{fakeChain: h.chain}, status: func(uint64) (uint8, error) { return eth.StatusRefunded, nil }}
		if witnessToo {
			h.chain.status[1] = eth.StatusRefunded
			chain = h.chain
		}
		rev3Restart(t, h, chain)
		h.step()
		escrow := h.al.count("was refunded on Ethereum while its delivery")
		h.q.loc[h.rec(1).QwidTxHash] = qwid.LocSettled
		h.q.height = 50 + qwid.EscrowDelayBlocks
		h.step()
		st := h.rec(1).State
		t.Logf("witness reads Refunded too: %v; escrow alerts %d, state %s, alerts %q", witnessToo, escrow, st, h.al.msgs)
		if witnessToo {
			if escrow != 1 || st != store.StateHalted || h.al.count("settled but the purchase was refunded") != 1 {
				t.Errorf("a refund both RPCs read: want the escrow alert and the halt")
			}
		} else if escrow != 0 || st != store.StateSigned || h.al.count("reads it refunded, the witness reads status 2") != 1 {
			t.Errorf("HALTED OR ALERTED ON THE PRIMARY'S WORD")
		}
	}
}

// N3 in settled(): a refund the witness's finalized block reads too halts the
// record as before; a witness that does not answer halts nothing (the down
// clock runs).
func TestRev3SettledRefundNeedsWitness(t *testing.T) {
	for _, down := range []bool{false, true} {
		h, rc, _ := revSettled(t)
		rc.status[1] = eth.StatusRefunded
		if down {
			h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) { return 0, errors.New("timeout") }
		}
		rev3Restart(t, h, rc)
		err := h.e.Step()
		st := h.rec(1).State
		t.Logf("witness down: %v; step error %v, state %s, alerts %q", down, err, st, h.al.msgs)
		if down {
			if err == nil || st != store.StateSettled {
				t.Errorf("halted on the primary's word while the witness was down")
			}
		} else if st != store.StateHalted || h.al.count("payment refunded after native delivery settled") != 1 {
			t.Errorf("a refund both RPCs read did not halt")
		}
	}
}

// N7: a pre-send check that fails at the primary (its finalized delivery
// intent read, ErrPrimaryCheck) alerts after the hour naming the primary; the
// witness is neither read nor blamed, even while it is down.
func TestRev3PrimaryCheckFailureNamesThePrimary(t *testing.T) {
	h, rc, _ := revSettled(t)
	reads := 0
	h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) { reads++; return 0, errors.New("witness timeout") }
	h.cfg.CheckConfirmation = func(store.Record) error {
		return fmt.Errorf("%w: finalized delivery intent: context deadline exceeded", ErrPrimaryCheck)
	}
	rev3Restart(t, h, rc)
	t0 := h.chain.now
	for now := t0; now <= t0+3600; now += 300 {
		h.chain.now = now
		_ = h.e.Step()
	}
	t.Logf("witness reads %d, alerts %q", reads, h.al.msgs)
	if h.al.count("last at the primary Ethereum RPC") != 1 || h.al.count("witness") != 0 || reads != 0 || rc.confirms != 0 {
		t.Errorf("want one alert naming the primary, the witness neither read nor named, nothing sent")
	}
}

// N2 in signed(): status reads stuck at the primary (5 minutes each) make
// one pass over 13 signed deliveries in escrow last 65 minutes; the deadline
// alert still comes before the refund deadline.
func TestRev3SlowSignedPassAlertsDeadlineInTime(t *testing.T) {
	const n = 13
	h := newHarness(t)
	for i := uint64(1); i <= n; i++ {
		h.purchase(i, 1e8)
	}
	h.step() // accept
	h.step() // build, broadcast
	for i := uint64(1); i <= n; i++ {
		h.q.loc[h.rec(i).QwidTxHash] = qwid.LocInEscrow
	}
	h.step()
	deadline := h.rec(1).CreatedAt + int64(RefundTimeout/time.Second)
	slow := &rev3Chain{revChain: &revChain{fakeChain: h.chain}, status: func(id uint64) (uint8, error) {
		h.chain.now += 300
		return h.chain.status[id], nil
	}}
	rev3Restart(t, h, slow)
	h.chain.now = deadline - 61*60
	alertAt := int64(0)
	for pass := 0; pass < 3; pass++ {
		start := h.chain.now
		_ = h.e.Step()
		if alertAt == 0 && h.al.count("signed but not settled on QWID") > 0 {
			alertAt = start
		}
	}
	t.Logf("first raised in the pass starting at deadline%+d s; alerts %q", alertAt-deadline, h.al.msgs)
	if h.rec(1).State != store.StateSigned || alertAt >= deadline || h.al.count("signed but not settled on QWID") != n || h.al.count("within 0 minutes") != 0 {
		t.Errorf("LATE: the signed-delivery deadline alert came after the refund deadline")
	}
}
