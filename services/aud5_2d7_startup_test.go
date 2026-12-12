package services

import (
	"bytes"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/wallet"
	"github.com/stretchr/testify/require"
)

// Stage 2D, Task 7 fix round 1 (items 5, 8): how start-up stops on an EVM
// store it cannot use or a damaged journal - never by rewinding deeper.

// failingJournalReads fails the next n reads of EU keys.
type failingJournalReads struct {
	stateDB.Backend
	n *atomic.Int64
}

func (f failingJournalReads) GetOptional(key []byte) ([]byte, bool, error) {
	if bytes.HasPrefix(key, common.EVMUndoDBPrefix[:]) && f.n.Add(-1) >= 0 {
		return nil, false, errors.New("injected read error")
	}
	return f.Backend.GetOptional(key)
}

// startupBelowTip is a wired run whose tip has no accounts snapshot: the
// start-up walk must read the journal record of the tip to judge tip-1.
func startupBelowTip(t *testing.T, fails int64) (*wiredchain.Run, *atomic.Int64) {
	t.Helper()
	r := newWiredRun(t, 4)
	require.NoError(t, database.MainDB.Delete(account.ViewInputsKey(r.Tip())))
	_, kept := account.TotalsAt(r.Tip())
	require.False(t, kept)
	n := &atomic.Int64{}
	t.Cleanup(blocks.WrapStateBackendForTest(func(b stateDB.Backend) stateDB.Backend { return failingJournalReads{Backend: b, n: n} }))
	savedWallet := wallet.GetActiveWallet()
	empty := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	wallet.SetActiveWallet(&empty)
	t.Cleanup(func() { wallet.SetActiveWallet(savedWallet) })
	blocks.InitStateDB()
	n.Store(fails)
	return r, n
}

// A read that fails once is retried: start-up lands where it would have.
func TestStartUpRetriesATransientJournalRead(t *testing.T) {
	r, n := startupBelowTip(t, 1)
	h, err := checkMainChain()
	require.NoError(t, err)
	require.Equal(t, r.Tip()-1, h)
	require.Less(t, n.Load(), int64(0), "the injected failure was never hit")
}

// A read that fails twice stops start-up with the store-unusable class: no
// rewind at all, certainly not 128 blocks down; the operator message is not
// the delete prompt.
func TestStartUpReadErrorStopsInsteadOfRewindingDeeper(t *testing.T) {
	r, _ := startupBelowTip(t, 1<<30)
	before := wiredchain.StateDump(t)
	h, err := checkMainChain()
	require.True(t, errors.Is(err, errEVMStoreUnusable), "error %v", err)
	require.False(t, errors.Is(err, errChainHeightUnreadable))
	require.Equal(t, int64(-1), h)
	require.Equal(t, r.Tip(), common.GetHeight(), "start-up moved the height")
	wiredchain.RequireSameStateDump(t, before, wiredchain.StateDump(t), "a start-up stopped by a read error")
	_, loadErr := blocks.LoadBlock(r.Tip())
	require.NoError(t, loadErr, "start-up removed blocks")
	msg, stop := startupStopMessage(err)
	require.True(t, stop)
	require.Contains(t, msg, "checkState")
	require.Contains(t, msg, "unreadable right now")
}

// A damaged journal record on the walk stops start-up with its own class
// and a message sending the operator to checkState, explaining both
// outcomes.
func TestStartUpDamagedJournalStops(t *testing.T) {
	r, _ := startupBelowTip(t, 0)
	require.NoError(t, database.MainDB.Delete(undoKey(r.Tip())))
	before := wiredchain.StateDump(t)
	h, err := checkMainChain()
	require.True(t, errors.Is(err, errEVMJournalDamaged), "error %v", err)
	require.Equal(t, int64(-1), h)
	require.Equal(t, r.Tip(), common.GetHeight())
	wiredchain.RequireSameStateDump(t, before, wiredchain.StateDump(t), "a start-up stopped by a damaged journal")
	msg, stop := startupStopMessage(err)
	require.True(t, stop)
	for _, want := range []string{"go run ./cmd/checkState", "could not read", "corruption", "resync"} {
		require.Contains(t, msg, want)
	}
}

// A store that cannot be used (broken by a failed persist) is its own
// class, not "cannot read the chain height".
func TestStartUpBrokenStoreIsItsOwnClass(t *testing.T) {
	r := newWiredRun(t, 2)
	ran := faultOnce(t, stateDB.PersistBatchTag, database.BatchFaultBeforeWrite)
	storeTestBlock(t, r.Tip()+1, 0, 0)
	require.Error(t, blocks.PersistState(r.Tip()+1))
	require.True(t, ran())
	h, err := checkMainChain()
	require.True(t, errors.Is(err, errEVMStoreUnusable), "error %v", err)
	require.False(t, errors.Is(err, errChainHeightUnreadable))
	require.Equal(t, int64(-1), h)
	msg, stop := startupStopMessage(err)
	require.True(t, stop)
	require.NotContains(t, msg, "cannot read the chain height")
}

func TestStartupUnreadableViewKeepsTip(t *testing.T) {
	r := newWiredRun(t, 3)
	require.NoError(t, database.MainDB.Put(account.ViewInputsKey(r.Tip()), []byte{0xff}))
	h, err := checkMainChain()
	require.ErrorIs(t, err, errEVMStoreUnusable)
	require.Equal(t, int64(-1), h)
	require.Equal(t, r.Tip(), blocks.State.Height())
	_, err = blocks.LoadBlock(r.Tip())
	require.NoError(t, err)
}

func TestStartupGenesisOnlyRewindsBothTrees(t *testing.T) {
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	savedHeight := common.GetHeight()
	t.Cleanup(func() { common.SetHeight(savedHeight) })
	withTempDB(t)
	storeChainWithBalances(t, 1, 1, 100, nil)
	require.NoError(t, database.MainDB.Delete(append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(1)...)))
	blocks.InitStateDB()
	require.Equal(t, int64(99), account.Totals().Balances)
	h, err := checkMainChain()
	require.NoError(t, err)
	require.Zero(t, h)
	require.Zero(t, blocks.State.Height())
	require.Equal(t, int64(100), account.Totals().Balances)
	require.NoError(t, blocks.VerifyStateCommit(0))
	_, kept := account.TotalsAt(1)
	require.False(t, kept)
}
