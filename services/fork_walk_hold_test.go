package services

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/stretchr/testify/require"
)

// The fork-walk hold (forkWalkHold.go): while the node walks down a branch
// that was longer than ours to its fork point, it does not grow its own.

func withForkWalkHold(t *testing.T, h int64) {
	t.Helper()
	saved := common.GetHeight()
	resetForkWalkHold := func() {
		forkWalkHold.Lock()
		forkWalkHold.active = false
		forkWalkHold.cooldownEnd = time.Time{}
		forkWalkHold.Unlock()
	}
	resetForkWalkHold()
	t.Cleanup(func() {
		common.SetHeight(saved)
		resetForkWalkHold()
		clearProductionHold()
	})
	common.SetHeight(h)
}

func TestForkWalkHoldOnlyForALongerBranch(t *testing.T) {
	withForkWalkHold(t, 100)
	now := time.Now()
	require.False(t, HoldProductionForForkWalk(100, now), "a branch as long as ours held production")
	require.False(t, ProductionHeld(now))
	require.True(t, HoldProductionForForkWalk(108, now))
	require.True(t, ProductionHeld(now.Add(time.Minute)))
}

func TestForkWalkHoldEndsAtTheBranchTip(t *testing.T) {
	withForkWalkHold(t, 100)
	now := time.Now()
	require.True(t, HoldProductionForForkWalk(108, now))
	common.SetHeight(108) // the adopted branch reached what the walk saw
	require.False(t, ProductionHeld(now.Add(time.Second)))
}

func TestForkWalkHoldStepAndCap(t *testing.T) {
	withForkWalkHold(t, 100)
	now := time.Now()
	require.True(t, HoldProductionForForkWalk(108, now))
	require.True(t, ProductionHeld(now.Add(forkWalkHoldStep)))
	require.False(t, ProductionHeld(now.Add(forkWalkHoldStep+time.Second)), "a walk without a further step held past its step")

	// Steps renew it, never past the cap.
	start := now.Add(time.Hour)
	for at := start; at.Before(start.Add(forkWalkHoldCap)); at = at.Add(forkWalkHoldStep - time.Second) {
		require.True(t, HoldProductionForForkWalk(110, at))
	}
	require.True(t, ProductionHeld(start.Add(forkWalkHoldCap)))
	require.False(t, ProductionHeld(start.Add(forkWalkHoldCap+time.Second)), "the walk outlived its cap")

	// After a walk that reached its cap, no walk holds for the cooldown.
	afterCap := start.Add(forkWalkHoldCap + time.Second)
	require.False(t, HoldProductionForForkWalk(120, afterCap))
	require.False(t, HoldProductionForForkWalk(120, start.Add(forkWalkHoldCap+forkWalkHoldCooldown-time.Second)))
	require.True(t, HoldProductionForForkWalk(120, start.Add(forkWalkHoldCap+forkWalkHoldCooldown+time.Second)))
}

func TestForkWalkHoldClearedWhenTheWalkGivesUpOrARewindTakesOver(t *testing.T) {
	withForkWalkHold(t, 100)
	now := time.Now()
	require.True(t, HoldProductionForForkWalk(108, now))
	ClearForkWalkHold()
	require.False(t, ProductionHeld(now))
	// A cleared walk starts no cooldown: the next one holds at once.
	require.True(t, HoldProductionForForkWalk(108, now.Add(time.Second)))

	startProductionHold(105, now)
	forkWalkHold.Lock()
	active := forkWalkHold.active
	forkWalkHold.Unlock()
	require.False(t, active, "the rewind's hold did not take over from the walk's")
	require.True(t, ProductionHeld(now.Add(time.Second)))
}
