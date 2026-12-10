package nonceServices

// Run 4's TestResearchR4LiveRefusalWritesNoDump (lane r4-consensus,
// research_r4_consensus_forgery_cost_test.go), kept passing under fix plan 03
// (R2-NETWORK-02): the live refusal writes no state dump. Since that fix it
// cannot fail: the fixture's VerifyStateRoot at h+1 and the call at h+7 raise
// the process's highest dumped height, so nothing at h+1 is dumped again (its
// "guard removed" line, logged only, shows no file either). The live path
// writes none by construction (CheckParentStateRoot, no diagnostics); the
// dump rule itself is tested in blocks/fixplan03_mismatch_dump_test.go.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/services"
)

func r4StateDumps(t *testing.T, home string) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(home, ".qwid", "logs", "state-*-mismatch.txt"))
	return m
}

func TestResearchR4LiveRefusalWritesNoDump(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("QWID_STATE_DUMP_DIR", "")
	c, charges := wiredNode(t)
	h := c.Tip.GetHeader().Height
	bl := forgedLiveBlock(t, c, otherKeyAsOperator, true) // the fixture's own VerifyStateRoot dumps h+1
	// Move the once-per-height memory off h+1, then start from no dump file.
	other := bl
	other.BaseBlock.BaseHeader.Height = h + 7
	_ = blocks.VerifyStateRoot(other)
	for _, f := range r4StateDumps(t, home) {
		_ = os.Remove(f)
	}
	send := func() []string {
		for i := 0; i < 5; i++ {
			clear(refusalCooldown)
			OnMessage(faultPeer, services.GenerateBlockMessage(bl).GetBytes())
		}
		return r4StateDumps(t, home)
	}
	got := send()
	t.Logf("RESULT dump: 5 forged blocks at height %d (registered key, no stake, other root): charges %d, dump files %v", h+1, *charges, got)
	if len(got) != 0 {
		t.Errorf("the live refusal wrote %v", got)
	}

	// Guard removed in the test: the live root step as it was (with
	// diagnostics).
	saved := verifyLiveStateRoot
	verifyLiveStateRoot = blocks.VerifyStateRoot
	t.Cleanup(func() { verifyLiveStateRoot = saved })
	t.Logf("RESULT dump with verifyLiveStateRoot = blocks.VerifyStateRoot (guard removed): dump files %v", send())
}
