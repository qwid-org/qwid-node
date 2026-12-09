package services

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/stretchr/testify/require"
)

// A present marker that disagrees with the journal is distinct from a missing
// persist point. Checking it should preserve the last durable height.
func TestRewindDoesNotDropBlocksForConflictingMarker(t *testing.T) {
	r := newWiredRun(t, 4)
	h := r.Tip() - 1
	key := append(common.StateCommitDBPrefix[:], common.GetByteInt64(h)...)
	marker, err := database.MainDB.Get(key)
	require.NoError(t, err)
	marker[0] ^= 1
	require.NoError(t, database.MainDB.Put(key, marker))
	before := wiredchain.StateDump(t)
	fatal := recordFatal(t)
	root, err := blocks.ComputeStateRoot()
	require.NoError(t, err)
	ResetAccountsAndBlocksSync(h)
	wiredchain.RequireSameStateDump(t, before, wiredchain.StateDump(t), "conflicting marker")
	require.Len(t, *fatal, 1)
	require.Contains(t, (*fatal)[0], blocks.ErrStateCommitMismatch.Error())
	after, err := blocks.ComputeStateRoot()
	require.NoError(t, err)
	require.Equal(t, root, after)
	_, err = blocks.LoadBlock(r.Tip())
	require.NoError(t, err)
	require.Equal(t, r.Tip(), common.GetHeight())
	require.Equal(t, r.Tip(), blocks.State.Height(), "conflicting marker at %d", h)
}

func TestStartupStopsForConflictingTipMarker(t *testing.T) {
	r := newWiredRun(t, 4)
	h := r.Tip()
	key := append(common.StateCommitDBPrefix[:], common.GetByteInt64(h)...)
	marker, err := database.MainDB.Get(key)
	require.NoError(t, err)
	marker[0] ^= 1
	require.NoError(t, database.MainDB.Delete(account.ViewInputsKey(h)))
	for _, v := range [][]byte{marker, marker[:1]} {
		require.NoError(t, database.MainDB.Put(key, v))
		target, err := checkMainChain()
		require.ErrorIs(t, err, blocks.ErrStateCommitMismatch)
		_, stop := startupStopMessage(err)
		require.True(t, stop)
		require.Equal(t, int64(-1), target)
		require.Equal(t, h, blocks.State.Height())
		_, err = blocks.LoadBlock(h)
		require.NoError(t, err)
	}
}
