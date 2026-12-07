package services

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/wallet"
	"github.com/stretchr/testify/require"
)

// Stage 2D, Task 7 (T5, T6 on the wired node): crash points around the
// persist and rewind batches through the database fault seam, the failure
// policy of a rewind, and a fatal stop that leaves a kept-suffix record.

// faultOnce fails the first committed batch tagged tag with f; the returned
// function reports whether the hook ran for that tag (it is not consulted
// for an empty batch or a closed database).
func faultOnce(t *testing.T, tag string, f database.BatchFault) (ran func() bool) {
	t.Helper()
	var hit atomic.Bool
	restore := database.SetBatchFaultForTest(func(got string) database.BatchFault {
		if got != tag || hit.Load() {
			return database.BatchFaultNone
		}
		hit.Store(true)
		return f
	})
	t.Cleanup(restore)
	return hit.Load
}

// recordFatal replaces EVMStateFatal by a recorder.
func recordFatal(t *testing.T) *[]string {
	t.Helper()
	msgs := &[]string{}
	saved := blocks.EVMStateFatal
	blocks.EVMStateFatal = func(m string) { *msgs = append(*msgs, m) }
	t.Cleanup(func() { blocks.EVMStateFatal = saved })
	return msgs
}

// restart is a node start on the same database: the EVM state reopened
// (reading EM only) and the start-up chain check; it returns the height the
// node starts from.
func restart(t *testing.T) int64 {
	t.Helper()
	savedWallet := wallet.GetActiveWallet()
	empty := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	wallet.SetActiveWallet(&empty)
	t.Cleanup(func() { wallet.SetActiveWallet(savedWallet) })
	blocks.InitStateDB()
	h, err := checkMainChain()
	require.NoError(t, err)
	common.SetHeight(h)
	return h
}

// runBelowTip is a wired run of m blocks rewound by one: the node at
// Tip()-1 with the last block left to apply.
func runBelowTip(t *testing.T, m int) *wiredchain.Run {
	t.Helper()
	r := newWiredRun(t, m)
	ResetAccountsAndBlocksSync(r.Tip() - 1)
	require.Equal(t, r.Tip()-1, common.GetHeight())
	r.C.Repool(t, r.Above[len(r.Above)-1])
	return r
}

func lastBlockOf(t *testing.T, h int64) blocks.Block {
	t.Helper()
	bl, err := blocks.LoadBlock(h)
	require.NoError(t, err)
	return bl
}

// TestCrashBeforePersistBatch (T5, Review Focus 3), live path: the persist
// batch of h fails before it is written, after the native snapshots of h
// were stored; EVMStateFatal records the stop. The restart lands on E = h-1,
// whose marker verifies, and re-applying h reaches the root a node without
// the fault has. The sync-batch path is
// TestCrashBeforePersistBatchSyncPath (services/syncService).
func TestCrashBeforePersistBatch(t *testing.T) {
	r := runBelowTip(t, 4)
	h := r.Tip()
	fatal := wiredchain.StopOnFatal(t)
	ran := faultOnce(t, stateDB.PersistBatchTag, database.BatchFaultBeforeWrite)
	require.True(t, wiredchain.RunUntilFatal(func() {
		wiredchain.ApplyLive(t, r.Above[len(r.Above)-1], lastBlockOf(t, h-1))
	}), "the failed persist did not stop the node")
	require.True(t, ran(), "the persist batch never reached the fault hook")
	require.Len(t, *fatal, 1)
	require.Contains(t, (*fatal)[0], "persisting the EVM state at height")
	// The live site's ordering guard (blocks.CommitLiveBlock, the commit of
	// nonceService.applyLiveBlock): the stop came after the snapshots.
	wiredchain.RequireNativeFirst(t, h, "live block")

	require.Equal(t, h-1, restart(t), "the restart did not land on E = h-1")
	require.NoError(t, blocks.VerifyStateCommit(h-1))
	_, err := blocks.LoadBlock(h)
	require.Error(t, err, "block h survived the start-up")
	require.False(t, account.AccountsStoredAtHeight(h))

	r.C.Repool(t, r.Above[len(r.Above)-1])
	_, err = wiredchain.ApplyLive(t, r.Above[len(r.Above)-1], lastBlockOf(t, h-1))
	require.NoError(t, err)
	r.CheckTip(t, "re-applied after the crash")
	require.Len(t, *fatal, 1)
}

// TestKeptSuffixPersistsNativeFirst: the kept-suffix re-application's
// persist point (the first bucket end, P+20) puts the native snapshots
// before the EVM persist batch - its failure stops the node with the
// snapshots stored and no SC.
func TestKeptSuffixPersistsNativeFirst(t *testing.T) {
	r := newWiredRun(t, 22)
	RewindForFork(r.P, ForkAdoption{Required: r.Tip() + 1, ForkBlock: bytes.Repeat([]byte{0xF0}, 32), ForkHeight: r.P + 1})
	t.Cleanup(clearKeptSuffix)
	r.CheckAtP(t, "after the fork rewind")
	fatal := wiredchain.StopOnFatal(t)
	ran := faultOnce(t, stateDB.PersistBatchTag, database.BatchFaultBeforeWrite)
	require.True(t, wiredchain.RunUntilFatal(func() {
		RestoreKeptSuffixIfDue(time.Now().Add(ForkAdoptionWindow + time.Minute))
	}), "the failed persist did not stop the node")
	require.True(t, ran())
	require.Len(t, *fatal, 1)
	require.Contains(t, (*fatal)[0], fmt.Sprintf("at height %d", r.P+20))
	wiredchain.RequireNativeFirst(t, r.P+20, "kept-suffix bucket end")
}

// TestCrashAfterPersistBatch (T5): the persist batch of h is written but its
// commit reports an error - the stop happens with h committed; the restart
// lands on h with the root a node without the fault has.
func TestCrashAfterPersistBatch(t *testing.T) {
	r := runBelowTip(t, 4)
	h := r.Tip()
	fatal := recordFatal(t)
	ran := faultOnce(t, stateDB.PersistBatchTag, database.BatchFaultAfterWrite)
	_, err := wiredchain.ApplyLive(t, r.Above[len(r.Above)-1], lastBlockOf(t, h-1))
	require.NoError(t, err)
	require.True(t, ran())
	require.Len(t, *fatal, 1)

	require.Equal(t, h, restart(t), "the restart did not land on h")
	require.NoError(t, blocks.VerifyStateCommit(h))
	r.CheckTip(t, "after the restart")
}

// TestCrashBeforeRewindBatch (T5, T6 failing commit): the rewind's batch
// fails before it is written - after the native state of the target was
// loaded: fatal; the database is still the old tip's, and the restart finds
// that tip consistent.
func TestCrashBeforeRewindBatch(t *testing.T) {
	r := newWiredRun(t, 6)
	before := wiredchain.EVMDump(t)
	fatal := recordFatal(t)
	ran := faultOnce(t, stateDB.RewindBatchTag, database.BatchFaultBeforeWrite)
	ResetAccountsAndBlocksSync(r.P)
	require.True(t, ran(), "the rewind batch never reached the fault hook")
	require.Len(t, *fatal, 1)
	require.Contains(t, (*fatal)[0], "rewind of the EVM state")
	wiredchain.RequireSameEVMDump(t, before, wiredchain.EVMDump(t), "a failed rewind batch")

	require.Equal(t, r.Tip(), restart(t))
	r.CheckTip(t, "the old tip after the restart")
}

// TestCrashAfterRewindBatch (T5): the rewind's batch is written, then the
// stop - before the blocks and native snapshots above the target were
// removed. The restart's walk starts at E = target, accepts it and removes
// the rest: the database is the one that stopped at the target.
func TestCrashAfterRewindBatch(t *testing.T) {
	r := newWiredRun(t, 6)
	fatal := recordFatal(t)
	ran := faultOnce(t, stateDB.RewindBatchTag, database.BatchFaultAfterWrite)
	ResetAccountsAndBlocksSync(r.P)
	require.True(t, ran())
	require.Len(t, *fatal, 1)
	for h := r.P + 1; h <= r.Tip(); h++ {
		_, err := blocks.LoadBlock(h)
		require.NoError(t, err, "setup: block %d is still stored", h)
		require.True(t, account.AccountsStoredAtHeight(h), "setup: the snapshot of %d is still stored", h)
	}

	require.Equal(t, r.P, restart(t))
	r.CheckAtP(t, "the restart after the rewind batch")
	for h := r.P + 1; h <= r.Tip(); h++ {
		_, err := blocks.LoadBlock(h)
		require.Error(t, err, "block %d survived the start-up", h)
		require.False(t, account.AccountsStoredAtHeight(h))
	}
	r.ReapplyLive(t, "after the restart")
}

// rewindSnapshot is what a refused rewind must leave untouched: the EVM and
// SC keys, the height, E, and the state in memory - accounts, staking, DEX
// and EVM, through the state root that hashes them canonically (their maps
// marshal in no fixed order).
type rewindSnapshot struct {
	keys   map[string]string
	root   common.Hash
	dex    int
	height int64
	e      int64
}

func takeRewindSnapshot(t *testing.T) rewindSnapshot {
	t.Helper()
	blocks.StateMutex.Lock()
	e := blocks.State.Height()
	blocks.StateMutex.Unlock()
	h := common.GetHeight()
	return rewindSnapshot{keys: wiredchain.EVMDump(t), root: wiredchain.StateRootAt(t, h),
		dex: len(account.DexAccounts.AllDexAccounts), height: h, e: e}
}

// TestRewindRefusalTouchesNothing (T6 wired): a rewind refused before
// anything is touched - target below the journal floor, a gap in the
// journal, no marker, an unreadable accounts, staking or DEX snapshot at
// every candidate - leaves every EVM and SC key, the accounts, staking and
// DEX state in memory and the height as they were, sets IsSyncing and is
// never fatal.
func TestRewindRefusalTouchesNothing(t *testing.T) {
	saved := common.SnapshotRetentionBlocks
	t.Cleanup(func() { common.SnapshotRetentionBlocks = saved })
	snapshotKey := func(p [2]byte, h int64) []byte { return append(p[:], common.GetByteInt64(h)...) }
	for _, c := range []struct {
		name   string
		target func(r *wiredchain.Run, f int64) int64
		break_ func(t *testing.T, r *wiredchain.Run, f, target int64)
	}{
		{"below the floor", func(r *wiredchain.Run, f int64) int64 { return f - 1 }, nil},
		{"journal gap", func(r *wiredchain.Run, f int64) int64 { return r.P }, func(t *testing.T, r *wiredchain.Run, f, target int64) {
			require.NoError(t, database.MainDB.Delete(undoKey(r.Tip()-2)))
		}},
		{"no marker", func(r *wiredchain.Run, f int64) int64 { return r.P }, func(t *testing.T, r *wiredchain.Run, f, target int64) {
			for h := f; h <= target; h++ {
				require.NoError(t, database.MainDB.Delete(snapshotKey(common.StateCommitDBPrefix, h)))
			}
		}},
		{"accounts snapshot unreadable", func(r *wiredchain.Run, f int64) int64 { return r.P }, func(t *testing.T, r *wiredchain.Run, f, target int64) {
			for h := f; h <= target; h++ {
				keys, err := database.MainDB.LoadAllKeys(snapshotKey(common.AccountsDBPrefix, h))
				require.NoError(t, err)
				require.NotEmpty(t, keys)
				for _, k := range keys {
					require.NoError(t, database.MainDB.Put(k, []byte{0xff, 0xfe}))
				}
			}
		}},
		{"staking snapshot unreadable", func(r *wiredchain.Run, f int64) int64 { return r.P }, func(t *testing.T, r *wiredchain.Run, f, target int64) {
			for h := f; h <= target; h++ {
				require.NoError(t, database.MainDB.Put(append(snapshotKey(common.StakingAccountsDBPrefix, h), 7), []byte{0xff, 0xff, 0xff}))
			}
		}},
		{"DEX snapshot unreadable", func(r *wiredchain.Run, f int64) int64 { return r.P }, func(t *testing.T, r *wiredchain.Run, f, target int64) {
			for h := f; h <= target; h++ {
				require.NoError(t, database.MainDB.Delete(snapshotKey(common.DexAccountsDBPrefix, h)))
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			common.SnapshotRetentionBlocks = 12
			r := newWiredRun(t, 6)
			blocks.StateMutex.Lock()
			f := blocks.State.JournalFloor()
			blocks.StateMutex.Unlock()
			require.Equal(t, r.Tip()-12, f)
			target := c.target(r, f)
			if c.break_ != nil {
				c.break_(t, r, f, target)
			}
			fatal := recordFatal(t)
			before := takeRewindSnapshot(t)
			common.IsSyncing.Store(false)

			ResetAccountsAndBlocksSync(target)

			require.Empty(t, *fatal, "a refusal reached the fatal path")
			require.True(t, common.IsSyncing.Load(), "the refusal does not report sync mode")
			after := takeRewindSnapshot(t)
			require.Equal(t, before.height, after.height)
			require.Equal(t, before.e, after.e)
			require.Equal(t, before.root, after.root, "the accounts, staking, DEX or EVM state in memory changed")
			require.Equal(t, before.dex, after.dex)
			wiredchain.RequireSameEVMDump(t, before.keys, after.keys, "a refused rewind")
		})
	}
}

// TestRewindMismatchIsFatal (T6 wired): a tampered old value in the journal
// record above the target makes the recomputed root differ - after the
// native loads, so it is fatal, naming the target, E and both roots; the
// database stays E's.
func TestRewindMismatchIsFatal(t *testing.T) {
	r := newWiredRun(t, 6)
	key := undoKey(r.P + 1)
	v, err := database.MainDB.Get(key)
	require.NoError(t, err)
	// u64 length, u64 previous height, root(32), u32 slot count, then the
	// first slot entry: address(20) key(32) OLD(32).
	const oldAt = 8 + 8 + 32 + 4 + 20 + 32
	require.Greater(t, len(v), oldAt+32)
	v = append([]byte{}, v...)
	v[oldAt+31] ^= 0x01
	require.NoError(t, database.MainDB.Put(key, v))
	before := wiredchain.EVMDump(t)
	fatal := recordFatal(t)

	ResetAccountsAndBlocksSync(r.P)

	require.Len(t, *fatal, 1)
	msg := (*fatal)[0]
	for _, want := range []string{"to " + itoa(r.P), "E " + itoa(r.Tip()), "recomputed root", "the journal names"} {
		require.True(t, strings.Contains(msg, want), "the fatal message %q does not name %q", msg, want)
	}
	wiredchain.RequireSameEVMDump(t, before, wiredchain.EVMDump(t), "a mismatched rewind")
	blocks.StateMutex.Lock()
	e := blocks.State.Height()
	blocks.StateMutex.Unlock()
	require.Equal(t, r.Tip(), e)
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

// undoKey is the key of chunk 0 of the journal record of h.
func undoKey(h int64) []byte {
	k := append([]byte{}, common.EVMUndoDBPrefix[:]...)
	k = binary.BigEndian.AppendUint64(k, uint64(h))
	return append(k, 0, 0, 0, 0)
}

// Carried M8: a fatal stop after keepSuffixBeforeRewind (a fork rewind whose
// EVM rewind batch failed) leaves a kept-suffix record for a rewind that
// never happened. The restart finds the old tip consistent; the record's
// rules then re-apply the kept blocks - our own chain - on top of the fork
// point once the adoption window passes, and drop the record: no wedge, the
// tip's roots unchanged.
func TestStaleKeptSuffixAfterAFatalForkRewind(t *testing.T) {
	r := newWiredRun(t, 6)
	fatal := recordFatal(t)
	ran := faultOnce(t, stateDB.RewindBatchTag, database.BatchFaultBeforeWrite)
	RewindForFork(r.P, ForkAdoption{Required: r.Tip() + 1, ForkBlock: make([]byte, 32), ForkHeight: r.P + 1})
	t.Cleanup(clearKeptSuffix)
	require.True(t, ran())
	require.Len(t, *fatal, 1)
	require.True(t, HasKeptSuffix(), "setup: the record was written before the failed rewind")

	require.Equal(t, r.Tip(), restart(t))
	r.CheckTip(t, "the old tip after the restart")
	keptArmed.Store(false) // a new process
	now := time.Now()
	require.False(t, RestoreKeptSuffixIfDue(now), "the first look after a start only arms the window")
	require.True(t, HasKeptSuffix())
	require.True(t, RestoreKeptSuffixIfDue(now.Add(ForkAdoptionWindow+time.Minute)))
	require.False(t, HasKeptSuffix(), "the stale record was not settled")
	r.CheckTip(t, "after the stale record was settled")
	require.Len(t, *fatal, 1)
}
