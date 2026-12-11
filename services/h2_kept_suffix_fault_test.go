package services

import (
	"bytes"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/stretchr/testify/require"
)

// H2 / FORKCHOICE-01: a fork rewind whose backup of the removed blocks cannot
// be stored is refused before anything is touched - otherwise a second fault
// or a restart could leave the old branch unrecoverable. A rewind that adopts
// nothing keeps going without its record.

// failKeptWrites makes storeKept's batch fail before it writes anything and
// reports whether the hook saw it.
func failKeptWrites(t *testing.T) *bool {
	t.Helper()
	seen := new(bool)
	restore := database.SetBatchFaultForTest(func(tag string) database.BatchFault {
		if tag == keptSuffixBatchTag {
			*seen = true
			return database.BatchFaultBeforeWrite
		}
		return database.BatchFaultNone
	})
	t.Cleanup(restore)
	return seen
}

// keptRecord is every FK key with its value.
func keptRecord(t *testing.T) map[string]string {
	t.Helper()
	keys, err := database.MainDB.LoadAllKeys(common.KeptSuffixDBPrefix[:])
	require.NoError(t, err)
	out := map[string]string{}
	for _, k := range keys {
		v, err := database.MainDB.Get(k)
		require.NoError(t, err)
		out[string(k)] = string(v)
	}
	return out
}

// nodeAt is what must not move when a rewind is refused.
type nodeAt struct {
	height, stored int64
	root           common.Hash
	dump           map[string]string
}

func nodeNow(t *testing.T) nodeAt {
	t.Helper()
	stored, err := blocks.LastHeightStoredInBlocks()
	require.NoError(t, err)
	return nodeAt{common.GetHeight(), stored, wiredchain.StateRootAt(t, 0), wiredchain.StateDump(t)}
}

func requireUnmoved(t *testing.T, want nodeAt) {
	t.Helper()
	got := nodeNow(t)
	require.Equal(t, want.height, got.height, "the height moved")
	require.Equal(t, want.stored, got.stored, "stored blocks were removed")
	require.Equal(t, want.root, got.root, "the state root changed")
	wiredchain.RequireSameStateDump(t, want.dump, got.dump, "refused fork rewind")
}

func TestForkRewindRefusedWhenBackupCannotBeStored(t *testing.T) {
	r := newWiredRun(t, 3)
	fatal := recordFatal(t)
	t.Cleanup(clearKeptSuffix)
	t.Cleanup(clearProductionHold)
	before := nodeNow(t)
	seen := failKeptWrites(t)
	fork := bytes.Repeat([]byte{0xF1}, 32)
	ok := RewindForFork(r.P, ForkAdoption{Required: r.Tip() + 1, ForkBlock: fork, ForkHeight: r.P + 1})
	require.True(t, *seen, "the backup was never written")
	require.False(t, ok, "a fork rewind without its backup went through")
	require.Empty(t, *fatal)
	requireUnmoved(t, before)
	require.False(t, HasKeptSuffix())
	require.Empty(t, keptRecord(t))
	require.False(t, ProductionHeld(time.Now()), "a refused fork rewind holds production")
	require.False(t, IsAbandonedFork(fork), "a local storage fault marked the branch abandoned")
}

func TestForkRetargetRefusedWhenRecordCannotBeStored(t *testing.T) {
	r := newWiredRun(t, 3)
	fatal := recordFatal(t)
	t.Cleanup(clearKeptSuffix)
	t.Cleanup(clearProductionHold)
	require.True(t, RewindForFork(r.P+2, ForkAdoption{Required: r.Tip() + 1, ForkBlock: bytes.Repeat([]byte{0xF2}, 32), ForkHeight: r.Tip()}))
	require.True(t, HasKeptSuffix())
	record := keptRecord(t)
	before := nodeNow(t)
	seen := failKeptWrites(t)
	fork := bytes.Repeat([]byte{0xF3}, 32)
	ok := RewindForFork(r.P, ForkAdoption{Required: r.Tip() + 1, ForkBlock: fork, ForkHeight: r.P + 1})
	require.True(t, *seen, "the record was never extended")
	require.False(t, ok, "a fork rewind past an unwritable record went through")
	require.Empty(t, *fatal)
	requireUnmoved(t, before)
	require.Equal(t, record, keptRecord(t), "the first fork's record changed")
	require.True(t, ProductionHeld(time.Now()), "the first fork's production hold ended")
	require.False(t, IsAbandonedFork(fork))
}

// A rewind that adopts nothing (start-up, a failed block) must not be
// stranded by the backup: the record is dropped and the rewind completes.
func TestPlainRewindBelowRecordGoesOnWhenRecordCannotBeStored(t *testing.T) {
	r := newWiredRun(t, 3)
	fatal := recordFatal(t)
	t.Cleanup(clearKeptSuffix)
	t.Cleanup(clearProductionHold)
	require.True(t, RewindForFork(r.P+2, ForkAdoption{Required: r.Tip() + 1, ForkBlock: bytes.Repeat([]byte{0xF4}, 32), ForkHeight: r.Tip()}))
	seen := failKeptWrites(t)
	require.True(t, ResetAccountsAndBlocksSync(r.P))
	require.True(t, *seen)
	require.Empty(t, *fatal)
	require.Equal(t, r.P, common.GetHeight())
	require.False(t, HasKeptSuffix())
}
