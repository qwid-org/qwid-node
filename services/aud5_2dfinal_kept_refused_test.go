package services

import (
	"errors"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/stretchr/testify/require"
)

// Final re-review, Minor 1: when the rewind to the kept blocks' parent is
// refused for a local read fault (target selection stops, final review m-1),
// the kept blocks are this node's only copy of them - the record stays and
// the restore is retried after one adoption window, as after a local fault
// during re-application. It used to drop them.
func TestKeptSuffixSurvivesARefusedRewind(t *testing.T) {
	r := newWiredRun(t, 6)
	fatal := recordFatal(t)
	// A fork rewind that never happened leaves the record with the tip above
	// its fork parent (the carried M8 set-up).
	ran := faultOnce(t, stateDB.RewindBatchTag, database.BatchFaultBeforeWrite)
	RewindForFork(r.P, ForkAdoption{Required: r.Tip() + 1, ForkBlock: make([]byte, 32), ForkHeight: r.P + 1})
	t.Cleanup(clearKeptSuffix)
	require.True(t, ran())
	require.True(t, HasKeptSuffix())
	require.Equal(t, r.Tip(), restart(t))
	keptArmed.Store(false)
	now := time.Now()
	require.False(t, RestoreKeptSuffixIfDue(now))

	restore := blocks.FailStateCommitReadForTest(func(int64) error { return errors.New("injected read fault") })
	due := now.Add(ForkAdoptionWindow + time.Minute)
	require.False(t, RestoreKeptSuffixIfDue(due), "nothing was re-applied")
	restore()
	require.True(t, HasKeptSuffix(), "a refused rewind dropped the kept blocks")
	m, ok := loadKeptMetaOrLog()
	require.True(t, ok)
	require.True(t, m.LocalFault)
	require.Equal(t, due.Unix(), m.ProgressAt)
	r.CheckTip(t, "after the refused rewind")

	require.False(t, RestoreKeptSuffixIfDue(due.Add(time.Minute)), "the retry waits one window")
	require.True(t, HasKeptSuffix())
	require.True(t, RestoreKeptSuffixIfDue(due.Add(ForkAdoptionWindow+time.Minute)))
	require.False(t, HasKeptSuffix())
	r.CheckTip(t, "after the retry")
	require.Len(t, *fatal, 1)
}
