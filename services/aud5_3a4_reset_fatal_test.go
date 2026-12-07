package services

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/stretchr/testify/require"
)

// AUD5-3A-4, design section 2 (X-4): a reset to the parent refused after a
// failed block application that had already changed the state stops the
// node; a refused reset with the state intact - a fork rewind, a failure
// before the first state change - does not.

// refuseResets makes every rewind's target selection fail (the read of
// the state commit markers), so the rewind is refused before it touches
// anything; the returned function lifts it.
func refuseResets(t *testing.T) (lift func()) {
	t.Helper()
	restore := blocks.FailStateCommitReadForTest(func(int64) error { return errors.New("injected SC read fault") })
	done := false
	lift = func() {
		if !done {
			done = true
			restore()
		}
	}
	t.Cleanup(lift)
	return lift
}

// requireResetFatal fails unless msgs holds exactly one fatal stop of a
// reset to height after a failed block with reason.
func requireResetFatal(t *testing.T, msgs []string, height int64, reason string) {
	t.Helper()
	require.Len(t, msgs, 1, "fatal stops: %q", msgs)
	m := msgs[0]
	require.True(t, strings.HasPrefix(m, fmt.Sprintf("FATAL: the state could not be reset to height %d ", height)), m)
	require.Contains(t, m, "after a failed block: "+reason)
	require.True(t, strings.HasSuffix(m, blocks.EVMStateFatalStep), m)
}

func TestStateResetFatalMessage(t *testing.T) {
	msgs := recordFatal(t)
	StateResetFatal(41, "supply")
	requireResetFatal(t, *msgs, 41, "supply")
}

func TestRefusedForkRewindIsNotFatal(t *testing.T) {
	r := newWiredRun(t, 3)
	fatal := recordFatal(t)
	t.Cleanup(clearKeptSuffix)
	t.Cleanup(clearProductionHold)
	refuseResets(t)
	ok := RewindForFork(r.P, ForkAdoption{Required: r.Tip() + 1, ForkBlock: make([]byte, 32), ForkHeight: r.P + 1})
	require.False(t, ok, "a refused fork rewind reported success")
	require.Empty(t, *fatal, "a refused fork rewind stopped the node")
	require.False(t, ProductionHeld(time.Now()), "a refused fork rewind holds production")
	require.Equal(t, r.Tip(), common.GetHeight())
	require.False(t, HasKeptSuffix())
}

// The kept-suffix half of TestBatchAndKeptSuffixRefusedResetFatal (the
// batch half is in syncService): a kept block whose re-application fails
// after changing the state, with the reset to its parent refused, ends in
// the fatal stop and writes no persist point; one that failed before any
// state change does not stop.
func TestBatchAndKeptSuffixRefusedResetFatal(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		fatal bool
	}{
		{"after the state changed", fmt.Errorf("supply"), true},
		{"before any state change", fmt.Errorf("%w: sig", blocks.ErrNothingApplied), false},
		{"base check of the kept block", fmt.Errorf("verification fails: header: %w", blocks.ErrNothingApplied), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newWiredRun(t, 3)
			t.Cleanup(clearKeptSuffix)
			t.Cleanup(clearProductionHold)
			require.True(t, RewindForFork(r.P, ForkAdoption{Required: r.Tip() + 1, ForkBlock: make([]byte, 32), ForkHeight: r.P + 1}))
			require.True(t, HasKeptSuffix())
			sc := r.SCHeights(t)

			fatal := wiredchain.StopOnFatal(t)
			saved := applyKeptBlock
			calls := 0
			applyKeptBlock = func(bl *blocks.Block, parent blocks.Block) error {
				calls++
				refuseResets(t) // the reset that follows is refused
				return tc.err
			}
			t.Cleanup(func() { applyKeptBlock = saved })

			due := time.Now().Add(ForkAdoptionWindow + time.Minute)
			stopped := wiredchain.RunUntilFatal(func() { RestoreKeptSuffixIfDue(due) })
			require.Equal(t, 1, calls)
			require.Equal(t, tc.fatal, stopped)
			if tc.fatal {
				requireResetFatal(t, *fatal, r.P, "supply")
			} else {
				require.Empty(t, *fatal)
			}
			require.Equal(t, sc, r.SCHeights(t), "a persist point was written")
			require.Equal(t, r.P, common.GetHeight())
		})
	}
}

// Ruling R12: a registry read fault that persists into the reset ends in
// the rewind's own fatal stop (it cannot undo the key registrations); the
// failed block adds no second stop.
func TestRegistryFaultInTheResetStopsOnce(t *testing.T) {
	r := newWiredRun(t, 3)
	fatal := recordFatal(t)
	restore := database.FailReadsForTest(common.SchemeBreaksDBPrefix)
	ok := ResetAfterFailedBlockLocked(r.P, fmt.Errorf("supply"))
	restore()
	require.True(t, ok, "the rewind's own stop was taken for a refusal")
	require.Len(t, *fatal, 1, "fatal stops: %q", *fatal)
	require.True(t, strings.HasPrefix((*fatal)[0], fmt.Sprintf("FATAL: rewind to %d failed after the native loads: cannot undo the key registrations", r.P)), (*fatal)[0])
}
