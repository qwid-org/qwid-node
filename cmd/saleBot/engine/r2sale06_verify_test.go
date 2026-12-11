package engine

// Adopted from the verification of the sale06 follow-up at a6cd1457
// (review-final/sale06-followup.md, "Verification at a6cd1457"): the three
// tests that failed there (R1, R2 twice) are inverted and pin the fixes;
// RealRefundWaitsForWitnessFinality held; PerRecordDeadlineCost, a
// measurement there, is bounded here (R4).

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/cmd/saleBot/eth"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
)

// rev4Chain also replaces the primary's Accept.
type rev4Chain struct {
	*rev3Chain
	accept func(id uint64) error
}

func (c *rev4Chain) Accept(id uint64, intent [32]byte) error { return c.accept(id) }

// R1: the deadline check runs before each record of every phase, so a gas
// spike that stalls confirm() for the settled purchase and accept() for 13
// new purchases (5 minutes each) still raises the "day before" alert in time
// the refund deadline.
func TestRev4SeenPhaseAlertsDeadlineInTime(t *testing.T) {
	h := rev3SettledN(t, 1)
	deadline := h.rec(1).CreatedAt + int64(ConfirmDeadline/time.Second)
	passAt := deadline - int64(graceAlertMargin/time.Second) - 60
	for i := uint64(2); i <= 14; i++ {
		h.chain.add(eth.Purchase{ID: i, Qwid: buyerQwid, QwdAmount: 1e8, CreatedAt: passAt - int64(WithdrawalPeriod/time.Second) - 60})
	}
	stuck := func(uint64) error {
		h.chain.now += 300
		return errors.New("waiting for the transaction to be mined: context deadline exceeded")
	}
	spike := &rev4Chain{rev3Chain: &rev3Chain{revChain: &revChain{fakeChain: h.chain}, confirm: stuck}, accept: stuck}
	rev3Restart(t, h, spike)
	h.chain.now = passAt
	alertAt := int64(0)
	for pass := 0; pass < 3; pass++ {
		start := h.chain.now
		_ = h.e.Step()
		if alertAt == 0 && h.al.count("the buyer can refund in") > 0 {
			alertAt = start
		}
	}
	if h.rec(1).State != store.StateSettled || h.al.count("the buyer can refund in") != 1 {
		t.Fatalf("want the settled purchase alerted once: %s, %q", h.rec(1).State, h.al.msgs)
	}
	if alertAt >= deadline-int64(graceAlertMargin/time.Second)+3600 || h.al.count("refund in 0 minutes") != 0 {
		t.Fatalf("deadline alert in the pass starting at deadline%+d s: %q", alertAt-deadline, h.al.msgs)
	}
}

// R2: a delivery settled on QWID while only the primary reads Refunded stays
// signed (refundFinal); its deadline alert says so and not to cancel.
func TestRev4HeldSignedDeadlineText(t *testing.T) {
	h := newHarness(t)
	h.cfg.WitnessFinalizedStatus = h.chain.FinalizedStatus
	h.cfg.WitnessHeadStatus = h.chain.Status
	h.reopen()
	h.purchase(1, 500*1e8)
	h.step()
	h.step()
	h.q.loc[h.rec(1).QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	lying := &rev3Chain{revChain: &revChain{fakeChain: h.chain}, status: func(uint64) (uint8, error) { return eth.StatusRefunded, nil }}
	rev3Restart(t, h, lying)
	deadline := h.rec(1).CreatedAt + int64(ConfirmDeadline/time.Second)
	for now := h.chain.now; now < deadline; now += 1800 {
		h.chain.now = now
		_ = h.e.Step()
	}
	if h.rec(1).State != store.StateSigned || h.al.count("cancel it while it is in escrow") != 0 ||
		h.al.count("settled on QWID but held as signed: the primary Ethereum RPC reads the purchase refunded") != 1 {
		t.Fatalf("state %s; alerts %q", h.rec(1).State, h.al.msgs)
	}
}

// R2, the VOID hold: the delivery reads settled on QWID but VOID gives no
// clean answer (noVoidRecord), so the record stays signed; its deadline
// alert, a day before day 22, says so and not to cancel, also when the bot
// restarts in that day (the hold is stored: the first deadline check of a
// pass comes before the delivery is located).
func TestRev4HeldSignedByVoidCheckDeadlineText(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 500*1e8)
	h.step()
	h.step()
	h.q.loc[h.rec(1).QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	h.q.voidErr = errors.New("Invalid operation")
	deadline := h.rec(1).CreatedAt + int64(ConfirmDeadline/time.Second)
	for now := h.chain.now; now < deadline-int64(graceAlertMargin/time.Second); now += 1800 {
		h.chain.now = now
		_ = h.e.Step()
	}
	if h.al.count("the buyer can refund in")+h.al.count("the settlement deadline") != 0 {
		t.Fatalf("alerted before the last day: %q", h.al.msgs)
	}
	rev3Restart(t, h, h.chain)
	h.chain.now = deadline - 1800
	_ = h.e.Step()
	if h.rec(1).State != store.StateSigned || h.al.count("cancel it while it is in escrow") != 0 ||
		h.al.count(`settled on QWID but held as signed: the node gives no clean "no void record" answer`) != 1 {
		t.Fatalf("state %s; alerts %q", h.rec(1).State, h.al.msgs)
	}
}

// N3, a real refund: the primary and the witness's head read Refunded, the
// witness's finalized block not yet. The delivery is in escrow; the "cancel
// it" alert waits for the witness's finalized block.
func TestRev4RealRefundWaitsForWitnessFinality(t *testing.T) {
	h := newHarness(t)
	fin := uint8(eth.StatusAccepted)
	h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) { return fin, nil }
	h.cfg.WitnessHeadStatus = h.chain.Status
	h.reopen()
	h.purchase(1, 500*1e8)
	h.step()
	h.step()
	h.q.loc[h.rec(1).QwidTxHash] = qwid.LocInEscrow
	h.step()
	h.chain.status[1] = eth.StatusRefunded
	for i := 0; i < 5; i++ {
		_ = h.e.Step()
	}
	before := h.al.count("cancel it or drain")
	fin = eth.StatusRefunded
	_ = h.e.Step()
	after := h.al.count("cancel it or drain")
	if before != 0 || after != 1 || len(h.al.msgs) != 1 {
		t.Errorf("want no alert of any kind before the witness's finality and the cancel alert after it: %q", h.al.msgs)
	}
}

// R4: a pass calls AlertDeadlines once per record, so it scans the store at
// most once a minute of the bot's clock, and a scan copies no transaction
// bytes. 3,000 calls at one time scan once; one scan allocates far less than
// the 3,000 records' transaction bytes (12 MB).
func TestRev4PerRecordDeadlineCost(t *testing.T) {
	const k = 3000
	recs := map[uint64]store.Record{}
	for i := 1; i <= k; i++ {
		st := store.StateSigned
		if i%4 == 0 {
			st = store.StateSettled
		}
		recs[uint64(i)] = store.Record{ID: uint64(i), State: st, QwdAmount: 1e8, CreatedAt: 1_000_000, QwidTxHash: [32]byte{byte(i), byte(i >> 8)}, QwidTxBytes: make([]byte, 4000)}
	}
	b, err := json.Marshal(struct{ Records map[uint64]store.Record }{recs})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "s.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	clock := int64(1_000_100)
	e := New(Config{Clock: func() time.Time { return time.Unix(clock, 0) }}, st, nil, nil, nil, &alerts{})
	measure := func(calls int) (time.Duration, uint64) {
		var m0, m1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m0)
		start := time.Now()
		for i := 0; i < calls; i++ {
			e.AlertDeadlines()
		}
		d := time.Since(start)
		runtime.ReadMemStats(&m1)
		return d, m1.TotalAlloc - m0.TotalAlloc
	}
	d, alloc := measure(k)
	t.Logf("%d calls at one time: %v, %d KB", k, d, alloc>>10)
	if d > 250*time.Millisecond || alloc > 32<<20 {
		t.Fatalf("%d calls at one time took %v and allocated %d MB", k, d, alloc>>20)
	}
	clock += 59
	if _, alloc := measure(1); alloc > 64<<10 {
		t.Fatalf("scanned again 59 s later: %d KB", alloc>>10)
	}
	clock++
	_, alloc = measure(1)
	t.Logf("one scan a minute later: %d KB", alloc>>10)
	if alloc < 64<<10 || alloc > 6<<20 {
		t.Fatalf("one scan a minute later allocated %d KB (no scan, or the transaction bytes copied)", alloc>>10)
	}
}

// R1, the other phases: a stuck status read for each of 13 purchases parked
// in AcceptSent, Accepted or Foreign does not hold back the settled
// purchase's deadline alert either.
func TestRev4AcceptPhasesAlertDeadlineInTime(t *testing.T) {
	for _, state := range []store.State{store.StateAcceptSent, store.StateAccepted, store.StateForeign} {
		t.Run(string(state), func(t *testing.T) {
			h := rev3SettledN(t, 1)
			deadline := h.rec(1).CreatedAt + int64(ConfirmDeadline/time.Second)
			passAt := deadline - int64(graceAlertMargin/time.Second) - 60
			for i := uint64(2); i <= 14; i++ {
				r := store.Record{ID: i, QwdAmount: 1e8, CreatedAt: passAt - int64(WithdrawalPeriod/time.Second) - 60, State: store.StateSeen}
				if err := h.st.Put(r); err != nil {
					t.Fatal(err)
				}
				path := map[store.State][]store.State{store.StateAcceptSent: {store.StateAcceptSent}, store.StateAccepted: {store.StateAcceptSent, store.StateAccepted}, store.StateForeign: {store.StateForeign}}[state]
				for _, s := range path {
					r.State = s
					if err := h.st.Put(r); err != nil {
						t.Fatal(err)
					}
				}
			}
			stuck := func(uint64) error {
				h.chain.now += 300
				return errors.New("waiting for the transaction to be mined: context deadline exceeded")
			}
			slow := &rev3Chain{revChain: &revChain{fakeChain: h.chain}, confirm: stuck, status: func(id uint64) (uint8, error) {
				if id == 1 {
					return h.chain.Status(id)
				}
				return 0, stuck(id)
			}}
			rev3Restart(t, h, slow)
			h.chain.now = passAt
			alertAt := int64(0)
			for pass := 0; pass < 3; pass++ {
				start := h.chain.now
				_ = h.e.Step()
				if alertAt == 0 && h.al.count("the buyer can refund in") > 0 {
					alertAt = start
				}
			}
			if h.rec(1).State != store.StateSettled || h.al.count("the buyer can refund in") != 1 {
				t.Fatalf("want the settled purchase alerted once: %s, %q", h.rec(1).State, h.al.msgs)
			}
			if alertAt >= deadline-int64(graceAlertMargin/time.Second)+3600 || h.al.count("refund in 0 minutes") != 0 {
				t.Fatalf("deadline alert in the pass starting at deadline%+d s: %q", alertAt-deadline, h.al.msgs)
			}
		})
	}
}

// R2: a delivery alerted while in escrow that settles in the last hour
// before day 15 and is then held (the VOID check) gets, at the next scan, a
// correction of the "cancel it" text that says it is held.
func TestRev4HoldFoundAfterDeadlineAlert(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 500*1e8)
	h.step()
	h.step()
	h.q.loc[h.rec(1).QwidTxHash] = qwid.LocInEscrow
	deadline := h.rec(1).CreatedAt + int64(RefundTimeout/time.Second)
	h.chain.now = deadline - 1800
	_ = h.e.Step()
	if h.al.count("cancel it while it is in escrow") != 1 {
		t.Fatalf("want the in-escrow deadline alert: %q", h.al.msgs)
	}
	h.q.loc[h.rec(1).QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	h.q.voidErr = errors.New("Invalid operation")
	for i := 0; i < 2; i++ {
		h.chain.now += 60
		_ = h.e.Step()
	}
	if h.rec(1).State != store.StateSigned || h.al.count("settled on QWID but held as signed") != 1 {
		t.Fatalf("state %s; alerts %q", h.rec(1).State, h.al.msgs)
	}
}
