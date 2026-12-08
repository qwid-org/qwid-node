package blocks

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// StorePersistPoint makes h a persist point (stage 2D, design sec. 5): the
// accounts, staking and DEX snapshots of h, THEN the EVM persist batch
// carrying SC+h, last (S9-03); its failure stops the node (R1/R5), so no
// state of h is committed ahead of the snapshots it commits. nativeErr
// receives each failed native store (nil: logged - the height then fails
// account.CheckSnapshotsLoadable and is never a rewind target). The live
// path, the kept-suffix re-application and genesis call it; the sync batch
// end does the same, timed per phase, in syncService.
func StorePersistPoint(h int64, nativeErr func(error)) {
	if account.UsesStore() {
		PersistStateOrDie(h)
		return
	}
	if nativeErr == nil {
		nativeErr = func(err error) { logger.GetLogger().Println(err) }
	}
	if err := account.StoreAccounts(h); err != nil {
		nativeErr(err)
	}
	if err := account.StoreStakingAccounts(h); err != nil {
		nativeErr(err)
	}
	if err := account.StoreViewInputs(h); err != nil {
		nativeErr(err)
	} else if err := account.PruneViewInputs(h); err != nil {
		nativeErr(err)
	}
	// DEX pools and per-provider balances are consensus state read by
	// later swaps; every persist point needs their snapshot (QWID-2026-12).
	if err := account.StoreDexAccounts(h); err != nil {
		nativeErr(err)
	}
	PersistStateOrDie(h)
}

// CommitLiveBlock stores a block the live path applied (CheckBaseBlock and
// CheckBlockAndTransferFunds passed on its parent) and makes its height a
// persist point; every SnapshotPruneInterval blocks it applies the native
// snapshot retention (the EVM undo journal keeps its own, at every persist
// point). A failed StoreBlock is returned before anything else is written:
// the caller resets to the parent. It does not move the height.
func CommitLiveBlock(bl *Block) error {
	if err := bl.StoreBlock(); err != nil {
		return err
	}
	h := bl.GetHeader().Height
	logger.GetLogger().Println("New Block success -------------------------------------", h)
	StorePersistPoint(h, nil)
	// Each native store writes a full copy of its state under this height,
	// every block; retention keeps a dense recent window plus sparse
	// checkpoints (account/snapshotRetention.go). Throttled: pruning scans
	// the snapshot keyspace, not worth doing every 10 seconds.
	if !account.UsesStore() && h%common.SnapshotPruneInterval == 0 {
		account.PruneStateSnapshots(h)
	}
	return nil
}
