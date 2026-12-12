package engine

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/qwid-org/qwid-node/cmd/saleBot/eth"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
)

// A delivery that settled while its purchase was refunded is halted and trips
// the circuit breaker in one store write (RF-3): a stop after any number of
// writes of that pass leaves either the record unhalted or the breaker
// tripped, so after the restart no new purchase is accepted until an
// operator acknowledges it. Both halt sites: a delivery first read settled
// (signed) and one stored settled.
func TestRefundHaltTripsInTheSameWrite(t *testing.T) {
	for _, settled := range []bool{false, true} {
		halted := false
		for n := 0; n <= 4; n++ {
			h := newHarness(t)
			h.cfg.CheckConfirmation = func(store.Record) error { return errStatic("execution reverted: DeliveryUnproven") }
			h.reopen()
			r := settleOne(t, h, 1)
			h.q.loc[r.QwidTxHash] = qwid.LocSettled
			h.q.height = 50 + qwid.EscrowDelayBlocks
			if settled {
				_ = h.e.Step()
				if h.rec(1).State != store.StateSettled {
					t.Fatalf("setup: state %s", h.rec(1).State)
				}
			}
			h.chain.status[1] = eth.StatusRefunded
			h.st.LimitWrites(n)
			_ = h.e.Step() // stopped after n writes
			h.reopen()
			if r := h.rec(1); r.State == store.StateHalted && !slices.Contains(h.st.BreakerTripped(), 1) {
				t.Fatalf("settled %v, stop after %d writes: purchase 1 halted (%s) in the file without its circuit breaker trip", settled, n, r.Note)
			}
			h.purchase(2, 1e8)
			_ = h.e.Step()
			_ = h.e.Step()
			if h.rec(1).State != store.StateHalted {
				continue
			}
			halted = true
			if !slices.Contains(h.st.BreakerTripped(), 1) || slices.Contains(h.chain.accepted, 2) {
				t.Fatalf("settled %v, stop after %d writes: purchase 1 halted (%s), breaker %v, accepted %v - sales resumed without an acknowledgement", settled, n, h.rec(1).Note, h.st.BreakerTripped(), h.chain.accepted)
			}
		}
		if !halted {
			t.Fatalf("settled %v: purchase 1 never halted", settled)
		}
	}
}

// A store an earlier version left with a refund halt and no trip trips the
// breaker at the next pass, alerting once;
// an acknowledged trip does not come back, and a first-format breaker flag
// gets the refund cause once (RF-3).
func TestHaltedRefundWithoutTripReTrips(t *testing.T) {
	h := newHarness(t)
	h.cfg.CheckConfirmation = func(store.Record) error { return errStatic("execution reverted: DeliveryUnproven") }
	h.reopen()
	for id := uint64(1); id <= 3; id++ {
		settleOne(t, h, id)
	}
	for id, note := range map[uint64]string{1: noteRefundedSigned, 2: noteRefundedSettled, 3: "delivery voided (cancelled or expired)"} {
		r := h.rec(id)
		r.State, r.Note = store.StateHalted, note
		if err := h.st.Put(r); err != nil {
			t.Fatal(err)
		}
	}
	h.reopen()
	h.purchase(4, 1e8)
	_ = h.e.Step()
	_ = h.e.Step()
	trips := h.st.BreakerTrips()
	if len(trips) != 2 || trips[0].ID != 1 || trips[1].ID != 2 || !slices.Equal(trips[0].Causes, []string{store.CauseRefunded}) || !slices.Equal(trips[1].Causes, []string{store.CauseRefunded}) {
		t.Fatalf("trips %v, want purchases 1 and 2 for %q", trips, store.CauseRefunded)
	}
	if slices.Contains(h.chain.accepted, 4) || h.al.count("with no circuit breaker trip in the store") != 2 {
		t.Fatalf("accepted %v, alerts %q", h.chain.accepted, h.al.msgs)
	}
	if _, err := h.st.AckBreaker(); err != nil {
		t.Fatal(err)
	}
	h.reopen()
	_ = h.e.Step()
	if len(h.st.BreakerTripped()) != 0 || !slices.Contains(h.chain.accepted, 4) {
		t.Fatalf("after the acknowledgement: breaker %v, accepted %v", h.st.BreakerTripped(), h.chain.accepted)
	}

	// The breaker's first format: one flag per purchase, cause unknown.
	if err := h.st.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(h.path)
	if err != nil {
		t.Fatal(err)
	}
	var f map[string]json.RawMessage
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	delete(f, "Trips")
	f["Breaker"] = json.RawMessage(`{"1":true}`)
	if b, err = json.Marshal(f); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	h.reopen()
	_ = h.e.Step()
	if trips := h.st.BreakerTrips(); len(trips) != 2 || trips[0].ID != 1 || trips[1].ID != 2 || !slices.Equal(trips[0].Causes, []string{store.CauseRefunded}) {
		t.Fatalf("first format: trips %v, want 1 and 2 for %q once more", trips, store.CauseRefunded)
	}
}
