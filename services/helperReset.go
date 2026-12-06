package services

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/voting"
	"sync/atomic"
)

var QUIT = atomic.Bool{}

func init() {
	QUIT.Store(false)
}

func AdjustShiftInPastInReset(height int64) {
	common.ShiftToPastMutex.Lock()
	defer common.ShiftToPastMutex.Unlock()
	h := common.GetHeight()
	if height-h <= 0 {
		common.ShiftToPastInReset = 1
		return
	}
	common.ShiftToPastInReset += 2
	if common.ShiftToPastInReset > height {
		common.ShiftToPastInReset = height
	}
	if common.ShiftToPastInReset < 1 {
		common.ShiftToPastInReset = 1
	}
}

func RevertVMToBlockHeight(height int64) bool {
	blocks.StateMutex.Lock()
	defer blocks.StateMutex.Unlock()
	lastNum := 0
	for h, n := range blocks.State.HeightToSnapShotNum {
		if h > height {
			continue
		}
		if n > lastNum {
			lastNum = n
		}
	}

	blocks.State.RevertToSnapshot(lastNum)
	blocks.State.CleanupContractsAfterHeight(height)

	// Snapshots are stored only for blocks that changed contract state, so the
	// exact height usually has none. The closest snapshot at-or-below it is not
	// an approximation: every state change writes its own snapshot, hence the
	// state at that snapshot IS the state at `height`.
	loaded, err := blocks.State.LoadAtOrBelow(height)
	if err != nil {
		// Nothing restorable (typically a database from before EVM snapshots
		// existed). Keep the in-memory state and mark it changed, so the next
		// applied block persists a full snapshot and later rewinds have a base.
		logger.GetLogger().Println("no EVM snapshot at or below height", height,
			"- keeping in-memory EVM state:", err)
		blocks.State.MarkChanged()
	} else if loaded < height {
		logger.GetLogger().Println("EVM state restored from snapshot at", loaded,
			"- no contract activity between", loaded, "and", height)
	}

	// Drop snapshots of the branch being abandoned; a stale one above the
	// rewind point would resurrect dead-chain state on the next restart.
	if err := blocks.State.RemoveStoredAbove(height); err != nil {
		logger.GetLogger().Println("could not prune EVM snapshots above height", height, ":", err)
	}
	return true
}

// restorableHeight walks down from height to the closest height whose accounts
// and staking snapshots are both present, so a rewind lands on a height whose
// state can actually be restored. Returns -1 when nothing is restorable.
func restorableHeight(height int64) int64 {
	for h := height; h >= 0; h-- {
		if account.AccountsStoredAtHeight(h) && account.StakingAccountsStoredAtHeight(h) {
			return h
		}
	}
	return -1
}

// SupplyInvariantDelta reports how far the stored state at `height` deviates
// from the supply the block at that height declares:
//
//	accounts + staked + rewarded + block.BlockFee - block.Supply
//
// This is the same invariant CheckBlockAndTransferFunds enforces before applying
// the next block, so a non-zero result means the snapshot is unusable as a base:
// every following block will be rejected with "block supply checking fails vs
// account balances" and the node can never move on.
//
// It LOADS the stored snapshots into the live in-memory state, so call it only
// from a path that is about to (re)load state anyway.
func SupplyInvariantDelta(height int64) (int64, error) {
	bl, err := blocks.LoadBlock(height)
	if err != nil {
		return 0, err
	}
	if err := account.LoadAccounts(height); err != nil {
		return 0, err
	}
	if err := account.LoadStakingAccounts(height); err != nil {
		return 0, err
	}
	staked, rewarded := blocks.GetSupplyInStakedAccounts()
	return blocks.GetSupplyInAccounts() + staked + rewarded + bl.BlockFee - bl.GetBlockSupply(), nil
}

// consistentRewindTarget walks down from height to the closest height that is
// both restorable and internally consistent, so a rewind cannot land on a
// snapshot that is guaranteed to reject every following block. Heights whose
// block is missing are accepted as-is: an unauditable height must not make the
// rewind impossible. The audit stops common.MaxStartupRewind blocks below the
// requested height, so a corruption older than that degrades to the previous
// behaviour instead of rewinding the node back towards genesis.
func consistentRewindTarget(height int64) int64 {
	floor := height - common.MaxStartupRewind
	for h := height; h >= 0; h-- {
		if !account.AccountsStoredAtHeight(h) || !account.StakingAccountsStoredAtHeight(h) {
			continue
		}
		if h < floor {
			logger.GetLogger().Println("no self-consistent state within", common.MaxStartupRewind,
				"blocks below", height, "- rewinding to", h, "without the supply check")
			return h
		}
		delta, err := SupplyInvariantDelta(h)
		if err != nil {
			// Cannot audit (no block stored at that height) - accept it.
			return h
		}
		if delta == 0 {
			return h
		}
		logger.GetLogger().Println("stored state at height", h, "breaks the block-supply invariant by",
			delta, "- rewinding further back")
	}
	return -1
}

// ResetAccountsAndBlocksSync rewinds the node to `height`, taking the block lock
// so no block application can be running concurrently. A rewind replaces the
// global account state: doing that under a block that is mid-apply makes that
// block persist the rewound state under its own height, which desynchronises
// balances from the fee ledger permanently. Callers that already hold
// common.BlockMutex must use ResetAccountsAndBlocksSyncLocked instead.
func ResetAccountsAndBlocksSync(height int64) {
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()
	ResetAccountsAndBlocksSyncLocked(height)
}

// ResetAccountsAndBlocksSyncLocked is ResetAccountsAndBlocksSync for callers that
// already hold common.BlockMutex.
func ResetAccountsAndBlocksSyncLocked(height int64) {
	resetAccountsAndBlocksSyncLocked(height, nil)
}

// resetAccountsAndBlocksSyncLocked is the rewind. adopt is set by a fork
// rewind (RewindForFork): the removed blocks are kept until the adopted
// branch passes the old height (forkSuffix.go). Every rewind below a kept
// record's fork point extends the record first.
func resetAccountsAndBlocksSyncLocked(height int64, adopt *ForkAdoption) {
	logger.GetLogger().Println("reset to ", height)
	if height < 0 {
		logger.GetLogger().Println("try to reset from negative height")
		height = 0
	}

	// Land on a height whose state we can restore. Aborting here instead would
	// leave common.GetHeight() untouched, so the very next sync batch would
	// rediscover the same fork and the node would never make progress.
	target := consistentRewindTarget(height)
	if target < 0 {
		logger.GetLogger().Println("no restorable accounts snapshot at or below height", height,
			"- cannot rewind, staying in sync mode")
		common.IsSyncing.Store(true)
		return
	}
	if target != height {
		logger.GetLogger().Println("no state snapshot at height", height, "- rewinding to", target, "instead")
		height = target
	}
	// H2: keep the blocks about to be removed (or extend a kept record down
	// to the new target) before anything is deleted.
	keepSuffixBeforeRewind(height, adopt)

	// The target's signature schemes, read before any state changes (GOV-04
	// fix round 1): a target whose config cannot be read fails the rewind,
	// as a state that cannot be restored does, rather than leaving the node
	// on the target's state with the abandoned branch's schemes.
	enc1, enc2, err := blocks.EncryptionConfigsOfBlock(height)
	if err != nil {
		logger.GetLogger().Println("cannot read the signature schemes of block", height, ":", err,
			"- cannot rewind, staying in sync mode")
		common.IsSyncing.Store(true)
		return
	}
	if err := account.LoadAccounts(height); err != nil {
		logger.GetLogger().Println("cannot load accounts at height", height, ":", err,
			"- cannot rewind, staying in sync mode")
		common.IsSyncing.Store(true)
		return
	}
	if err := account.LoadStakingAccounts(height); err != nil {
		logger.GetLogger().Println("cannot load staking accounts at height", height, ":", err,
			"- cannot rewind, staying in sync mode")
		common.IsSyncing.Store(true)
		return
	}
	// DEX state must come back to the rewind target with everything else; the
	// loader falls back to the newest snapshot at or below the target when the
	// exact height has none (QWID-2026-12). Tolerated on failure only because a
	// database from before DEX snapshots existed has nothing to load — the
	// state then legitimately stays as-is rather than blocking the rewind.
	if err := account.LoadDexAccounts(height); err != nil {
		logger.GetLogger().Println("cannot load dex accounts at height", height, ":", err,
			"- continuing the rewind with in-memory dex state")
	}

	ha, err := account.LastHeightStoredInAccounts()
	if err != nil {
		logger.GetLogger().Println(err)
	}
	hsa, err := account.LastHeightStoredInStakingAccounts()
	if err != nil {
		logger.GetLogger().Println(err)
	}
	hb, err := blocks.LastHeightStoredInBlocks()
	if err != nil {
		logger.GetLogger().Println(err)
	}
	blocks.ApplyEncryptionConfigs(enc1, enc2)
	hd, err := account.LastHeightStoredInDexAccounts()
	if err != nil {
		logger.GetLogger().Println(err)
	}

	if RevertVMToBlockHeight(height) == false {
		logger.GetLogger().Println("reverting VM to height ", height, " fails.")
	}

	for i := hb; i > height; i-- {
		err := blocks.RemoveBlockFromDB(i)
		if err != nil {
			logger.GetLogger().Println(err)
		}
	}
	// Undo public-key registrations above the rewind target in a single journal
	// sweep, instead of one RocksDB iterator per removed block (QWID-2026-07
	// annex; sync-perf optimization).
	top := max(hb, ha, hsa, common.GetHeight())
	blocks.UnregisterPubKeysAboveHeight(height, top)
	// The escrow and multisig pools come back to the target with the rest of
	// the state (F3-07).
	transactionsPool.UndoPendingPoolsAbove(height)
	for i := ha; i > height; i-- {
		err := account.RemoveAccountsFromDB(i)
		if err != nil {
			logger.GetLogger().Println(err)
		}
	}
	for i := hsa; i > height; i-- {
		err := account.RemoveStakingAccountsFromDB(i)
		if err != nil {
			logger.GetLogger().Println(err)
		}
	}
	// The snapshots above height are gone; the recorded last-stored heights
	// must follow, or the next lookup would point into the removed range.
	account.SetLastStoredSnapshotHeights(height)
	for i := hd; i > height; i-- {
		err := account.RemoveDexAccountsFromDB(i)
		if err != nil {
			logger.GetLogger().Println(err)
		}
	}

	hm, err := transactionsPool.LastHeightStoredInMerleTrie()
	if err != nil {
		logger.GetLogger().Println(err)
	}
	for i := hm; i > height; i-- {
		err := transactionsPool.RemoveMerkleTrieFromDB(i)
		if err != nil {
			logger.GetLogger().Println(err)
		}
	}

	// Oracle submissions and scheme votes from the abandoned branch sit above
	// the new tip: the producer would embed proofs the block verifier rejects,
	// and the strictly-newer save rule would refuse every fresh submission
	// until the chain regrew past them - a lone producer stayed stuck until
	// restarted. Keep tip+1: the next block's nonces build on our tip.
	oracles.DropSubmissionsAbove(height + 1)
	voting.DropVotesAbove(height + 1)
	// AUD-M10: the same for attestations and for the nonce replay records
	// (registered by the nonce service): a stale entry refused the new
	// branch's attestation and nonce of the same validator and height.
	oracles.DropAttestationsAbove(height + 1)
	NotifyRewind(height)

	common.SetHeight(height)
	logger.GetLogger().Println("reset to ", height, " is successful")
}
