package services

import (
	"bytes"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/wallet"
	"github.com/stretchr/testify/require"
)

// HOSTSUPPLY-08: a node killed inside a fork rewind, or between a block's
// storage and its persist point, must never keep a state commit marker SC+h
// that the block stored at h did not produce. The fixture has two competing
// empty blocks at P+1 by the same producer: same supply, no fee, so the
// start-up supply check cannot tell their states apart - only their RANDAO
// commitments differ.

// scFork is the scenario: our chain P+1 (a1), P+2 (a2), and b competing at
// P+1; ref maps every block hash to the state root its application produced.
type scFork struct {
	c      *wiredchain.Chain
	parent blocks.Block
	p      int64
	a1, a2 blocks.Block
	b      blocks.Block
	rootB  common.Hash
	ref    map[string]common.Hash
}

func (f *scFork) adoption() ForkAdoption {
	return ForkAdoption{Required: f.p + 3, ForkBlock: f.b.BlockHash.GetBytes(), ForkHeight: f.p + 1}
}

// applyBlockLive is wiredchain.ApplyLive returning every error instead of
// failing the test: under a kill the commit itself fails.
func applyBlockLive(bl, parent blocks.Block) error {
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()
	tree, err := blocks.CheckBaseBlock(bl, parent, true)
	defer tree.Destroy()
	if err != nil {
		return err
	}
	if err := blocks.CheckBlockAndTransferFunds(&bl, parent, tree, true); err != nil {
		return err
	}
	if err := blocks.CommitLiveBlock(&bl); err != nil {
		return err
	}
	common.SetHeight(bl.GetHeader().Height)
	return nil
}

func newSCFork(t *testing.T) *scFork {
	t.Helper()
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	withTempDB(t)
	savedHeight, savedSyncing := common.GetHeight(), common.IsSyncing.Load()
	t.Cleanup(func() {
		clearKeptSuffix()
		common.SetHeight(savedHeight)
		common.IsSyncing.Store(savedSyncing)
	})
	f := &scFork{c: wiredchain.New(t), ref: map[string]common.Hash{}}
	f.parent = f.c.Next(t)
	f.p = f.parent.GetHeader().Height
	// Below P nothing is ever rewound: the markers written there are right.
	for h := int64(0); h <= f.p; h++ {
		hash, err := blocks.LoadHashOfBlock(h)
		require.NoError(t, err)
		sc, err := database.MainDB.Get(append(common.StateCommitDBPrefix[:], common.GetByteInt64(h)...))
		require.NoError(t, err)
		f.ref[string(hash)] = common.GetHashFromBytes(sc[:common.HashLength])
	}
	f.b = f.c.SealSibling(t, f.parent)
	f.a1 = f.c.Next(t)
	rootA1 := wiredchain.StateRootAt(t, f.p+1) // the state held now
	f.ref[string(f.a1.BlockHash.GetBytes())] = rootA1
	f.a2 = f.c.Next(t)
	f.ref[string(f.a2.BlockHash.GetBytes())] = wiredchain.StateRootAt(t, f.p+2)

	// b's own state, on a clean rewind; then our chain again.
	require.True(t, ResetAccountsAndBlocksSync(f.p))
	require.NoError(t, applyBlockLive(f.b, f.parent))
	f.rootB = wiredchain.StateRootAt(t, f.p+1)
	f.ref[string(f.b.BlockHash.GetBytes())] = f.rootB
	require.True(t, ResetAccountsAndBlocksSync(f.p))
	require.NoError(t, applyBlockLive(f.a1, f.parent))
	require.NoError(t, applyBlockLive(f.a2, f.a1))
	require.Equal(t, f.p+2, common.GetHeight())

	require.NotEqual(t, rootA1, f.rootB, "setup: the competing blocks must leave different states")
	require.Equal(t, f.a1.GetBlockSupply(), f.b.GetBlockSupply(), "setup: equal supply")
	require.Zero(t, f.a1.BlockFee)
	require.Zero(t, f.b.BlockFee)
	return f
}

// scBindingProblems lists every SC marker that is not the state the block
// stored at its height produced, every marker above E, and a live state
// that is not the one SC holds at the node's height.
func (f *scFork) scBindingProblems(t *testing.T) []string {
	t.Helper()
	blocks.StateMutex.Lock()
	e := blocks.State.Height()
	blocks.StateMutex.Unlock()
	var out []string
	for h := int64(0); h <= f.p+3; h++ {
		sc, found, err := database.MainDB.GetOptional(append(common.StateCommitDBPrefix[:], common.GetByteInt64(h)...))
		require.NoError(t, err)
		if !found {
			continue
		}
		if h > e {
			out = append(out, fmt.Sprintf("SC+%d above E = %d", h, e))
			continue
		}
		hash, err := blocks.LoadHashOfBlock(h)
		if err != nil {
			out = append(out, fmt.Sprintf("SC+%d with no block stored at %d", h, h))
			continue
		}
		if want := f.ref[string(hash)]; !bytes.Equal(sc[:common.HashLength], want.GetBytes()) {
			out = append(out, fmt.Sprintf("SC+%d is %x, the block stored there (%x) produces %x", h, sc[:common.HashLength], hash[:8], want))
		}
		if !bytes.Equal(sc[common.HashLength:], hash) {
			out = append(out, fmt.Sprintf("SC+%d names block %x, the block stored there is %x", h, sc[common.HashLength:], hash))
		}
	}
	if err := blocks.VerifyStateCommit(common.GetHeight()); err != nil {
		out = append(out, err.Error())
	}
	return out
}

func (f *scFork) requireSCBindsStoredBlocks(t *testing.T, ctx string) {
	t.Helper()
	for _, p := range f.scBindingProblems(t) {
		t.Errorf("%s: %s", ctx, p)
	}
}

// restartNode is restart returning start-up's error.
func restartNode(t *testing.T) (int64, error) {
	t.Helper()
	savedWallet := wallet.GetActiveWallet()
	empty := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	wallet.SetActiveWallet(&empty)
	t.Cleanup(func() { wallet.SetActiveWallet(savedWallet) })
	blocks.InitStateDB()
	h, err := checkMainChain()
	if err == nil {
		common.SetHeight(h)
	}
	return h, err
}

// killAfter makes the process die after cut committed batches: every later
// batch is refused before it is written (fatal stops end the operation).
// The returned function reports whether the kill happened and the tag of
// the first batch refused.
func killAfter(t *testing.T, cut int) (dead func() (bool, string)) {
	t.Helper()
	var n atomic.Int64
	var killed atomic.Bool
	var first atomic.Value
	restore := database.SetBatchFaultForTest(func(tag string) database.BatchFault {
		if killed.Load() {
			return database.BatchFaultBeforeWrite
		}
		if n.Add(1) > int64(cut) {
			killed.Store(true)
			first.Store(fmt.Sprintf("%q", tag))
			return database.BatchFaultBeforeWrite
		}
		return database.BatchFaultNone
	})
	t.Cleanup(restore)
	return func() (bool, string) {
		restore()
		tag, _ := first.Load().(string)
		return killed.Load(), tag
	}
}

// killEveryBatch runs op on a fresh scenario once per cut point - after 0,
// 1, 2, ... of its batches - restarts the node and runs check, until op
// completes before its cut.
func killEveryBatch(t *testing.T, setup func(t *testing.T) *scFork, op func(f *scFork), check func(t *testing.T, f *scFork, ctx string)) {
	for cut := 0; ; cut++ {
		var done bool
		t.Run(fmt.Sprintf("cut%d", cut), func(t *testing.T) {
			f := setup(t)
			wiredchain.StopOnFatal(t)
			dead := killAfter(t, cut)
			wiredchain.RunUntilFatal(func() { op(f) })
			killed, tag := dead()
			if !killed {
				done = true
				t.Logf("op completed in %d batches", cut)
				return
			}
			blocks.StateMutex.Lock()
			e := blocks.State.Height()
			blocks.StateMutex.Unlock()
			tip, err := blocks.LastHeightStoredInBlocks()
			require.NoError(t, err)
			at, _ := blocks.LoadHashOfBlock(f.p + 1)
			ctx := fmt.Sprintf("killed after %d batches, before batch %s (E %d, block tip %d, block at P+1 %x)", cut, tag, e, tip, at[:min(len(at), 4)])
			h, err := restartNode(t)
			require.NoError(t, err, ctx)
			t.Logf("%s: restarted at %d", ctx, h)
			f.requireSCBindsStoredBlocks(t, ctx+", after the restart")
			check(t, f, ctx)
		})
		if done || t.Failed() || cut > 64 {
			return
		}
	}
}

// TestKillInAForkRewindKeepsNoAbandonedState (HOSTSUPPLY-08): the fork
// rewind to P adopting b, then b applied live, killed at every batch; after
// the restart the node is fed b and must hold b's state.
func TestKillInAForkRewindKeepsNoAbandonedState(t *testing.T) {
	killEveryBatch(t, newSCFork, func(f *scFork) {
		if !RewindForFork(f.p, f.adoption()) {
			return
		}
		_ = applyBlockLive(f.b, f.parent)
	}, func(t *testing.T, f *scFork, ctx string) {
		stored, err := blocks.LoadHashOfBlock(f.p + 1)
		onB := err == nil && bytes.Equal(stored, f.b.BlockHash.GetBytes())
		if !(common.GetHeight() == f.p+1 && onB) {
			if common.GetHeight() > f.p {
				require.True(t, RewindForFork(f.p, f.adoption()), ctx)
			}
			require.NoError(t, applyBlockLive(f.b, f.parent), ctx)
		}
		require.Equal(t, f.p+1, common.GetHeight(), ctx)
		require.Equal(t, f.rootB, wiredchain.StateRootAt(t, f.p+1), ctx+": b fed after the restart")
		f.requireSCBindsStoredBlocks(t, ctx+", b fed")
		_, err = restartNode(t)
		require.NoError(t, err, ctx)
		f.requireSCBindsStoredBlocks(t, ctx+", b fed, second restart")
	})
}

// TestKillInAKeptSuffixRestoreKeepsNoAbandonedState (HOSTSUPPLY-08): b
// adopted, the branch stalls, the kept a1, a2 are re-applied - killed at
// every batch of that restore.
func TestKillInAKeptSuffixRestoreKeepsNoAbandonedState(t *testing.T) {
	setup := func(t *testing.T) *scFork {
		f := newSCFork(t)
		require.True(t, RewindForFork(f.p, f.adoption()))
		require.NoError(t, applyBlockLive(f.b, f.parent))
		RestoreKeptSuffixIfDue(time.Now()) // b is progress: the window starts now
		require.True(t, HasKeptSuffix())
		return f
	}
	killEveryBatch(t, setup, func(f *scFork) {
		RestoreKeptSuffixIfDue(time.Now().Add(ForkAdoptionWindow + time.Minute))
	}, func(t *testing.T, f *scFork, ctx string) {})
}
