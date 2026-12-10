package syncServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// KEYS-12 (review F7 b): the recovery bind window W rests on this reading of
// MaxForkRewindDepth - a fork is adopted only while its common ancestor lies
// at most MaxForkRewindDepth below our tip - so a branch a node at the tip
// where S became public adopts keeps its blocks up to that tip less
// MaxForkRewindDepth, and a copier who learns S from the owner's reveal binds
// past the window of the epoch the owner's bind is in
// (blocks.TestCopierBindOnForkOutsideWindow). The bound is per rewind, judged
// against the height at that rewind: a node that rewinds again from a lowered
// height, lags, or rewinds at start-up can adopt a deeper branch - a limit
// the docs list.
func TestForkDepthBoundaryKeepsCopierOutsideRecoveryWindow(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	const tip = 10_000
	r := common.MaxForkRewindDepth
	if forkTooDeep(tip-r+1, tip) {
		t.Fatalf("a fork on our block %d (tip-%d) is refused", tip-r, r)
	}
	if !forkTooDeep(tip-r, tip) {
		t.Fatalf("a fork on our block %d (tip-%d) is adopted", tip-r-1, r+1)
	}
	// The owner bound at o (the epoch started at o or earlier); its reveal is
	// public from tip o+D-1. The deepest adopted branch's first block:
	const o = 1_000
	public := o + common.RecoveryBindDelayBlocks - 1
	if first := public - r + 1; first < o+common.RecoveryBindWindowBlocks {
		t.Fatalf("a copier's bind at %d (o+%d) lies in the window [o, o+%d)", first, first-o, common.RecoveryBindWindowBlocks)
	}
}
