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

// The ceiling's floor: attackers spend everything unconfigured sources may
// use in a window; a configured source (a CLI peer) still has its
// transactions verified, up to its own budget, while another unconfigured
// source gets none until the window ends. Nobody is charged.
func TestConfiguredSourceKeepsReserveUnderFlood(t *testing.T) {
	f := withBudgetFixture(t)
	cli, honest := [4]byte{198, 51, 100, 60}, [4]byte{198, 51, 100, 61}
	configuredSource = func(ip [4]byte) bool { return ip == cli }
	for s := 0; s < 3; s++ {
		src := [4]byte{203, 0, 113, byte(50 + s)}
		base := 300_000 + s*common.GossipVerifyBudget
		OnMessage(src, txFrame(budgetTxs(t, base, 5000)...))
		OnMessage(src, txFrame(budgetTxs(t, base+5000, 5000)...))
	}
	shared := gossipVerifyCeiling - configuredVerifyReserve
	if *f.verified != shared {
		t.Fatalf("three attackers had %d verifications, want the unconfigured sources' part %d", *f.verified, shared)
	}
	OnMessage(honest, txFrame(budgetTxs(t, 400_000, 10)...))
	if *f.verified != shared {
		t.Fatalf("an unconfigured source past the shared part had %d verification(s)", *f.verified-shared)
	}
	OnMessage(cli, txFrame(budgetTxs(t, 410_000, 5000)...))
	OnMessage(cli, txFrame(budgetTxs(t, 415_000, 5000)...))
	if got := *f.verified - shared; got != configuredVerifyReserve {
		t.Fatalf("a configured source had %d verifications under the flood, want the reserve %d", got, configuredVerifyReserve)
	}
	if *f.charges != 0 {
		t.Fatalf("charged %d time(s)", *f.charges)
	}
	// The next window serves the unconfigured source again.
	*f.now = f.now.Add(common.GossipVerifyWindow)
	OnMessage(honest, txFrame(budgetTxs(t, 420_000, 3)...))
	if got := *f.verified - gossipVerifyCeiling; got != 3 {
		t.Fatalf("in the next window the unconfigured source had %d verification(s), want 3", got)
	}
}
