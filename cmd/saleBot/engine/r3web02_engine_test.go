package engine

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/cmd/saleBot/eth"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
	"github.com/qwid-org/qwid-node/common"
)

// settleOne accepts, builds and settles purchase id (stamped at the current
// QWID height) and leaves the height SettleConfirmations above the settlement.
// Errors of the steps are ignored: a refused confirm() of an earlier purchase
// fails every Step.
func settleOne(t *testing.T, h *harness, id uint64) store.Record {
	t.Helper()
	h.purchase(id, 1e8)
	_ = h.e.Step() // accept
	_ = h.e.Step() // build, broadcast
	r := h.rec(id)
	if r.State != store.StateSigned {
		t.Fatalf("purchase %d: setup state %s", id, r.State)
	}
	return r
}

// R3-WEB-02 circuit breaker, the inverted TestResearchR3WebRefundAfterSettledStopsBot:
// a delivery still unconfirmed when the buyer can refund (day 22) trips it from
// the store alone (the QWID node down); from then on no purchase is accepted
// and no delivery built, also after a restart, while a delivery already
// signed settles and is confirmed. ack-breaker reopens it; the acknowledged
// purchase never trips it again, another one does.
func TestBreakerStopsAcceptAndDelivery(t *testing.T) {
	h := newHarness(t)
	h.cfg.CheckConfirmation = func(r store.Record) error {
		if r.ID == 1 {
			return errors.New("execution reverted: DeliveryUnproven")
		}
		return nil
	}
	h.reopen()
	r1 := settleOne(t, h, 1)
	created1 := r1.CreatedAt
	h.q.loc[r1.QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	_ = h.e.Step() // settled
	h.q.height += 6
	_ = h.e.Step() // confirm() refused: never confirmed
	if st := h.rec(1).State; st != store.StateSettled {
		t.Fatalf("purchase 1: %s", st)
	}

	// Purchase 4, delivered an hour before the trip, is in escrow when the
	// breaker trips; it settles well before its own settlement deadline (one
	// settled after it would trip the breaker itself, R2-A).
	trip := created1 + int64(ConfirmDeadline/time.Second)
	h.chain.now = trip - 3600
	r4 := settleOne(t, h, 4)
	h.q.loc[r4.QwidTxHash] = qwid.LocInEscrow
	h.chain.now = trip - 60
	h.purchase(3, 1e8)
	_ = h.e.Step() // accepts 3; accepted() ran before seen() in this pass
	if st := h.rec(3).State; st != store.StateAccepted || len(h.st.BreakerTripped()) != 0 {
		t.Fatalf("before day 22: purchase 3 %s, tripped %v", st, h.st.BreakerTripped())
	}
	h.purchase(2, 1e8)
	h.chain.now = trip
	h.q.refreshErr = errors.New("node down")
	if err := h.e.Step(); err == nil || IsFatal(err) {
		t.Fatalf("Step with the node down: %v", err)
	}
	if got := h.st.BreakerTripped(); !slices.Equal(got, []uint64{1}) {
		t.Fatalf("tripped %v at day 22 with the node down, want [1]", got)
	}
	h.q.refreshErr = nil
	builds, accepts := h.b.calls, len(h.chain.accepted)
	for i := 0; i < 2; i++ {
		if i == 1 {
			h.reopen() // the trip is kept in the store
		}
		_ = h.e.Step()
	}
	if h.b.calls != builds || len(h.chain.accepted) != accepts || h.rec(3).State != store.StateAccepted || h.rec(2).State != store.StateSeen {
		t.Fatalf("breaker tripped: builds %d (was %d), accepts %d (was %d), purchase 3 %s, purchase 2 %s",
			h.b.calls, builds, len(h.chain.accepted), accepts, h.rec(3).State, h.rec(2).State)
	}
	if n := h.al.count("circuit breaker tripped by purchase(s) [1]"); n != 2 {
		t.Fatalf("want the breaker alert once per run, got %d: %q", n, h.al.msgs)
	}
	// Settling and confirming go on.
	h.q.loc[r4.QwidTxHash] = qwid.LocSettled
	h.q.height = 776 + qwid.EscrowDelayBlocks // purchase 4 was stamped at 776
	_ = h.e.Step()
	h.q.height += 6
	_ = h.e.Step()
	if h.chain.confirmed[4] != r4.QwidTxHash || h.rec(4).State != store.StateConfirmed {
		t.Fatalf("purchase 4 not confirmed while the breaker is tripped: %s", h.rec(4).State)
	}

	if ids, err := h.st.AckBreaker(); err != nil || !slices.Equal(ids, []uint64{1}) {
		t.Fatalf("AckBreaker = %v %v", ids, err)
	}
	_ = h.e.Step()
	if h.b.calls != builds+1 || h.rec(3).State != store.StateSigned || h.rec(2).State != store.StateAccepted || len(h.st.BreakerTripped()) != 0 {
		t.Fatalf("after ack-breaker: builds %d, purchase 3 %s, purchase 2 %s, tripped %v", h.b.calls, h.rec(3).State, h.rec(2).State, h.st.BreakerTripped())
	}
	h.chain.now = h.rec(3).CreatedAt + int64(ConfirmDeadline/time.Second)
	_ = h.e.Step()
	if got := h.st.BreakerTripped(); !slices.Equal(got, []uint64{3}) {
		t.Fatalf("purchase 3 unconfirmed at its day 22: tripped %v, want [3]", got)
	}
}

// A breaker trip that cannot be stored stops the bot (IsFatal).
func TestBreakerWriteFailureIsFatal(t *testing.T) {
	h := newHarness(t)
	r := settleOne(t, h, 1)
	h.chain.now = r.CreatedAt + int64(ConfirmDeadline/time.Second)
	if err := h.st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(h.path+".journal", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := h.e.Step(); !IsFatal(err) {
		t.Fatalf("Step = %v, want a fatal store error", err)
	}
}

// A delivery still pending stamp + InclusionAllowanceBlocks after its stamp
// is alerted once: the delivery budget allowed no more for its inclusion.
func TestUninclusionAlert(t *testing.T) {
	h := newHarness(t)
	r := settleOne(t, h, 1) // stamped at 50
	h.q.loc[r.QwidTxHash] = qwid.LocPending
	h.q.height = 50 + eth.InclusionAllowanceBlocks - 1
	h.step()
	if n := h.al.count("is not included at height"); n != 0 {
		t.Fatalf("alerted early: %q", h.al.msgs)
	}
	h.q.height++
	h.step()
	h.step()
	want := fmt.Sprintf("is not included at height %d, %d blocks after its stamp", 50+eth.InclusionAllowanceBlocks, eth.InclusionAllowanceBlocks)
	if n := h.al.count(want); n != 1 || len(h.al.msgs) != 1 {
		t.Fatalf("want one %q alert, got %q", want, h.al.msgs)
	}
}

// pendFault fails the PEND read.
type pendFault struct{ *fakeQwid }

func (pendFault) PendingFrom(common.Address) ([]qwid.PendingTx, error) {
	return nil, errors.New("PEND: timeout")
}

// A delivery in escrow that may settle after the settlement deadline is
// alerted once, judged on PEND's settle height when the node lists it, else
// on the tip this run first read it in escrow at plus the escrow delay - never
// on the tip of the pass, and read again after any other location.
func TestLateSettleAlert(t *testing.T) {
	const late = "which may be after the settlement deadline"
	t.Run("PEND", func(t *testing.T) {
		h := newHarness(t)
		r := settleOne(t, h, 1)
		h.q.loc[r.QwidTxHash] = qwid.LocInEscrow
		h.q.height = 100
		h.q.pending = []qwid.PendingTx{{Hash: [32]byte{7}, Pool: "main"}, {Hash: r.QwidTxHash, Pool: "escrow", MaturesAt: 700}}
		deadline := r.CreatedAt + int64(RefundTimeout/time.Second)
		// The fallback (100 + 720) would alert here already.
		h.chain.now = deadline - int64(eth.BlocksSecondsBound(600)) - 1
		h.step()
		if n := h.al.count(late); n != 0 {
			t.Fatalf("alerted early: %q", h.al.msgs)
		}
		h.chain.now++
		h.step()
		h.step()
		if n := h.al.count("settles at QWID height 700 (the node's escrow list; tip 100), " + late); n != 1 {
			t.Fatalf("want one late-settle alert on PEND's height, got %q", h.al.msgs)
		}
	})
	t.Run("first sighting", func(t *testing.T) {
		h := newHarness(t)
		r := settleOne(t, h, 1)
		h.q.loc[r.QwidTxHash] = qwid.LocInEscrow
		h.q.height = 100
		deadline := r.CreatedAt + int64(RefundTimeout/time.Second)
		h.chain.now = deadline - int64(eth.BlocksSecondsBound(qwid.EscrowDelayBlocks)) - 600
		h.step()
		if h.e.escrowSeen[r.QwidTxHash] != 100 || h.al.count(late) != 0 {
			t.Fatalf("first sighting %d, alerts %q", h.e.escrowSeen[r.QwidTxHash], h.al.msgs)
		}
		// 100 blocks on, it still settles at 820: judged on the tip of the
		// pass (200 + 720) it would alert here.
		h.q.height = 200
		h.chain.now = deadline - int64(eth.BlocksSecondsBound(620)) - 1
		h.step()
		if n := h.al.count(late); n != 0 {
			t.Fatalf("judged on the tip, not on the first sighting: %q", h.al.msgs)
		}
		h.chain.now++
		h.step()
		if n := h.al.count("settles at QWID height 820 (at the latest: first read in escrow at height 100; tip 200), " + late); n != 1 {
			t.Fatalf("want one late-settle alert on the first sighting, got %q", h.al.msgs)
		}
		// Read pending again (a rewind): the sighting is forgotten, and the
		// next one counts from its own tip.
		h.q.loc[r.QwidTxHash] = qwid.LocPending
		_ = h.e.Step()
		if _, ok := h.e.escrowSeen[r.QwidTxHash]; ok {
			t.Fatal("first sighting kept after a pending read")
		}
		h.q.loc[r.QwidTxHash], h.q.height = qwid.LocInEscrow, 300
		_ = h.e.Step()
		if got := h.e.escrowSeen[r.QwidTxHash]; got != 300 {
			t.Fatalf("new sighting %d, want 300", got)
		}
	})
	t.Run("PEND fault", func(t *testing.T) {
		h := newHarness(t)
		r := settleOne(t, h, 1)
		h.e = New(h.cfg, h.st, h.chain, pendFault{h.q}, h.b.build, h.al)
		h.e.stamp = fakeStamp
		h.q.loc[r.QwidTxHash] = qwid.LocInEscrow
		h.q.height = 100
		h.chain.now = r.CreatedAt + int64(RefundTimeout/time.Second) - int64(eth.BlocksSecondsBound(qwid.EscrowDelayBlocks))
		err := h.e.Step()
		if err == nil || IsFatal(err) || !strings.Contains(err.Error(), "escrow settle height") {
			t.Fatalf("Step = %v, want the PEND error", err)
		}
		if n := h.al.count("settles at QWID height 820 (at the latest"); n != 1 {
			t.Fatalf("want the alert on the first sighting, got %q", h.al.msgs)
		}
	})
}

// confirm() is sent through the proof grace: until creation + 22 days, not at it.
func TestConfirmInProofGrace(t *testing.T) {
	for _, at := range []int64{-1, 0} {
		h := newHarness(t)
		r := settleOne(t, h, 1)
		h.q.loc[r.QwidTxHash] = qwid.LocSettled
		h.q.height = 50 + qwid.EscrowDelayBlocks
		h.step()
		h.q.height += 6
		h.chain.now = r.CreatedAt + int64(ConfirmDeadline/time.Second) + at
		_ = h.e.Step()
		confirmed := h.chain.confirmed[1] == r.QwidTxHash
		if confirmed != (at < 0) || (h.al.count("delivery proof deadline") == 1) != (at == 0) {
			t.Fatalf("day 22%+d s: confirmed %v, alerts %q", at, confirmed, h.al.msgs)
		}
	}
}

// In attested mode the simulation alert waits for the attesters: the blocks
// from the bot's first check (6 after the credit) to the earliest approval
// (129 after it), 123 blocks with margin - 10 x 123 + 3 x 10 x ceil(sqrt 123)
// + 15 = 1,605 s - plus AttesterAllowance. A primary failure still alerts
// after witnessFinalityAlert.
func TestAttestedSimulationAlert(t *testing.T) {
	for _, mode := range []string{"simulation", "primary"} {
		h := newHarness(t)
		h.cfg.CheckConfirmation = func(store.Record) error {
			if mode == "primary" {
				return fmt.Errorf("%w: finalized delivery intent: timeout", ErrPrimaryCheck)
			}
			return errors.New("execution reverted: DeliveryUnproven")
		}
		h.cfg.WitnessFinalizedStatus = func(id uint64) (uint8, error) { return h.chain.status[id], nil }
		h.cfg.Attested = true
		h.reopen()
		r := settleOne(t, h, 1)
		h.q.loc[r.QwidTxHash] = qwid.LocSettled
		h.q.height = 50 + qwid.EscrowDelayBlocks
		_ = h.e.Step()
		h.q.height += 6
		start := h.chain.now
		_ = h.e.Step() // the first failed check starts the clock
		bound := int64((AttesterAllowance + 1605*time.Second) / time.Second)
		if mode == "primary" {
			bound = int64(witnessFinalityAlert / time.Second)
		}
		h.chain.now = start + bound - 1
		_ = h.e.Step()
		if len(h.al.msgs) != 0 {
			t.Fatalf("%s: alerted early: %q", mode, h.al.msgs)
		}
		h.chain.now++
		_ = h.e.Step()
		_ = h.e.Step()
		want := "2 of the 3 attesters have not approved the delivery"
		if mode == "primary" {
			want = "last at the primary Ethereum RPC"
		}
		if n := h.al.count(want); n != 1 || len(h.al.msgs) != 1 {
			t.Fatalf("%s: want one alert %q, got %q", mode, want, h.al.msgs)
		}
	}
}

// Bot review finding 4: a resent accept() stops at the same cutoff as the
// first one, acceptFinality before the delivery deadline.
func TestAcceptNotResentInFinalityMargin(t *testing.T) {
	for _, late := range []bool{false, true} {
		h := newHarness(t)
		h.purchase(1, 1e8)
		created := h.chain.purchases[0].CreatedAt
		h.chain.acceptErr = errors.New("rpc down")
		_ = h.e.Step()
		h.chain.acceptErr = nil
		h.chain.now = created + int64((RefundTimeout-4*time.Hour-acceptFinality)/time.Second) - 1
		if late {
			h.chain.now++
		}
		h.step()
		resent := len(h.chain.accepted) == 1 && h.rec(1).State == store.StateAccepted
		if resent == late || late != (h.al.count("not resending") == 1) {
			t.Errorf("at the cutoff%+d s: resent %v, alerts %q", map[bool]int{false: -1, true: 0}[late], resent, h.al.msgs)
		}
	}
}

// A delivery alerted as unsettled that then settles gets the correction at
// once, and still its own deadline alert 24 h before day 22.
func TestSettledAfterUnsettledAlertKeepsDay22Alert(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 500*1e8)
	h.step()
	h.step()
	h.e.cfg.CheckConfirmation = func(store.Record) error { return errors.New("DeliveryUnproven") }
	created := h.rec(1).CreatedAt
	h.q.loc[h.rec(1).QwidTxHash] = qwid.LocInEscrow
	h.chain.now = created + int64(RefundTimeout/time.Second) - 1800
	_ = h.e.Step()
	if h.al.count("signed but not settled on QWID") != 1 {
		t.Fatalf("want the unsettled alert: %q", h.al.msgs)
	}
	h.q.loc[h.rec(1).QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	for i := 0; i < 2; i++ {
		h.chain.now += 60
		_ = h.e.Step()
	}
	if h.rec(1).State != store.StateSettled || h.al.count("disregard the earlier") != 1 || h.al.count("the buyer can refund in") != 0 {
		t.Fatalf("state %s, alerts %q", h.rec(1).State, h.al.msgs)
	}
	h.chain.now = created + int64(ConfirmDeadline/time.Second) - int64(graceAlertMargin/time.Second)
	_ = h.e.Step()
	if h.al.count("the buyer can refund in 1440 minutes") != 1 {
		t.Errorf("the day-22 alert was swallowed: %q", h.al.msgs)
	}
}

// Bot review finding 4 with the delivery gate closed (breaker tripped): an
// Accepted purchase past its delivery deadline still gets the ownerRefund
// alert; one before it waits silently.
func TestUndeliveredAlertWithGateClosed(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 500*1e8)
	h.chain.finStatus = map[uint64]uint8{1: eth.StatusPending}
	h.step()
	if h.rec(1).State != store.StateAccepted {
		t.Fatalf("%+v", h.rec(1))
	}
	delete(h.chain.finStatus, 1)
	if _, err := h.st.TripBreaker(99, store.CauseUnconfirmed); err != nil {
		t.Fatal(err)
	}
	created := h.rec(1).CreatedAt
	h.chain.now = created + int64((RefundTimeout-4*time.Hour)/time.Second) - 1
	_ = h.e.Step()
	if h.al.count("past its delivery deadline") != 0 || h.b.calls != 0 {
		t.Fatalf("builds %d, alerts %q", h.b.calls, h.al.msgs)
	}
	h.chain.now++
	_ = h.e.Step()
	if h.al.count("purchase 1: accepted on Ethereum but past its delivery deadline") != 1 || h.b.calls != 0 {
		t.Errorf("gate closed: builds %d, alerts %q", h.b.calls, h.al.msgs)
	}
}

// Bot review R3-A: a delivery read settled for the first time is judged by
// the node's credit record (CRED), as the attesters judge it: credited before
// the settlement deadline is in time whatever the bot's clock, at or after it
// is late whatever the clock; only without a credit (none, or no answer) does
// the clock decide.
func TestLateSettleCreditDecides(t *testing.T) {
	for _, c := range []struct {
		name    string
		credit  *int64 // SettledTime relative to the deadline; nil: no credit
		credErr bool
		clock   int64  // relative to the deadline
		want    string // "" no trip
	}{
		{"credited a second before, read late", ptr(-1), false, 600, ""},
		{"credited at the deadline", ptr(0), false, 600, "credited on QWID at"},
		{"credited after, read by a slow clock before", ptr(60), false, -600, "credited on QWID at"},
		{"no credit, read late", nil, false, 600, "the node holds no credit for it (CRED): unless its credit is earlier"},
		{"no credit, read at the deadline second", nil, false, 0, "the node holds no credit for it (CRED): unless"},
		{"CRED fails, read late", nil, true, 600, "the node did not answer for its credit (CRED: timeout): unless its credit is earlier"},
		{"no credit, read before", nil, false, -600, ""},
		{"CRED fails, read before", nil, true, -1, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			r := settleOne(t, h, 1)
			deadline := r.CreatedAt + int64(RefundTimeout/time.Second)
			if c.credit != nil {
				h.q.credit = map[[32]byte]qwid.Credit{r.QwidTxHash: {Settled: 777, SettledTime: deadline + *c.credit}}
			}
			if c.credErr {
				h.q.creditErr = errors.New("CRED: timeout")
			}
			h.q.loc[r.QwidTxHash] = qwid.LocSettled
			h.q.height = 50 + qwid.EscrowDelayBlocks
			h.chain.now = deadline + c.clock
			_ = h.e.Step()
			if c.credit == nil && c.clock >= 0 {
				// No credit time: waits credWait before the clock decides.
				if h.rec(1).State != store.StateSigned || len(h.st.BreakerTripped()) != 0 {
					t.Fatalf("no credit time: state %s, tripped %v, want signed and waiting", h.rec(1).State, h.st.BreakerTripped())
				}
				h.chain.now += int64(credWait / time.Second)
				_ = h.e.Step()
			}
			if h.rec(1).State != store.StateSettled {
				t.Fatalf("state %s", h.rec(1).State)
			}
			tripped := h.st.BreakerTrips()
			if c.want == "" {
				if len(tripped) != 0 || h.al.count("a loss") != 0 {
					t.Fatalf("tripped %v, alerts %q", tripped, h.al.msgs)
				}
				return
			}
			want := []store.Trip{{ID: 1, Causes: []string{store.CauseLateSettle}}}
			if !slices.Equal(h.st.BreakerTripped(), []uint64{1}) || tripped[0].Causes[0] != store.CauseLateSettle || len(tripped[0].Causes) != 1 {
				t.Fatalf("tripped %v, want %v", tripped, want)
			}
			if h.al.count(c.want) != 1 || h.al.count("the bridge will not recognize it and the buyer can refund on day 22 and keep the QWD - a loss; circuit breaker tripped") != 1 {
				t.Fatalf("want %q: %q", c.want, h.al.msgs)
			}
			if c.credit != nil && h.al.count(fmt.Sprintf("at %s (block 777), after the settlement deadline", time.Unix(deadline+*c.credit, 0).UTC().Format(time.RFC3339))) != 1 {
				t.Fatalf("credit time not named: %q", h.al.msgs)
			}
			_ = h.e.Step() // the breaker alert comes at the start of a pass
			if h.al.count("circuit breaker tripped by purchase(s) [1] (1: settled late)") != 1 {
				t.Fatalf("breaker alert does not name the cause: %q", h.al.msgs)
			}
		})
	}
}

func ptr(v int64) *int64 { return &v }

// Bot review R3-A: acknowledging a late-settle trip early (to resume sales)
// does not disarm the purchase's day 22: still unconfirmed then, it trips
// again for that cause, and once that is acknowledged it stays acknowledged.
func TestLateSettleAckKeepsDay22(t *testing.T) {
	h := newHarness(t)
	h.cfg.CheckConfirmation = func(store.Record) error { return errStatic("execution reverted: DeliveryUnproven") }
	h.reopen()
	r := settleOne(t, h, 1)
	h.q.loc[r.QwidTxHash] = qwid.LocSettled
	h.q.height = 50 + qwid.EscrowDelayBlocks
	h.chain.now = r.CreatedAt + int64(RefundTimeout/time.Second) + 600 // no credit: the clock decides
	_ = h.e.Step()
	h.chain.now += int64(credWait / time.Second)
	_ = h.e.Step()
	if trips := h.st.BreakerTrips(); len(trips) != 1 || !slices.Equal(trips[0].Causes, []string{store.CauseLateSettle}) {
		t.Fatalf("late settlement: trips %v", trips)
	}
	if ids, err := h.st.AckBreaker(); err != nil || !slices.Equal(ids, []uint64{1}) {
		t.Fatalf("AckBreaker = %v %v", ids, err)
	}
	h.reopen()
	_ = h.e.Step()
	if ids := h.st.BreakerTripped(); len(ids) != 0 {
		t.Fatalf("acknowledged late settlement tripped again before day 22: %v", ids)
	}
	h.chain.now = r.CreatedAt + int64(ConfirmDeadline/time.Second) + 60
	_ = h.e.Step()
	if trips := h.st.BreakerTrips(); len(trips) != 1 || !slices.Equal(trips[0].Causes, []string{store.CauseUnconfirmed}) {
		t.Fatalf("unconfirmed at day 22 after the early ack: trips %v, want 1 (unconfirmed at day 22)", trips)
	}
	if h.al.count("circuit breaker tripped by purchase(s) [1] (1: unconfirmed at day 22)") != 1 {
		t.Fatalf("day-22 breaker alert: %q", h.al.msgs)
	}
	if _, err := h.st.AckBreaker(); err != nil {
		t.Fatal(err)
	}
	h.reopen()
	_ = h.e.Step()
	h.chain.now += 3600
	_ = h.e.Step()
	if ids := h.st.BreakerTripped(); len(ids) != 0 {
		t.Fatalf("acknowledged day-22 trip came back: %v", ids)
	}
}

// While CRED gives no credit time for a delivery read settled after the
// settlement deadline, the bot neither trips nor moves the record: it stays
// signed (not held), nothing is confirmed, one alert says it is waiting. A
// credit time then decides at once; after credWait without one the bot's
// clock does.
func TestLateSettleWaitsForCred(t *testing.T) {
	waiting := func(t *testing.T) (*harness, int64) {
		t.Helper()
		h := newHarness(t)
		r := settleOne(t, h, 1)
		deadline := r.CreatedAt + int64(RefundTimeout/time.Second)
		h.q.loc[r.QwidTxHash] = qwid.LocSettled
		h.q.height = 50 + qwid.EscrowDelayBlocks
		h.q.creditErr = errors.New("CRED: timeout")
		h.chain.now = deadline + 600
		for i := 0; i < 2; i++ {
			_ = h.e.Step()
			if got := h.rec(1); got.State != store.StateSigned || got.HeldSettled != "" || len(h.chain.confirmed) != 0 || len(h.st.BreakerTripped()) != 0 {
				t.Fatalf("pass %d while CRED fails: state %s held %q confirmed %v tripped %v", i, got.State, got.HeldSettled, h.chain.confirmed, h.st.BreakerTripped())
			}
			h.q.height += 10 // a settled record would be confirmed by now
			h.chain.now += 60
		}
		if h.al.count("did not answer for its credit (CRED: timeout): the bot cannot tell whether it settled before the deadline (it is settled: do not cancel or refund on it). Retrying each poll; the circuit breaker trips on the bot's clock after 1 h without a credit time, and in any case at day 22 if the purchase is unconfirmed") != 1 || h.al.count("a loss") != 0 {
			t.Fatalf("waiting alert: %q", h.al.msgs)
		}
		return h, deadline
	}
	t.Run("transient fault, early credit", func(t *testing.T) {
		h, deadline := waiting(t)
		h.q.creditErr = nil
		h.q.credit = map[[32]byte]qwid.Credit{h.rec(1).QwidTxHash: {Settled: 770, SettledTime: deadline - 60}}
		_ = h.e.Step()
		h.chain.now += 60
		_ = h.e.Step()
		if h.rec(1).State != store.StateSettled || len(h.st.BreakerTripped()) != 0 || h.al.count("a loss") != 0 {
			t.Fatalf("early credit after a fault: state %s tripped %v alerts %q", h.rec(1).State, h.st.BreakerTripped(), h.al.msgs)
		}
		if h.al.count(`no longer at risk of the settlement deadline; disregard the earlier "signed but not settled" alert`) != 1 {
			t.Fatalf("no correction: %q", h.al.msgs)
		}
	})
	t.Run("an hour of faults", func(t *testing.T) {
		h, deadline := waiting(t)
		h.chain.now = deadline + 600 + 3600 - 1 // credWait is one hour
		_ = h.e.Step()
		if h.rec(1).State != store.StateSigned || len(h.st.BreakerTripped()) != 0 {
			t.Fatalf("a second before the hour: state %s tripped %v", h.rec(1).State, h.st.BreakerTripped())
		}
		h.chain.now++
		_ = h.e.Step()
		if h.rec(1).State != store.StateSettled || !slices.Equal(h.st.BreakerTripped(), []uint64{1}) || h.al.count("first read settled on QWID after the settlement deadline (creation + 15 days) and the node did not answer for its credit (CRED: timeout): unless its credit is earlier") != 1 {
			t.Fatalf("after the hour: state %s tripped %v alerts %q", h.rec(1).State, h.st.BreakerTripped(), h.al.msgs)
		}
	})
	t.Run("late credit", func(t *testing.T) {
		h, deadline := waiting(t)
		h.q.creditErr = nil
		h.q.credit = map[[32]byte]qwid.Credit{h.rec(1).QwidTxHash: {Settled: 790, SettledTime: deadline + 30}}
		_ = h.e.Step()
		if h.rec(1).State != store.StateSettled || !slices.Equal(h.st.BreakerTripped(), []uint64{1}) || h.al.count("credited on QWID at") != 1 {
			t.Fatalf("late credit: state %s tripped %v alerts %q", h.rec(1).State, h.st.BreakerTripped(), h.al.msgs)
		}
	})
}

// A refunded purchase does not wait for CRED: read settled late with no
// credit time, a final refund halts it and trips the breaker (refunded after
// settlement) on the first pass; the waiting alert is raised before it. A
// refund not final yet keeps the wait: signed, not held, then the clock trip.
func TestLateSettleWaitRefunded(t *testing.T) {
	for _, final := range []bool{true, false} {
		h := newHarness(t)
		h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) {
			if final {
				return eth.StatusRefunded, nil
			}
			return eth.StatusAccepted, nil
		}
		h.reopen()
		r := settleOne(t, h, 1)
		h.q.loc[r.QwidTxHash] = qwid.LocSettled
		h.q.height = 50 + qwid.EscrowDelayBlocks
		h.q.creditErr = errors.New("CRED: timeout")
		h.chain.status[1] = eth.StatusRefunded
		h.chain.now = r.CreatedAt + int64(RefundTimeout/time.Second) + 600
		_ = h.e.Step()
		got, trips := h.rec(1), h.st.BreakerTrips()
		if final {
			if got.State != store.StateHalted || len(trips) != 1 || !slices.Equal(trips[0].Causes, []string{store.CauseRefunded}) || h.al.count("the bot cannot tell whether it settled before the deadline") != 1 {
				t.Fatalf("final refund: state %s trips %v alerts %q", got.State, trips, h.al.msgs)
			}
			continue
		}
		if got.State != store.StateSigned || got.HeldSettled != "" || len(trips) != 0 {
			t.Fatalf("refund not final: state %s held %q trips %v", got.State, got.HeldSettled, trips)
		}
		h.chain.now += 3600
		_ = h.e.Step()
		if trips := h.st.BreakerTrips(); len(trips) != 1 || !slices.Equal(trips[0].Causes, []string{store.CauseLateSettle}) {
			t.Fatalf("refund not final, after the hour: state %s trips %v", h.rec(1).State, trips)
		}
	}
}
