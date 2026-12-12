package engine

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/cmd/saleBot/eth"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
)

// Every accept() is judged on Ethereum time read right before it (RF-7): an
// earlier accept() of the same pass that waits 15 minutes for its receipt
// must not let a later purchase be accepted past its last accept moment,
// neither the first time nor on a re-send.
func TestAcceptJudgedOnFreshTime(t *testing.T) {
	for _, resend := range []bool{false, true} {
		h := newHarness(t)
		h.purchase(1, 1e8)
		// Purchase 2's last accept moment is 60 s ahead of the batch's start.
		late := eth.Purchase{ID: 2, Qwid: buyerQwid, QwdAmount: 1e8}
		late.CreatedAt = h.chain.now + 60 - int64((RefundTimeout-h.e.cfg.AcceptMargin-acceptFinality)/time.Second)
		h.chain.add(late)
		if resend {
			h.chain.acceptErr = errors.New("receipt timeout") // both stay AcceptSent, Pending on chain
			_ = h.e.Step()
			if h.rec(1).State != store.StateAcceptSent || h.rec(2).State != store.StateAcceptSent {
				t.Fatalf("setup: states %s %s", h.rec(1).State, h.rec(2).State)
			}
			h.chain.acceptErr = nil
		}
		h.chain.acceptDelay = 15 * 60
		_ = h.e.Step()
		if !slices.Equal(h.chain.accepted, []uint64{1}) {
			t.Fatalf("resend %v: accepted %v, want only 1 - purchase 2 accepted after its last accept moment", resend, h.chain.accepted)
		}
		if h.al.count("purchase 2") == 0 {
			t.Fatalf("resend %v: no alert for purchase 2: %q", resend, h.al.msgs)
		}
	}
}
