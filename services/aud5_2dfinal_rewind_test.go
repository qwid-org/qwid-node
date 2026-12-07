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

// Stage 2D final review I-2: a rewind compares the state root recomputed
// over the loaded native state with SC+target (blocks.RewindEVMState). The
// check inside the EVM store (PrepareRewind) sees only the EVM state; this
// one is what turns a rewind onto a native snapshot that does not belong to
// the target into a stop. Here the accounts snapshot at the target decodes,
// passes the supply invariant (one base unit moves between two accounts, so
// the target is still chosen) and loads - and is not the target's state.
func TestRewindOntoAlteredNativeSnapshotIsFatal(t *testing.T) {
	r := newWiredRun(t, 4)
	key := append(append([]byte{}, common.AccountsDBPrefix[:]...), common.GetByteInt64(r.P)...)
	b, err := database.MainDB.Get(key)
	require.NoError(t, err)
	var snap account.AccountsType
	require.NoError(t, snap.Unmarshal(b))
	var from, to [common.AddressLength]byte
	found := 0
	for a, acc := range snap.AllAccounts {
		switch {
		case found == 0 && acc.Balance > 0:
			from = a
			found++
		case found == 1:
			to = a
			found++
		}
	}
	require.Equal(t, 2, found, "setup: the snapshot at P needs two accounts, one funded")
	f, g := snap.AllAccounts[from], snap.AllAccounts[to]
	f.Balance--
	g.Balance++
	snap.AllAccounts[from], snap.AllAccounts[to] = f, g
	require.NoError(t, database.MainDB.Put(key, snap.Marshal()))
	require.NoError(t, account.CheckSnapshotsLoadable(r.P), "setup: the altered snapshot must still load")
	delta, err := SupplyInvariantDelta(r.P)
	require.NoError(t, err)
	require.Zero(t, delta, "setup: the altered snapshot must keep the supply invariant")

	before := wiredchain.EVMDump(t)
	fatal := recordFatal(t)

	ResetAccountsAndBlocksSync(r.P)

	require.Len(t, *fatal, 1, "a rewind onto a native state that is not the target's did not stop")
	require.Contains(t, (*fatal)[0], "does not match SC")
	wiredchain.RequireSameEVMDump(t, before, wiredchain.EVMDump(t), "a rewind refused by the SC comparison")
	blocks.StateMutex.Lock()
	e := blocks.State.Height()
	blocks.StateMutex.Unlock()
	require.Equal(t, r.Tip(), e, "the EVM store left E")
	for h := r.P + 1; h <= r.Tip(); h++ {
		_, err := blocks.LoadBlock(h)
		require.NoError(t, err, "block %d was removed", h)
	}
}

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
	before := wiredchain.EVMDump(t)

	h, err := checkMainChain()

	require.Equal(t, int32(2), reads.Load(), "setup: the reset never read SC+(tip-1)")
	require.True(t, errors.Is(err, errEVMStoreUnusable), "error %v", err)
	require.Equal(t, int64(-1), h)
	msg, stop := startupStopMessage(err)
	require.True(t, stop)
	require.Contains(t, msg, "unreadable right now")
	wiredchain.RequireSameEVMDump(t, before, wiredchain.EVMDump(t), "a start-up whose rewind was refused")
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
		a, err := database.MainDB.Get(append(append([]byte{}, common.AccountsDBPrefix[:]...), common.GetByteInt64(0)...))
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
	require.Equal(t, accounts0, a, "the accounts snapshot at 0 changed")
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
// store had BEFORE the rewind, taken from RewindEVMState's error
// (blocks.EVMRewindError) - never State.Height() read after the store broke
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
func TestEVMStateFatalsCarryTheOperatorStep(t *testing.T) {
	requireStep := func(msg string) {
		t.Helper()
		for _, want := range []string{"restart the node", "if the same stop repeats", "go run ./cmd/checkEVMState",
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
	blocks.PersistEVMStateOrDie(r.Tip() + 1)
	require.True(t, ran())
	require.Len(t, *fatal, 1)
	require.Contains(t, (*fatal)[0], "persisting the EVM state at height")
	requireStep((*fatal)[0])
}
