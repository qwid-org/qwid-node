package transactionServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// LEDGER-08 / NP-H9: the verification budget is per source IP, so sources
// that each stay within their own budget add up. The node as a whole
// verifies at most three source budgets of gossiped transactions per window,
// however many sources send them.
func TestGossipVerifyCeilingAcrossSources(t *testing.T) {
	f := withBudgetFixture(t)
	const sources = 4
	for s := 0; s < sources; s++ {
		src := [4]byte{203, 0, 113, byte(10 + s)}
		base := 100_000 + s*common.GossipVerifyBudget
		OnMessage(src, txFrame(budgetTxs(t, base, 5000)...))
		OnMessage(src, txFrame(budgetTxs(t, base+5000, 5000)...))
	}
	if ceiling := 3 * common.GossipVerifyBudget; *f.verified > ceiling {
		t.Fatalf("%d sources within their own budgets had %d gossiped transactions verified in one window, want at most %d",
			sources, *f.verified, ceiling)
	}
	if *f.charges != 0 {
		t.Fatalf("charged %d time(s)", *f.charges)
	}
}
