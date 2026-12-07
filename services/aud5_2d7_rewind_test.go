package services

import (
	"bytes"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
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

// ---------------------------------------------------------------- T4 wired

// newWiredRun is wiredchain.NewRun on a temporary database, with the
// globals it moves restored.
func newWiredRun(t *testing.T, m int) *wiredchain.Run {
	t.Helper()
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	withTempDB(t)
	savedHeight, savedSyncing := common.GetHeight(), common.IsSyncing.Load()
	t.Cleanup(func() {
		common.SetHeight(savedHeight)
		common.IsSyncing.Store(savedSyncing)
	})
	return wiredchain.NewRun(t, m)
}

// TestRewindEqualsNeverAppliedWired (T4, Review Focus 2 and 5): real signed
// blocks P+1..P+m applied through CheckBlockAndTransferFunds - a token
// registered, a contract created, one created and destroyed in a single
// transaction, a slot zeroed and a storage tree emptied above P - then a
// rewind to P through ResetAccountsAndBlocksSync: the state root and every
// key of ES ER EC EN EA ET EM EU SC equal the database that stopped at P;
// the blocks re-applied reach the original tip root. Two cadences here -
// live (a persist point per block) and the kept-suffix re-application (one
// per bucket of 20 and at the end); the sync-batch cadence (batches of 21)
// is TestRewindEqualsNeverAppliedWiredSync in services/syncService, the
// package of the batch handler.
func TestRewindEqualsNeverAppliedWired(t *testing.T) {
	const m = 42
	t.Run("live", func(t *testing.T) {
		r := newWiredRun(t, m)
		require.Len(t, r.SCHeights(t), m, "live cadence: a persist point per block")
		ResetAccountsAndBlocksSync(r.P)
		r.CheckAtP(t, "live cadence")
		r.ReapplyLive(t, "live cadence")
	})
	t.Run("kept suffix", func(t *testing.T) {
		r := newWiredRun(t, m)
		keptSuffixRound(t, r)
		require.Equal(t, []int64{r.P + 20, r.P + 40, r.P + m}, r.SCHeights(t),
			"kept-suffix cadence: a persist point per bucket of 20 and at the end")
		ResetAccountsAndBlocksSync(r.P)
		r.CheckAtP(t, "kept-suffix cadence")
		r.ReapplyLive(t, "kept-suffix cadence")
	})
}

// keptSuffixRound rewinds to P for a fork (RewindForFork keeps the removed
// blocks; the rewind itself must equal the database at P), lets the adopted
// branch stall past the adoption window and restores: the kept blocks are
// re-applied, persisted per bucket, up to the original tip root.
func keptSuffixRound(t *testing.T, r *wiredchain.Run) {
	t.Helper()
	RewindForFork(r.P, ForkAdoption{Required: r.Tip() + 1, ForkBlock: bytes.Repeat([]byte{0xF0}, 32), ForkHeight: r.P + 1})
	t.Cleanup(clearKeptSuffix)
	require.True(t, HasKeptSuffix())
	r.CheckAtP(t, "after the fork rewind")
	r.C.Repool(t, r.Above...)
	require.True(t, RestoreKeptSuffixIfDue(time.Now().Add(ForkAdoptionWindow+time.Minute)), "the kept blocks were not re-applied")
	require.False(t, HasKeptSuffix())
	r.CheckTip(t, "the re-applied kept suffix")
	last, err := blocks.LoadBlock(r.Tip())
	require.NoError(t, err)
	r.C.Tip = last
}

// TestForkRewindThroughRewindForFork: RewindForFork with EVM activity in the
// removed suffix (token, contract creation, create-and-destroy, slot zeroed,
// storage tree emptied), the branch abandoned, the suffix re-applied: the
// tip root, the EVM root and the current EVM state are as before the fork
// rewind.
func TestForkRewindThroughRewindForFork(t *testing.T) {
	r := newWiredRun(t, 25)
	before := wiredchain.EVMDump(t)
	keptSuffixRound(t, r)
	after := wiredchain.EVMDump(t)
	// The persist points differ (one per bucket of 20 and at the end, where
	// the live path had one per block): the current state does not.
	for _, d := range []map[string]string{before, after} {
		for k := range d {
			if p := k[:2]; p == string(common.EVMUndoDBPrefix[:]) || p == string(common.StateCommitDBPrefix[:]) ||
				p == string(common.EVMMetaDBPrefix[:]) {
				delete(d, k)
			}
		}
	}
	wiredchain.RequireSameEVMDump(t, before, after, "the re-applied suffix")
	require.Equal(t, []int64{r.P + 20, r.P + 25}, r.SCHeights(t))
	require.Equal(t, 1, wiredchain.Tokens(t))
}
