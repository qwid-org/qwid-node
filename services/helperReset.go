package services

import (
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsPool"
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
// It reads the stored snapshots into throwaway values and changes no live
// state (stage 2D: the rewind's checks run before anything is touched).
func SupplyInvariantDelta(height int64) (int64, error) {
	var t account.SupplyTotals
	var ok bool
	if fault := blocks.GuardLocalFault(func() { t, ok = account.TotalsAt(height) }); fault != nil {
		return 0, fault
	}
	if !ok {
		return 0, account.ErrNoViewInputs
	}
	bl, err := blocks.LoadBlock(height)
	if err != nil {
		return 0, err
	}
	return t.Balances + t.Staked + t.Rewards + bl.BlockFee - bl.GetBlockSupply(), nil
}

// consistentRewindTarget checks the candidate roots, NW totals and block supply.
// An absent marker can be skipped. A contradictory marker stops the walk with
// an error. Read failures leave the node at its current height. Callers hold
// common.BlockMutex while searching and performing the rewind.
func consistentRewindTarget(height int64) (int64, *blocks.StateRewindTargets, error) {
	floor := height - common.MaxStartupRewind
	targets, err := blocks.NewStateRewindTargets()
	if err != nil {
		logger.GetLogger().Println("cannot read the EVM undo journal:", err)
		return -1, nil, nil
	}
	for h := height; h >= 0; h-- {
		// Stage 2D: a rewind target is a persist point the EVM store can
		// reach - SC+h exists, h lies in [journal floor, E] and its undo
		// chain is whole. Checked first: it is the cheap check now.
		if err := targets.Check(h); err != nil {
			if errors.Is(err, blocks.ErrStateCommitMismatch) {
				return -1, nil, err
			}
			if errors.Is(err, stateDB.ErrRewindRefused) {
				continue
			}
			// A read that failed (or a store that cannot be used) says
			// nothing about h: a deeper rewind would drop blocks for a
			// local fault (final review m-1). No target.
			logger.GetLogger().Println("LOCAL STORAGE FAULT: cannot decide whether height", h,
				"is a rewind target:", err, "- no rewind")
			return -1, nil, nil
		}
		delta, err := SupplyInvariantDelta(h)
		if errors.Is(err, blocks.ErrLocalStorage) {
			logger.GetLogger().Println("cannot read view inputs at", h, err)
			return -1, nil, nil
		}
		if errors.Is(err, account.ErrNoViewInputs) {
			continue
		}
		if h < floor {
			logger.GetLogger().Println("no self-consistent state within", common.MaxStartupRewind,
				"blocks below", height, "- rewinding to", h, "without the supply check")
			return h, targets, nil
		}
		if err != nil {
			// Cannot audit (no block stored at that height) - accept it.
			return h, targets, nil
		}
		if delta == 0 {
			return h, targets, nil
		}
		logger.GetLogger().Println("stored state at height", h, "breaks the block-supply invariant by",
			delta, "- rewinding further back")
	}
	return -1, nil, nil
}

// ResetAccountsAndBlocksSync rewinds the node to `height`, taking the block lock
// so no block application can be running concurrently. A rewind replaces the
// global account state: doing that under a block that is mid-apply makes that
// block persist the rewound state under its own height, which desynchronises
// balances from the fee ledger permanently. Callers that already hold
// common.BlockMutex must use ResetAccountsAndBlocksSyncLocked instead.
//
// It reports false when the rewind was refused, which happens only before it
// touched anything: the state is the one it was called on (AUD5-3A-4). A
// rewind that fails past its checks stops the node itself (StateFatal) -
// with a test's hook that returns, true: that stop was already reported.
func ResetAccountsAndBlocksSync(height int64) bool {
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()
	return ResetAccountsAndBlocksSyncLocked(height)
}

// ResetAccountsAndBlocksSyncLocked is ResetAccountsAndBlocksSync for callers that
// already hold common.BlockMutex.
func ResetAccountsAndBlocksSyncLocked(height int64) bool {
	return resetAccountsAndBlocksSyncLocked(height, nil) != resetRefused
}

// rewindAtStartup is ResetAccountsAndBlocksSync for start-up: it reports
// the height the rewind landed on, and false when the rewind was refused or
// stopped on a fatal error (final review m-2) - start-up must not go on at
// a height the rewind did not produce.
func rewindAtStartup(height int64) (int64, bool) {
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()
	if resetAccountsAndBlocksSyncLocked(height, nil) != resetDone {
		return -1, false
	}
	return common.GetHeight(), true
}

// resetOutcome is how a rewind ended.
type resetOutcome int

const (
	// resetDone: the node stands at the rewind's target.
	resetDone resetOutcome = iota
	// resetRefused: refused before anything was touched; the state is the
	// one the rewind was called on.
	resetRefused
	// resetFatal: failed past its checks; StateFatal was called (it
	// returns only under a test's hook).
	resetFatal
)

// resetAccountsAndBlocksSyncLocked is the rewind. adopt is set by a fork
// rewind (RewindForFork): the removed blocks are kept until the adopted
// branch passes the old height (forkSuffix.go). Every rewind below a kept
// record's fork point extends the record first.
func resetAccountsAndBlocksSyncLocked(height int64, adopt *ForkAdoption) resetOutcome {
	logger.GetLogger().Println("reset to ", height)
	if height < 0 {
		logger.GetLogger().Println("try to reset from negative height")
		height = 0
	}

	// Land on a height whose state we can restore. Aborting here instead would
	// leave common.GetHeight() untouched, so the very next sync batch would
	// rediscover the same fork and the node would never make progress.
	target, targets, err := consistentRewindTarget(height)
	if err != nil {
		blocks.StateFatal(fmt.Sprintf("FATAL: checking rewind to %d: %v", height, err) + blocks.StateFatalStep)
		return resetFatal
	}
	if target < 0 {
		logger.GetLogger().Println("no restorable state at or below height", height,
			"- cannot rewind, staying in sync mode")
		common.IsSyncing.Store(true)
		return resetRefused
	}
	if target != height {
		logger.GetLogger().Println("no usable persist point at height", height, "- rewinding to", target, "instead")
		height = target
	}
	// The target's signature schemes, read before any state changes (GOV-04
	// fix round 1): a target whose config cannot be read fails the rewind,
	// as a state that cannot be restored does, rather than leaving the node
	// on the target's state with the abandoned branch's schemes.
	enc1, enc2, err := blocks.EncryptionConfigsOfBlock(height)
	if err != nil {
		logger.GetLogger().Println("cannot read the signature schemes of block", height, ":", err,
			"- cannot rewind, staying in sync mode")
		common.IsSyncing.Store(true)
		return resetRefused
	}
	// Stage 3E section 6: the target's schemes are installed below; this
	// liboqs must pass their known answers (memoised) before anything is
	// touched. A failure stops the node (oqs.StopForLibrary), as on the
	// install path - never a refused rewind, which would leave it on the
	// abandoned branch.
	// Ruling R16: with the schemes the chain retired by the target.
	katNames, err := blocks.KnownAnswerSchemesAsOf(height, enc1.SigName, enc2.SigName)
	if err != nil {
		logger.GetLogger().Println("cannot read the retired signature schemes as of block", height, ":", err,
			"- cannot rewind, staying in sync mode")
		common.IsSyncing.Store(true)
		return resetRefused
	}
	if err := blocks.EnsureSchemesKnownAnswers(katNames...); err != nil {
		return resetFatal
	}
	// Stage 2D: every refusal before anything is touched - the native
	// snapshots load and the EVM store reaches the target - was decided by
	// consistentRewindTarget for exactly this height, under the BlockMutex
	// held since (no persist point can have moved the store), and is not
	// walked again (M4).
	// H2: keep the blocks about to be removed (or extend a kept record down
	// to the new target) before anything is deleted. A fork rewind whose
	// record cannot be stored is refused here, with nothing touched yet: the
	// caller stays on its chain, marks nothing abandoned and charges nobody.
	if err := keepSuffixBeforeRewind(height, adopt); err != nil {
		// A fork past the kept record's old tip is already logged there, with
		// that tip. It is a refused rewind, not a storage fault.
		if !errors.Is(err, errForkBelowKeptTip) {
			logger.GetLogger().Println("LOCAL STORAGE FAULT: the fork rewind to", height, "is refused:", err)
		}
		return resetRefused
	}

	// From here on the state is touched: a failure is fatal (R1), the
	// checks above having said every load will succeed. The sequence stays
	// odd until this function returns, which is after the new height is
	// published. A fatal path that returns under a test hook ends it too;
	// a fatal stop of the process is a new sequence on the next start.
	common.BeginRewind()
	defer common.EndRewind()
	hb, err := blocks.LastHeightStoredInBlocks()
	if err != nil {
		blocks.StateFatal(fmt.Sprintf("FATAL: cannot find block tip for rewind to %d: %v", height, err) + blocks.StateFatalStep)
		return resetFatal
	}
	blocks.ApplyEncryptionConfigs(enc1, enc2)
	// The wallet follows the installed schemes, or the node keeps signing
	// with the abandoned branch's key (audit/2026-12-20/fork-vote.md). A
	// failure leaves the node following the chain without a key of that
	// scheme, as on the install path - never a failed rewind.
	if err := followWalletSchemes(enc1.SigName, enc2.SigName); err != nil {
		logger.GetLogger().Printf("WARNING: after the rewind to %d the wallet cannot sign under %s / %s: %v - "+
			"restore it from its recovery phrase or a wallet-file backup; until then this node's nonces do not count",
			height, enc1.SigName, enc2.SigName, err)
	}

	// Stage 2D (design sec. 6): no transaction journal is replayed; the EVM
	// store goes back through its undo records and must reproduce SC+height
	// over the native state just loaded.
	if err := targets.Rewind(height); err != nil {
		// The pre-rewind E comes from the error: after a failed commit
		// the store is broken and its Height() is not to be read (store
		// contract 1, final review m-4).
		from := "unknown"
		var re *blocks.StateRewindError
		if errors.As(err, &re) {
			from = fmt.Sprint(re.From)
		}
		blocks.StateFatal(fmt.Sprintf("FATAL: rewind of the state from E %s to %d failed after the native loads: %v", from, height, err) + blocks.StateFatalStep)
		return resetFatal
	}

	for i := hb; i > height; i-- {
		err := blocks.RemoveBlockFromDB(i)
		if err != nil {
			blocks.StateFatal(fmt.Sprintf("FATAL: cannot remove block %d during rewind to %d: %v", i, height, err) + blocks.StateFatalStep)
			return resetFatal
		}
	}
	// Undo public-key registrations above the rewind target in a single journal
	// sweep, instead of one RocksDB iterator per removed block (QWID-2026-07
	// annex; sync-perf optimization).
	top := max(hb, common.GetHeight())
	// A failed read of the key registry here comes after the native loads:
	// fatal, as every failure of a rewind past its checks (AUD5-3A-1).
	if err := blocks.UnregisterPubKeysAboveHeight(height, top); err != nil {
		blocks.StateFatal(fmt.Sprintf("FATAL: rewind to %d failed after the native loads: cannot undo the key registrations above it: %v", height, err) + blocks.StateFatalStep)
		return resetFatal
	}
	// The escrow and multisig pools come back to the target with the rest of
	// the state (F3-07). A failed undo leaves its journal entries for the
	// next start, which does them again (R2-SALE-02).
	if err := transactionsPool.UndoPendingPoolsAbove(height); err != nil {
		blocks.StateFatal(fmt.Sprintf("FATAL: rewind to %d failed after the native loads: cannot undo the pending-pool changes above it: %v", height, err) + blocks.StateFatalStep)
		return resetFatal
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
	// AUD-M10: the same for attestations and for the nonce replay records
	// (registered by the nonce service): a stale entry refused the new
	// branch's attestation and nonce of the same validator and height.
	DropAbandonedNonceRecords(height)

	// After the blocks above the target are gone, before the new height is
	// published. Nil in production.
	if rewindBeforeHeightPublish != nil {
		rewindBeforeHeightPublish()
	}
	common.SetHeight(height)
	if fault := blocks.GuardLocalFault(func() {
		transactionsPool.PoolsTx.PruneDeadReveals(height, common.MaxProtectedReveals)
	}); fault != nil {
		logger.GetLogger().Printf("recovery pool cleanup after rewind to %d: %v", height, fault)
	}
	logger.GetLogger().Println("reset to ", height, " is successful")
	return resetDone
}

// rewindBeforeHeightPublish, nil in production, runs after the blocks above
// the target are removed and before the new height is published.
var rewindBeforeHeightPublish func()

// SetRewindBeforeHeightPublishForTest sets rewindBeforeHeightPublish.
func SetRewindBeforeHeightPublishForTest(f func()) {
	rewindBeforeHeightPublish = f
}

// followWalletSchemes makes the active wallet sign under a rewind target's
// schemes (blocks.FollowSchemesInActiveWallet); a variable only so a test can
// watch the call.
var followWalletSchemes = blocks.FollowSchemesInActiveWallet
