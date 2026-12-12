package services

import (
	"errors"
	"fmt"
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

// Stage 2D final review m-2: a start-up whose own rewind is refused stops
// with the store-unusable class - never goes on at a height the reset did
// not produce (the node ran at height 0 with the state of another height).
// Here the walk accepts tip-1 and the reset's read of SC+(tip-1) fails.
func TestStartUpStopsWhenItsRewindIsRefused(t *testing.T) {
	r, _ := startupBelowTip(t, 0)
	var reads atomic.Int32
	t.Cleanup(blocks.FailStateCommitReadForTest(func(h int64) error {
		if h == r.Tip()-1 && reads.Add(1) == 2 {
			return errors.New("injected read failure of the rewind target's marker")
		}
		return nil
	}))
	before := wiredchain.StateDump(t)

	h, err := checkMainChain()

	require.Equal(t, int32(2), reads.Load(), "setup: the reset never read SC+(tip-1)")
	require.True(t, errors.Is(err, errEVMStoreUnusable), "error %v", err)
	require.Equal(t, int64(-1), h)
	msg, stop := startupStopMessage(err)
	require.True(t, stop)
	require.Contains(t, msg, "unreadable right now")
	wiredchain.RequireSameStateDump(t, before, wiredchain.StateDump(t), "a start-up whose rewind was refused")
	_, loadErr := blocks.LoadBlock(r.Tip())
	require.NoError(t, loadErr, "start-up removed blocks")
}

// Stage 2D final review m-3: a READ ERROR of block 0 at start-up stops the
// node (errChainHeightUnreadable) - it is not "no genesis", which re-ran
// genesis over the loaded chain and overwrote the snapshots at 0. A
// database without block 0 is still a fresh node (-1, no stop).
func TestStartUpGenesisReadErrorStops(t *testing.T) {
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	withTempDB(t)
	blocks.InitStateDB()
	h, err := checkMainChain()
	require.Equal(t, int64(-1), h, "an empty database is a fresh node")
	_, stop := startupStopMessage(err)
	require.False(t, stop, "an empty database stopped start-up: %v", err)

	storeEVMChain(t, 10, func(int64) bool { return true })
	at0 := func() (string, string) {
		a, err := database.MainDB.Get(account.ViewInputsKey(0))
		require.NoError(t, err)
		sc, err := database.MainDB.Get(append(append([]byte{}, common.StateCommitDBPrefix[:]...), common.GetByteInt64(0)...))
		require.NoError(t, err)
		return string(a), string(sc)
	}
	accounts0, sc0 := at0()
	var fails atomic.Int32
	saved := readGenesisIndex
	readGenesisIndex = func() ([]byte, bool, error) {
		if fails.Add(1) == 1 {
			return nil, false, errors.New("injected read failure of block 0")
		}
		return saved()
	}
	t.Cleanup(func() { readGenesisIndex = saved })

	h, err = checkMainChain()

	require.Equal(t, int32(1), fails.Load(), "setup: the genesis read never reached the fault")
	require.True(t, errors.Is(err, errChainHeightUnreadable), "error %v", err)
	require.Equal(t, int64(-1), h)
	msg, stop := startupStopMessage(err)
	require.True(t, stop, "a failed read of block 0 does not stop start-up")
	require.NotContains(t, msg, "delete")
	a, sc := at0()
	require.Equal(t, accounts0, a, "the view inputs at 0 changed")
	require.Equal(t, sc0, sc, "SC+0 changed")

	// The read works again: start-up goes on from the stored chain.
	savedWallet := wallet.GetActiveWallet()
	empty := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	wallet.SetActiveWallet(&empty)
	t.Cleanup(func() { wallet.SetActiveWallet(savedWallet) })
	h, err = checkMainChain()
	require.NoError(t, err)
	require.GreaterOrEqual(t, h, int64(0))
}

// Stage 2D final review m-4: the rewind's FATAL message names the E the
// store had BEFORE the rewind, taken from RewindState's error
// (blocks.StateRewindError) - never State.Height() read after the store broke
// (store contract 1). Here the rewind batch is written and its commit still
// reports an error: the store is broken, the database is at the target.
func TestRewindFatalNamesThePreRewindE(t *testing.T) {
	r := newWiredRun(t, 4)
	fatal := recordFatal(t)
	ran := faultOnce(t, stateDB.RewindBatchTag, database.BatchFaultAfterWrite)

	ResetAccountsAndBlocksSync(r.P)

	require.True(t, ran(), "the rewind batch never reached the fault hook")
	require.Len(t, *fatal, 1)
	msg := (*fatal)[0]
	want := fmt.Sprintf("from E %d to %d", r.Tip(), r.P)
	require.Contains(t, msg, want, "the fatal message does not name the pre-rewind E")
}

// Stage 2D final review m-6: the FATAL stops of a persist and of a rewind
// carry the operator's next step for a stop that repeats (CLAUDE.md,
// operator step (a)).
func TestStateFatalsCarryTheOperatorStep(t *testing.T) {
	requireStep := func(msg string) {
		t.Helper()
		for _, want := range []string{"restart the node", "if the same stop repeats", "go run ./cmd/checkState",
			"exit 2", "delete the blockchain database (never the wallets) and resync"} {
			require.Contains(t, msg, want)
		}
	}
	r := newWiredRun(t, 4)
	fatal := recordFatal(t)
	ran := faultOnce(t, stateDB.RewindBatchTag, database.BatchFaultBeforeWrite)
	ResetAccountsAndBlocksSync(r.P)
	require.True(t, ran())
	require.Len(t, *fatal, 1)
	requireStep((*fatal)[0])

	r = newWiredRun(t, 2)
	fatal = recordFatal(t)
	ran = faultOnce(t, stateDB.PersistBatchTag, database.BatchFaultBeforeWrite)
	storeTestBlock(t, r.Tip()+1, 0, 0)
	blocks.PersistStateOrDie(r.Tip() + 1)
	require.True(t, ran())
	require.Len(t, *fatal, 1)
	require.Contains(t, (*fatal)[0], "persisting the state at height")
	requireStep((*fatal)[0])
}
