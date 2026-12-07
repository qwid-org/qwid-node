package syncServices

import (
	"sync/atomic"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/wallet"
)

// Stage 2D, Task 7: rewinds at the sync cadence with REAL blocks - signed,
// carrying the state root, applied by the batch handler through
// CheckBaseBlock and CheckBlockAndTransferFunds (no withAppliedFunds).

// syncWiredRun is wiredchain.NewRun (blocks P+1..P+m applied live) on a
// temporary database with the sync handler's globals pinned; the node is
// then rewound to P - the live-cadence rewind, checked against the
// database at P - so the blocks can come back through sync batches.
func syncWiredRun(t *testing.T, m int) *wiredchain.Run {
	t.Helper()
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	withTempDB(t)
	savedH, savedMax, savedShift := common.GetHeight(), common.GetHeightMax(), common.ShiftToPastInReset
	t.Cleanup(func() {
		common.SetHeight(savedH)
		common.SetHeightMax(savedMax)
		common.ShiftToPastInReset = savedShift
	})
	r := wiredchain.NewRun(t, m)
	withN01Node(t)
	withFreshMissingTx(t)
	withN01Clock(t)
	if statistics.GetStatsManager() == nil {
		statistics.InitStatsManager()
	}
	common.SetHeightMax(r.Tip() + 10)
	common.ShiftToPastInReset = 1
	clearHeaderRequests(requestedPeer)
	lastForkHeaderRequestMutex.Lock()
	delete(lastForkHeaderRequest, requestedPeer)
	lastForkHeaderRequestMutex.Unlock()
	services.ResetAccountsAndBlocksSync(r.P)
	r.CheckAtP(t, "the live-cadence rewind")
	return r
}

// syncBatch hands bls - the blocks above our tip - to the sync handler as
// the requested answer of one peer, our tip block first.
func syncBatch(t *testing.T, bls []blocks.Block) {
	t.Helper()
	from := common.GetHeight()
	anchor, err := blocks.LoadBlock(from)
	if err != nil {
		t.Fatal(err)
	}
	recordHeaderRequest(requestedPeer, from, from+int64(len(bls))+5)
	OnMessage(requestedPeer, shMessage(heightsFrom(from, len(bls)+1), append([]blocks.Block{anchor}, bls...)))
}

// syncAbove re-pools the run's blocks [from, to) (relative to P+1) and syncs
// them as one batch; the node must reach the batch end.
func syncAbove(t *testing.T, r *wiredchain.Run, from, to int) {
	t.Helper()
	r.C.Repool(t, r.Above[from:to]...)
	syncBatch(t, r.Above[from:to])
	if h, want := common.GetHeight(), r.P+int64(to); h != want {
		t.Fatalf("the batch of blocks %d..%d: the node is at %d", r.P+int64(from)+1, want, h)
	}
}

// TestRewindEqualsNeverAppliedWiredSync (T4, sync cadence): blocks P+1..P+42
// applied by the sync handler in two batches of 21 - persist points at the
// batch ends only - then a rewind to P: state root and every EVM and SC key
// equal the database that stopped at P; the batches synced again reach the
// original tip root.
func TestRewindEqualsNeverAppliedWiredSync(t *testing.T) {
	const m = 42
	r := syncWiredRun(t, m)
	syncAbove(t, r, 0, 21)
	syncAbove(t, r, 21, 42)
	if got := r.SCHeights(t); len(got) != 2 || got[0] != r.P+21 || got[1] != r.P+42 {
		t.Fatalf("sync cadence persist points %v, want the batch ends %d and %d", got, r.P+21, r.P+42)
	}
	r.CheckTip(t, "synced")

	services.ResetAccountsAndBlocksSync(r.P)
	r.CheckAtP(t, "sync cadence")
	syncAbove(t, r, 0, 21)
	syncAbove(t, r, 21, 42)
	r.CheckTip(t, "synced again")
}

// TestRewindAcrossSyncBatchBoundary (Review Focus 2): batches end at P+21
// and P+42, live blocks P+43..P+45 follow; a rewind asked for P+30 - inside
// the second batch - lands on the first batch's end, whose state root is
// its marker's.
func TestRewindAcrossSyncBatchBoundary(t *testing.T) {
	r := syncWiredRun(t, 45)
	syncAbove(t, r, 0, 21)
	syncAbove(t, r, 21, 42)
	r.C.Repool(t, r.Above[42:]...)
	parent, err := blocks.LoadBlock(r.P + 42)
	if err != nil {
		t.Fatal(err)
	}
	for _, bl := range r.Above[42:] {
		if parent, err = wiredchain.ApplyLive(t, bl, parent); err != nil {
			t.Fatalf("live block %d: %v", bl.GetHeader().Height, err)
		}
	}
	r.CheckTip(t, "synced, then live")
	want := r.P + 21
	sc, err := database.MainDB.Get(append(common.StateCommitDBPrefix[:], common.GetByteInt64(want)...))
	if err != nil {
		t.Fatal(err)
	}

	services.ResetAccountsAndBlocksSync(r.P + 30)

	if h := common.GetHeight(); h != want {
		t.Fatalf("a rewind asked for %d landed on %d, want the batch end %d", r.P+30, h, want)
	}
	if got := wiredchain.StateRootAt(t, want); string(got.GetBytes()) != string(sc) {
		t.Fatalf("the state root after the rewind %x, SC+%d is %x", got.GetBytes(), want, sc)
	}
	if err := blocks.VerifyStateCommit(want); err != nil {
		t.Fatal(err)
	}
	for h := want + 1; h <= r.Tip(); h++ {
		if _, err := blocks.LoadBlock(h); err == nil {
			t.Fatalf("block %d survived the rewind", h)
		}
		if wiredchain.Stored(t, append(common.StateCommitDBPrefix[:], common.GetByteInt64(h)...)) {
			t.Fatalf("SC+%d survived the rewind", h)
		}
	}
}

// TestFailedBlockInBatchDropsTheBatch (Review Focus 2, carried M6): the
// fifth block of a batch fails application (a producer-signed block whose
// state root is not the state's): the batch's earlier blocks are not
// persisted, the state is the batch start's, no EVM or SC key changed, no
// block of the batch stays stored; the next sync applies the stored blocks
// of the batch - without the bad block's successor in the failed one - and
// reaches the same roots as a node that never saw the bad block.
func TestFailedBlockInBatchDropsTheBatch(t *testing.T) {
	r := syncWiredRun(t, 42)
	bad := r.Above[4]
	bad.BaseBlock.BaseHeader.StateRoot = common.GetHashFromBytes([]byte("not the state after block P+4..."))
	r.C.Reseal(t, &bad)
	before := wiredchain.EVMDump(t)
	r.C.Repool(t, r.Above[:4]...)
	syncBatch(t, append(append([]blocks.Block{}, r.Above[:4]...), bad))

	if h := common.GetHeight(); h != r.P {
		t.Fatalf("after the failed batch the node is at %d, want the batch start %d", h, r.P)
	}
	r.CheckAtP(t, "after the failed batch")
	wiredchain.RequireSameEVMDump(t, before, wiredchain.EVMDump(t), "the failed batch")
	for h := r.P + 1; h <= r.P+5; h++ {
		if _, err := blocks.LoadBlock(h); err == nil {
			t.Fatalf("block %d of the failed batch is stored", h)
		}
	}

	syncAbove(t, r, 0, 21)
	syncAbove(t, r, 21, 42)
	r.CheckTip(t, "the batch synced again")
}

// TestCrashBeforePersistBatchSyncPath (T5, Review Focus 3), sync-batch path:
// the persist batch at the end of the second batch fails before it is
// written, after the batch's blocks and the native snapshots of its end
// were stored; EVMStateFatal records the stop. The restart lands on the
// previous batch end, whose marker verifies, and the batch synced again
// reaches the root a node without the fault has.
func TestCrashBeforePersistBatchSyncPath(t *testing.T) {
	r := syncWiredRun(t, 42)
	syncAbove(t, r, 0, 21)
	var fatal []string
	savedFatal := blocks.EVMStateFatal
	blocks.EVMStateFatal = func(m string) { fatal = append(fatal, m) }
	t.Cleanup(func() { blocks.EVMStateFatal = savedFatal })
	var hit atomic.Bool
	restore := database.SetBatchFaultForTest(func(tag string) database.BatchFault {
		if tag != stateDB.PersistBatchTag || hit.Load() {
			return database.BatchFaultNone
		}
		hit.Store(true)
		return database.BatchFaultBeforeWrite
	})
	t.Cleanup(restore)
	r.C.Repool(t, r.Above[21:42]...)
	syncBatch(t, r.Above[21:42])
	restore()
	end := r.P + 42
	if !hit.Load() || len(fatal) != 1 {
		t.Fatalf("the batch-end persist: hook ran %v, fatal %v", hit.Load(), fatal)
	}
	if !account.AccountsStoredAtHeight(end) || wiredchain.Stored(t, append(common.StateCommitDBPrefix[:], common.GetByteInt64(end)...)) {
		t.Fatal("setup: the native snapshots of the batch end are stored, its marker is not")
	}

	// The restart: the EVM state reopened, the start-up chain check.
	savedWallet := wallet.GetActiveWallet()
	empty := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	wallet.SetActiveWallet(&empty)
	t.Cleanup(func() { wallet.SetActiveWallet(savedWallet) })
	blocks.InitStateDB()
	services.SetBlockHeightAfterCheck()
	if h := common.GetHeight(); h != r.P+21 {
		t.Fatalf("the restart landed on %d, want the previous batch end %d", h, r.P+21)
	}
	if err := blocks.VerifyStateCommit(r.P + 21); err != nil {
		t.Fatal(err)
	}
	for h := r.P + 22; h <= end; h++ {
		if _, err := blocks.LoadBlock(h); err == nil {
			t.Fatalf("block %d of the failed batch survived the start-up", h)
		}
	}
	syncAbove(t, r, 21, 42)
	r.CheckTip(t, "the batch synced again after the crash")
}
