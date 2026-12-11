package engine

// Adopted from lane r4-web (audit run 4, 731543a): saleBot engine after 7099ae3.
//
// TestResearchR4WebDeliveryHookBeforeBuild: R2-SALE-06's delivery side. The
// engine asks Config.CheckDelivery (main.go wires it to the independent
// -eth-witness-rpc, eth.Deployment.CheckDelivery) before it builds a delivery.
// Guard: the CheckDelivery call in accepted() (engine.go:542-547).
//
// TestResearchR4WebConfirmTrustsPrimary: R2-SALE-06's confirm side. settled()
// took the purchase status and the confirm receipt from the primary RPC only
// and stored Confirmed (terminal). Now it waits until the witness
// (Config.WitnessFinalizedStatus) reads Confirmed at its finalized block.
// Guard: the witness read in storeConfirmed.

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
		// The witness never reads it Confirmed: one alert long before day 15.
		h.q.height += witnessFinalityAlertBlocks - 1
		h.step()
		if n := h.al.count("witness reads status"); n != 0 {
			t.Errorf("%s: alerted within Ethereum finality: %q", mode, h.al.msgs)
		}
		h.q.height++
		h.step()
		h.step()
		if n := h.al.count("witness reads status"); n != 1 {
			t.Errorf("%s: %d witness alerts after an hour of disagreement, want 1: %q", mode, n, h.al.msgs)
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

// The honest path: confirm() is mined, the witness reads it final only later.
// The record stays settled, no second confirm() is sent, and it is stored
// Confirmed once the witness's finalized block shows it.
func TestConfirmedStoredOnlyOnceWitnessFinal(t *testing.T) {
	h := newHarness(t)
	witness := eth.StatusAccepted
	h.cfg.WitnessFinalizedStatus = func(uint64) (uint8, error) { return witness, nil }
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
