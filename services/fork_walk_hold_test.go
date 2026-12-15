package services

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/stretchr/testify/require"
)

// The fork-walk hold (forkWalkHold.go): while the node walks down a branch
// that was longer than ours to its fork point, it does not grow its own -
// for a bounded time per walk, per source and in all (audit 2026-12-15 B1).

var (
	srcA = [4]byte{203, 0, 113, 1}
	srcB = [4]byte{203, 0, 113, 2}
	srcC = [4]byte{203, 0, 113, 3}
)

func withForkWalkHold(t *testing.T, h int64) *[][4]byte {
	t.Helper()
	saved := common.GetHeight()
	savedPenalty := forkWalkPenalize
	var charged [][4]byte
	forkWalkPenalize = func(ip [4]byte) { charged = append(charged, ip) }
	resetForkWalkHoldForTest()
	t.Cleanup(func() {
		common.SetHeight(saved)
		forkWalkPenalize = savedPenalty
		resetForkWalkHoldForTest()
		clearProductionHold()
	})
	common.SetHeight(h)
	return &charged
}

func TestForkWalkHoldOnlyForALongerBranch(t *testing.T) {
	withForkWalkHold(t, 100)
	now := time.Now()
	require.False(t, HoldProductionForForkWalk(srcA, 100, now), "a branch as long as ours held production")
	require.False(t, ProductionHeld(now))
	require.True(t, HoldProductionForForkWalk(srcA, 108, now))
	require.True(t, ProductionHeld(now.Add(time.Minute)))
}

func TestForkWalkHoldEndsAtTheBranchTip(t *testing.T) {
	withForkWalkHold(t, 100)
	now := time.Now()
	require.True(t, HoldProductionForForkWalk(srcA, 108, now))
	common.SetHeight(108) // the adopted branch reached what the walk saw
	require.False(t, ProductionHeld(now.Add(time.Second)))
}

// One walk holds for forkWalkHoldMax from its first step: later steps of the
// same walk do not move the deadline.
func TestForkWalkHoldStepsDoNotExtendIt(t *testing.T) {
	withForkWalkHold(t, 100)
	now := time.Now()
	require.True(t, HoldProductionForForkWalk(srcA, 108, now))
	for at := now.Add(30 * time.Second); at.Before(now.Add(forkWalkHoldMax)); at = at.Add(30 * time.Second) {
		require.True(t, HoldProductionForForkWalk(srcA, 110, at))
	}
	require.True(t, ProductionHeld(now.Add(forkWalkHoldMax-time.Second)))
	require.False(t, ProductionHeld(now.Add(forkWalkHoldMax+time.Second)), "steps extended the hold past its bound")
}

// A hold that ends without a rewind - timed out, or given up early - keeps
// its source from holding again for forkWalkSourceCooldown after its end.
// Another source may hold meanwhile.
func TestForkWalkHoldSourceCooldownAfterEveryEndWithoutRewind(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(now time.Time) time.Time // ends the hold, returns when it ended
	}{
		{"timed out", func(now time.Time) time.Time {
			require.False(t, ProductionHeld(now.Add(forkWalkHoldMax+time.Second)))
			return now.Add(forkWalkHoldMax)
		}},
		{"gave up early", func(now time.Time) time.Time {
			ClearForkWalkHold(srcA, now.Add(20*time.Second))
			return now.Add(20 * time.Second)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withForkWalkHold(t, 100)
			now := time.Now()
			require.True(t, HoldProductionForForkWalk(srcA, 108, now))
			ended := tc.end(now)
			after := ended.Add(5 * time.Second)
			require.False(t, HoldProductionForForkWalk(srcA, 120, after), "the source held again inside its cooldown")
			require.False(t, ProductionHeld(after))
			require.False(t, HoldProductionForForkWalk(srcA, 120, ended.Add(forkWalkSourceCooldown-time.Second)))
			require.True(t, HoldProductionForForkWalk(srcB, 120, after), "another source was refused")
			ClearForkWalkHold(srcB, after.Add(time.Second))
			require.True(t, HoldProductionForForkWalk(srcA, 120, ended.Add(forkWalkSourceCooldown+time.Second)))
		})
	}
}

// An answer about another walk does not end somebody else's hold, and a
// second source's evidence neither replaces nor extends it.
func TestForkWalkHoldIsItsSourcesOwn(t *testing.T) {
	withForkWalkHold(t, 100)
	now := time.Now()
	require.True(t, HoldProductionForForkWalk(srcA, 108, now))
	ClearForkWalkHold(srcB, now.Add(time.Second))
	require.True(t, ProductionHeld(now.Add(2*time.Second)), "another source's answer ended the hold")
	require.True(t, HoldProductionForForkWalk(srcB, 500, now.Add(time.Minute)))
	require.False(t, ProductionHeld(now.Add(forkWalkHoldMax+time.Second)), "another source extended the hold")
	// srcB started no hold of its own, so it has no cooldown.
	require.True(t, HoldProductionForForkWalk(srcB, 500, now.Add(forkWalkHoldMax+2*time.Second)))
}

// In any forkWalkWindow the holds of all sources together last at most
// forkWalkWindowBudget; a hold that starts with less left lasts only that.
func TestForkWalkHoldGlobalBudget(t *testing.T) {
	withForkWalkHold(t, 100)
	start := time.Now()
	at := start
	held := time.Duration(0)
	for i := 0; held < forkWalkWindowBudget; i++ {
		src := [4]byte{198, 51, 100, byte(i)}
		require.True(t, HoldProductionForForkWalk(src, 108, at), "source %d was refused with %v used", i, held)
		left := forkWalkWindowBudget - held
		want := min(forkWalkHoldMax, left)
		require.True(t, ProductionHeld(at.Add(want-time.Second)))
		require.False(t, ProductionHeld(at.Add(want+time.Second)), "source %d held longer than %v", i, want)
		held += want
		at = at.Add(want + 2*time.Second)
	}
	require.False(t, HoldProductionForForkWalk(srcC, 108, at), "a new source held production past the window's budget")
	require.False(t, ProductionHeld(at))
	// Once the oldest hold leaves the window there is room again.
	require.True(t, HoldProductionForForkWalk(srcC, 108, start.Add(forkWalkWindow+forkWalkHoldMax+time.Second)))
}

// Only a source whose first request was never answered loses trust, once.
func TestForkWalkHoldChargesOnlyAnUnansweredWalk(t *testing.T) {
	charged := withForkWalkHold(t, 100)
	now := time.Now()

	require.True(t, HoldProductionForForkWalk(srcA, 108, now))
	require.False(t, ProductionHeld(now.Add(forkWalkHoldMax+time.Second)))
	require.False(t, ProductionHeld(now.Add(forkWalkHoldMax+2*time.Second)))
	require.Equal(t, [][4]byte{srcA}, *charged, "an unanswered walk is charged once")

	*charged = nil
	later := now.Add(time.Hour)
	require.True(t, HoldProductionForForkWalk(srcB, 108, later))
	require.True(t, HoldProductionForForkWalk(srcB, 108, later.Add(time.Minute))) // it answered: a further step
	require.False(t, ProductionHeld(later.Add(forkWalkHoldMax+time.Second)))
	require.Empty(t, *charged, "a source that answered was charged for a slow walk")

	later = later.Add(time.Hour)
	require.True(t, HoldProductionForForkWalk(srcC, 108, later))
	ClearForkWalkHold(srcC, later.Add(time.Second)) // answered: the branch was weaker
	require.Empty(t, *charged, "a source whose branch we judged weaker was charged")
}

func TestForkWalkHoldTakenOverByARewind(t *testing.T) {
	withForkWalkHold(t, 100)
	now := time.Now()
	require.True(t, HoldProductionForForkWalk(srcA, 108, now))
	startProductionHold(105, now.Add(time.Second))
	forkWalkHold.Lock()
	active := forkWalkHold.active
	forkWalkHold.Unlock()
	require.False(t, active, "the rewind's hold did not take over from the walk's")
	require.True(t, ProductionHeld(now.Add(2*time.Second)))
	// A walk that led to a rewind leaves its source no cooldown.
	clearProductionHold()
	require.True(t, HoldProductionForForkWalk(srcA, 108, now.Add(3*time.Second)))
}
