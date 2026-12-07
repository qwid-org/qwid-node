package services

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/wallet"
	"github.com/stretchr/testify/require"
)

// Stage 2D, Task 7: rewinds on the wired node.

// journalReads counts the reads of EVM undo-journal keys.
type journalReads struct {
	stateDB.Backend
	n int
}

func (c *journalReads) GetOptional(key []byte) ([]byte, bool, error) {
	if bytes.HasPrefix(key, common.EVMUndoDBPrefix[:]) {
		c.n++
	}
	return c.Backend.GetOptional(key)
}

// countJournalReads reopens the EVM state over the database through a
// journal-read counter.
func countJournalReads(t *testing.T) *journalReads {
	t.Helper()
	c := &journalReads{Backend: stateDB.NewDBBackend(database.MainDB)}
	st, err := stateDB.OpenStateDB(c)
	require.NoError(t, err)
	blocks.StateMutex.Lock()
	blocks.State = st
	blocks.StateMutex.Unlock()
	return c
}

// Carried M4: a 128-point rewind walks the journal chain twice - once to
// choose and check the target before anything is touched, once to undo it -
// where it walked three times (the target search, the pre-check, the undo).
func TestRewindWalksTheJournalTwice(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withTempDB(t)
	storeEVMChain(t, 200, func(int64) bool { return true }, 50, 100, 150)
	savedHeight := common.GetHeight()
	defer common.SetHeight(savedHeight)
	common.SetHeight(200)
	c := countJournalReads(t)

	ResetAccountsAndBlocksSync(72)

	require.Equal(t, int64(72), common.GetHeight())
	require.Equal(t, uint64(50), evmNonceAt(0xAA))
	t.Logf("a 128-point rewind read %d journal keys (one walk = 128)", c.n)
	require.Equal(t, 2*128, c.n, "the rewind walks the chain more than twice")
}

// Carried M4: the start-up walk decides its candidates with one journal
// walk; a candidate failing after the EVM check (its marker does not match
// the stored state) costs no further walk. Before, every candidate walked
// the chain from E: quadratic in the depth.
func TestStartUpWalksTheJournalOnce(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withTempDB(t)
	storeLinkedChain(t, 200, func(int64) bool { return true })
	savedHeight := common.GetHeight()
	defer common.SetHeight(savedHeight)
	common.SetHeight(200)
	savedWallet := wallet.GetActiveWallet()
	empty := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	wallet.SetActiveWallet(&empty)
	t.Cleanup(func() { wallet.SetActiveWallet(savedWallet) })
	// Every marker from 73 up names another state: those heights fail
	// VerifyStateCommit after their EVM check passed.
	for h := int64(73); h <= 200; h++ {
		require.NoError(t, database.MainDB.Put(append(common.StateCommitDBPrefix[:], common.GetByteInt64(h)...), bytes.Repeat([]byte{0xEE}, 32)))
	}
	c := countJournalReads(t)

	h, err := checkMainChain()
	require.NoError(t, err)
	require.Equal(t, int64(72), h)
	t.Logf("start-up deciding 129 candidates and rewinding 128 points read %d journal keys", c.n)
	require.LessOrEqual(t, c.n, 3*128, "the start-up walk is not linear")
}

// Retention: the rewind-target search never proposes a height below the
// journal floor F; a rewind asked for below it is refused before anything
// is touched (the node stays in sync mode), one at F lands on F.
func TestRewindTargetNeverBelowTheFloor(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withTempDB(t)
	saved := common.SnapshotRetentionBlocks
	common.SnapshotRetentionBlocks = 10
	t.Cleanup(func() { common.SnapshotRetentionBlocks = saved })
	storeEVMChain(t, 40, func(int64) bool { return true }, 25, 33)
	blocks.StateMutex.Lock()
	f := blocks.State.JournalFloor()
	blocks.StateMutex.Unlock()
	require.Equal(t, int64(30), f)
	savedHeight, savedSyncing := common.GetHeight(), common.IsSyncing.Load()
	t.Cleanup(func() {
		common.SetHeight(savedHeight)
		common.IsSyncing.Store(savedSyncing)
	})
	common.SetHeight(40)

	for h := int64(40); h >= 0; h-- {
		got := consistentRewindTarget(h)
		if h >= f {
			require.Equal(t, h, got, "candidate %d", h)
		} else {
			require.Equal(t, int64(-1), got, "a target below F was proposed for %d", h)
		}
	}
	common.IsSyncing.Store(false)
	ResetAccountsAndBlocksSync(29)
	require.Equal(t, int64(40), common.GetHeight(), "a rewind below F happened")
	require.True(t, common.IsSyncing.Load())
	ResetAccountsAndBlocksSync(30)
	require.Equal(t, int64(30), common.GetHeight())
	require.Equal(t, uint64(25), evmNonceAt(0xAA))
	require.NoError(t, blocks.VerifyStateCommit(30))
}
