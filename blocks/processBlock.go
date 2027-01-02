package blocks

import (
	"bytes"
	"errors"
	"fmt"
	"math"

	"runtime"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/wallet"
)

// validateBlockTimestamp applies the timestamp rules from block 1 (stage 3E
// section 4.1, Q13): block 1 used to be exempt, so a block 1 stamped in the
// future could hold block 2 back. Block 1's lower bound is the genesis
// timestamp (the config's date).
func validateBlockTimestamp(newBlock Block, lastBlock Block, shouldCheck bool) error {

	if newBlock.GetHeader().Height < 1 {
		return nil
	}
	blockTime := newBlock.GetBlockTimeStamp()
	lastTime := lastBlock.GetBlockTimeStamp()
	currTime := common.GetCurrentTimeStampInSecond()

	// 1. Must increase
	if blockTime <= lastTime {
		return fmt.Errorf("timestamp must increase")
	}

	// 2. Not too far in the future, on EVERY path. The sync path used to skip
	// this and accept blocks up to MaxBlockTimeInterval ahead of the clock; a
	// later timestamp lowers the difficulty, so a syncing node could be fed a
	// chain built faster than the real one (audit 2026-11-12). A historical
	// block is in the past and always passes.
	_ = shouldCheck
	if blockTime > currTime+common.MaxBlockForwardInTime {
		return fmt.Errorf("timestamp too far in future")
	}

	// 3. Reasonable progression. A large gap to the parent is only suspicious when
	// the block also claims a time the wall clock has not reached yet. After a chain
	// halt (node restart, network outage) longer than MaxBlockTimeInterval every
	// honest candidate is necessarily stamped more than that far after its parent —
	// producers stamp the current time — so bounding the gap on its own bricks the
	// chain permanently: no successor block could ever be valid again. Comparing
	// against currTime here also gives the sync path a future-timestamp bound, which
	// rule 2 skips. No block already in the chain can trip this, since they all
	// passed the old gap-only rule.
	maxTime := lastTime + common.MaxBlockTimeInterval
	if blockTime > maxTime && blockTime > currTime+common.MaxBlockForwardInTime {
		return fmt.Errorf("timestamp progression too large")
	}

	return nil
}

// VerifyStakeDependent runs the block checks that depend on the staking snapshot
// — the top-128 producer eligibility, the price oracle 2/3-stake threshold, the
// RANDAO reveal (S4-06) and the signature-scheme vote (S4-05) — and the final
// authentication of the embedded oracle proofs and attestations against the
// parent's key registry (audit 2026-12-04 H1). It must be called at
// block-application time, when the in-memory staking state and key registry
// reflect height-1 (the block's parent). Running these inside CheckBaseBlock
// was wrong for batched sync, where every batched block was verified against
// the same start-of-batch snapshot and registry instead of its own parent's.
//
// It reads the staking state through one view of the live state
// (account.LiveView) and judges the attestations first (BindAttestations:
// authentication, A4 and the settlement); block application builds the
// view itself, binds the attestations before its mutation mark (stage 3E
// section 1.5) and calls verifyStakeDependentOn.
func VerifyStakeDependent(newBlock, lastBlock Block) error {
	view := account.LiveView(newBlock.GetHeader().Height)
	if _, err := BindAttestations(view, newBlock, lastBlock); err != nil {
		return err
	}
	return verifyStakeDependentOn(newBlock, lastBlock, view)
}

// verifyStakeDependentOn is VerifyStakeDependent on view, the parent's staking
// state for this block's height (stage 3E section 2: one view per block).
func verifyStakeDependentOn(newBlock, lastBlock Block, view *account.DelegatedView) error {
	blockHeight := newBlock.GetHeader().Height
	if view == nil || view.Height() != blockHeight {
		return fmt.Errorf("%w: the staking view is for height %d, the block is at %d", ErrLocalStorage, view.Height(), blockHeight)
	}
	// H1: CheckBaseBlock's run of these, in the first pass of batched sync,
	// saw the registry from before the batch - a key that an earlier block of
	// the batch superseded or voided still verified, and a spare it registered
	// did not yet require a second signature (ProofCounts). Here the parent's
	// registrations (ProcessBlockPubKey) and scheme breaks
	// (applyRecoveryMaintenance) are applied and every ancestor is stored
	// (sigNamesAtProofHeight), as on a live node.
	asOf := lastBlock.GetHeader().Height
	if err := AuthenticateOracleProofs(newBlock, lastBlock, asOf); err != nil {
		return fmt.Errorf("oracle proof authentication fails: %w", err)
	}
	// GENESIS-03: every proof names this block's ancestry, read from the
	// stored chain (every ancestor is stored here). Attestations are bound to
	// the parent already (freshNonceAccountOf), and judged - authentication,
	// A4, the settlement - by BindAttestations before this runs.
	if err := verifyProofAncestry(newBlock, lastBlock); err != nil {
		return fmt.Errorf("oracle proof authentication fails: %w", err)
	}
	if blockHeight > 0 {
		if err := producerEligibilityRefusal(newBlock, view); err != nil {
			return err
		}
	}
	if err := AuthorizeOracleProofSigners(view, newBlock.BaseBlock.OracleProofs); err != nil {
		return fmt.Errorf("oracle proof authorization fails: %w", err)
	}
	if err := verifyEncryptionVotesOn(view, newBlock, lastBlock); err != nil {
		return fmt.Errorf("scheme vote fails: %w", err)
	}
	totalStaked := view.EligibleStake()
	// S4-06: a price that cannot be established carries the parent's forward;
	// from oracles.NoPriceFrom on there is none (oracles.BlockPrice).
	if !oracles.VerifyPriceOracle(blockHeight, totalStaked, newBlock.BaseBlock.PriceOracle, newBlock.BaseBlock.PriceOracleData, lastBlock.BaseBlock.PriceOracle) {
		return fmt.Errorf("price oracle check fails")
	}
	// RAND comes from RANDAO (S4-06): the reveal must open the operator's
	// commitment held in the parent state.
	if err := verifyRandaoReveal(newBlock); err != nil {
		return fmt.Errorf("rand oracle check fails: %w", err)
	}
	return nil
}

// checkBlockProducer runs, against the parent's state, the stake-dependent
// checks (VerifyStakeDependent) and the producer's operator check that both
// apply paths make: the delegated account holds the node minimum and the
// header's operator is its operator for this block (account.OperatorAt;
// none is never a producer). view is the parent's staking state for this
// block's height.
func checkBlockProducer(newBlock, lastBlock Block, view *account.DelegatedView) error {
	if err := verifyStakeDependentOn(newBlock, lastBlock, view); err != nil {
		return err
	}
	return producerOperatorRefusal(newBlock)
}

// producerEligibilityRefusal is VerifyStakeDependent's producer rule, read
// from view, the current staking state (the parent's) for this block's
// height: the header's operator operates an eligible top-128 delegated
// account for this block (stage 2C: account.OperatorAt) and the account's
// stake has matured (ProducerStakeMatured's rule, view.Matured).
func producerEligibilityRefusal(newBlock Block, view *account.DelegatedView) error {
	head := newBlock.GetHeader()
	id := mustDelegatedAccountID(head.DelegatedAccount)
	if !view.IsTop128StakingNode(id, head.OperatorAccount) {
		return fmt.Errorf("block producer is not an eligible top-128 staking node")
	}
	if view.Matured(id) < common.MinStakingForNode {
		return fmt.Errorf("%w: the producer's delegated account needs the node minimum staked for %d blocks",
			ErrStakeNotMatured, common.MinNumberOfBlocksInStake)
	}
	return nil
}

// producerOperatorRefusal is checkBlockProducer's operator rule, read from
// the current staking state (the parent's): a valid delegated account
// holding the node minimum, whose operator for this block is the header's
// (none is never a producer).
func producerOperatorRefusal(newBlock Block) error {
	n, err := account.IntDelegatedAccountFromAddress(newBlock.GetHeader().DelegatedAccount)
	if err != nil || n < 1 || n > 255 {
		return fmt.Errorf("wrong delegated account")
	}
	opAccBlockAddr := newBlock.GetHeader().OperatorAccount
	sumStaked := account.GetDelegated(n).Total
	operator := account.OperatorAt(n, newBlock.GetHeader().Height).ByteValue
	if sumStaked < common.MinStakingForNode || operator == ([common.AddressLength]byte{}) || operator != opAccBlockAddr.ByteValue {
		return fmt.Errorf("not enough staked coins to be a node or not valid operational account %v %v %x %x",
			sumStaked, common.MinStakingForNode, operator[:5], opAccBlockAddr.GetBytes()[:5])
	}
	return nil
}

// LiveProducerRefusal judges, before a live block is applied, the facts of
// its producer that block application judges (design section 5, AUD5-3A-6,
// COORD-02), in this order: the header signature verifies as of the parent
// (verifyBlockHeaderSignature, application's first check), the delegated
// account is valid and its operator for this block is the header's
// (producerOperatorRefusal, checkBlockProducer's rule), and the producer is
// eligible for its delegated account at this height with matured stake
// (producerEligibilityRefusal, VerifyStakeDependent's rule), and then the
// exact lottery: the block's attestation settlement on the same view
// (SettleAttestations - CheckBaseBlock authenticated the signatures on this
// parent) and CheckLotteryWeighted with its q (stage 3E section 1.5). The
// lottery does not name the operator and the
// header is verified against the key of the operator it names, so without
// the producer rules any registered key could sign a lottery-valid block.
//
// It must run on the live state of lastBlock - the node's tip, which the
// live path checks - so its verdict is application's: a block refused here
// is one application refuses, never the reverse. Nothing else of
// VerifyStakeDependent runs here (ruling R5). A failed read of the key
// registry raises the local-fault panic; the caller runs it under
// GuardLocalFault. A parent whose scheme configuration cannot be read is
// this node's state, not the block's: that error wraps ErrLocalStorage.
//
// The header signature is checked FIRST and its failure wraps
// ErrLiveHeaderSignature: it is judged against the key registry as of the
// parent, not against staking state, so the caller charges it without a
// state-root comparison (ruling R16). The producer rules come after it; their
// refusals read our staking state.
//
// It is LiveProducerFacts followed by LiveLotteryRefusal on the facts' view.
// The live handler runs the two apart, the facts before CheckBaseBlock and
// the lottery after it (R4-CONSENSUS-04): a key that operates nothing then
// never makes the node authenticate a block's proofs and attestations.
func LiveProducerRefusal(newBlock *Block, lastBlock Block) error {
	view, err := LiveProducerFacts(newBlock, lastBlock)
	if err != nil {
		return err
	}
	return LiveLotteryRefusal(view, newBlock, lastBlock)
}

// LiveProducerFacts is LiveProducerRefusal's first part: the tip's scheme
// configuration, the header signature, producerOperatorRefusal and
// producerEligibilityRefusal - no proof, attestation or body is read, so it
// may run before CheckBaseBlock. It returns the staking view the lottery is
// settled on.
func LiveProducerFacts(newBlock *Block, lastBlock Block) (*account.DelegatedView, error) {
	if _, _, _, _, err := lastBlock.GetSigNames(); err != nil {
		return nil, fmt.Errorf("%w: the tip's scheme configuration: %w", ErrLocalStorage, err)
	}
	if err := verifyBlockHeaderSignature(newBlock, lastBlock); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrLiveHeaderSignature, err)
	}
	// The operator rule first: producerEligibilityRefusal relies on the
	// delegated id it validates (mustDelegatedAccountID).
	if err := producerOperatorRefusal(*newBlock); err != nil {
		return nil, err
	}
	view := account.LiveView(newBlock.GetHeader().Height)
	if err := producerEligibilityRefusal(*newBlock, view); err != nil {
		return nil, err
	}
	return view, nil
}

// LiveLotteryRefusal is LiveProducerRefusal's second part, the exact lottery
// on view (LiveProducerFacts'): SettleAttestations trusts the attestation
// signatures, so on the live path it runs after CheckBaseBlock authenticated
// them on this parent.
func LiveLotteryRefusal(view *account.DelegatedView, newBlock *Block, lastBlock Block) error {
	settlement, err := SettleAttestations(view, *newBlock, lastBlock)
	if err != nil {
		return err
	}
	return CheckLotteryWeighted(*newBlock, lastBlock, settlement.Q)
}

// ErrLiveHeaderSignature marks LiveProducerRefusal's refusal of a header
// signature that does not verify as of the parent.
var ErrLiveHeaderSignature = errors.New("live block header signature")

// validateBlockTxHashes rejects a transaction-hash list that repeats a hash or
// exceeds the per-block maximum.
//
// Honest producers cannot emit either (the pool is hash-keyed and capped), but
// nothing on the validator side used to reject a received block that repeated a
// hash: the merkle root recomputed over the duplicated list matched the
// attacker's own header root, and each occurrence loaded from the pool DB and
// applied again, so a producer could include any victim's transfer N times and
// every validator executed it N times (QWID-2026-35). The count cap likewise
// bound only the producer's own selection, never a received block.
// ValidateBlockTxHashes is the transaction-list rule of CheckBaseBlock - at
// most MaxTransactionsPerBlock hashes, none twice - for callers that judge a
// header before its block can be verified (the sync body requests).
func ValidateBlockTxHashes(txs []common.Hash) error { return validateBlockTxHashes(txs) }

func validateBlockTxHashes(txs []common.Hash) error {
	if len(txs) > int(common.MaxTransactionsPerBlock) {
		return fmt.Errorf("block has %d transactions, above the maximum %d", len(txs), common.MaxTransactionsPerBlock)
	}
	seen := make(map[[common.HashLength]byte]struct{}, len(txs))
	for _, h := range txs {
		var k [common.HashLength]byte
		copy(k[:], h.GetBytes())
		if _, dup := seen[k]; dup {
			return fmt.Errorf("block includes transaction %x more than once", h.GetBytes()[:8])
		}
		seen[k] = struct{}{}
	}
	return nil
}

// CheckBaseBlock checks newBlock on lastBlock before any state changes and
// returns its transaction merkle tree. A failed read of this node's storage
// during the check - the key registry's StorageError panic - is returned
// wrapped in ErrLocalStorage, with no tree (AUD5-3A-2): no verdict on the
// block, nothing to charge. The difficulty's anchor is read from our stored
// chain (StoredTimes): lastBlock must be our stored block at its height,
// else the block is refused (ErrAnchorUnavailable) - a block on another
// chain is judged with CheckBaseBlockWith and that chain's times.
func CheckBaseBlock(newBlock Block, lastBlock Block, forceShouldCheck bool) (tree *transactionsPool.MerkleTree, err error) {
	return CheckBaseBlockWith(newBlock, lastBlock, forceShouldCheck, StoredTimes(lastBlock))
}

// CheckBaseBlockWith is CheckBaseBlock with the difficulty's anchor read
// from times (stage 3E section 4.2): a sync batch's block k+1 is judged
// before block k is stored, with ChainTimes over the batch's earlier blocks
// above StoredTimes of our tip. An ErrAnchorUnavailable from times refuses
// the block; an error wrapping ErrLocalStorage is a local fault.
func CheckBaseBlockWith(newBlock Block, lastBlock Block, forceShouldCheck bool, times TimeSource) (tree *transactionsPool.MerkleTree, err error) {
	var built *transactionsPool.MerkleTree
	if gerr := GuardLocalFault(func() {
		tree, err = checkBaseBlock(newBlock, lastBlock, forceShouldCheck, times, &built)
	}); gerr != nil {
		if built != nil {
			built.Destroy()
		}
		return nil, fmt.Errorf("%w: CheckBaseBlock at height %d", gerr, newBlock.GetHeader().Height)
	}
	return tree, err
}

// checkBaseBlock is CheckBaseBlock without the guard; built receives the
// merkle tree as soon as it exists, so the guard can release it.
func checkBaseBlock(newBlock Block, lastBlock Block, forceShouldCheck bool, times TimeSource, built **transactionsPool.MerkleTree) (*transactionsPool.MerkleTree, error) {
	blockHeight := newBlock.GetHeader().Height
	if newBlock.GetBlockSupply() > common.MaxTotalSupply {
		return nil, fmt.Errorf("supply is too high")
	}
	// S3-07: reject an out-of-range reward percentage here, before any
	// transaction of the block is applied.
	if rp := newBlock.GetRewardPercentage(); rp < 0 || rp > 500 {
		return nil, fmt.Errorf("reward percentage %d outside 0..500", rp)
	}
	// Reject repeated or over-count transaction hashes before any per-tx work
	// (QWID-2026-35); this runs on the sync path too since CheckBaseBlock does.
	if err := validateBlockTxHashes(newBlock.TransactionsHashes); err != nil {
		return nil, err
	}

	if newBlock.GetHeader().Height > 0 && !bytes.Equal(lastBlock.BlockHash.GetBytes(), newBlock.GetHeader().PreviousHash.GetBytes()) {
		logger.GetLogger().Println("lastBlock.BlockHash", lastBlock.BlockHash.GetHex(), newBlock.GetHeader().PreviousHash.GetHex())
		return nil, fmt.Errorf("last block hash not match to one stored in new block")
	}
	// The declared difficulty is the one the controller derives from the
	// parent and one ancestor timestamp (stage 3E section 4) - judged before
	// the lottery, which runs at it. Without this a producer could declare
	// an arbitrarily low difficulty (consensus). Genesis has no parent to
	// derive one from (InitGenesis checks it against itself).
	if blockHeight > 0 {
		if err := checkDeclaredDifficulty(newBlock, lastBlock, times); err != nil {
			return nil, err
		}
	}
	// The block nonce wins the lottery (F-CONS-01) - the precheck, with the
	// largest bonus the block could have (stage 3E section 1.5); block
	// application judges it with the block's settlement.
	if err := CheckLottery(newBlock, lastBlock); err != nil {
		return nil, err
	}
	hash, err := newBlock.CalcBlockHash()
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(hash.GetBytes(), newBlock.BlockHash.GetBytes()) {
		return nil, fmt.Errorf("wrong hash of block")
	}
	// S3-03: proof-of-synergy above is judged on BlockHeaderHash, so it must be
	// the header's real hash - a free field let a producer win every lottery.
	header := newBlock.GetHeader()
	headerHash, err := header.CalcHash()
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(headerHash.GetBytes(), newBlock.BaseBlock.BlockHeaderHash.GetBytes()) {
		return nil, fmt.Errorf("block header hash does not match the header")
	}
	// S3-04: the signed header commits to the body; an edited body is invalid.
	bodyHash, err := newBlock.BaseBlock.CalcBodyHash()
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(bodyHash.GetBytes(), newBlock.GetHeader().BodyHash.GetBytes()) {
		return nil, fmt.Errorf("block body does not match the signed body hash")
	}
	// S4-06: RAND is the RANDAO mix of this block, built on the parent's.
	if err := verifyRandaoStateless(newBlock, lastBlock); err != nil {
		return nil, err
	}
	rootMerkleTrie := newBlock.GetHeader().RootMerkleTree
	txs := newBlock.TransactionsHashes
	// Clean capacity, not length: make([][]byte, len(txs)) prepended len(txs)
	// nil leaves before the real hashes, so every tree committed to n nils + n
	// hashes. Producer and validator shared the bug so roots agreed, but any
	// correct future caller would diverge — a consensus trap (QWID-2026-23).
	// Genesis already builds cleanly; this brings block validation in line.
	txsBytes := make([][]byte, 0, len(txs))
	for _, tx := range txs {
		hash := tx.GetBytes()
		txsBytes = append(txsBytes, hash)
	}
	merkleTrie, err := transactionsPool.BuildMerkleTree(blockHeight, txsBytes, transactionsPool.GlobalMerkleTree.DB)
	*built = merkleTrie
	if err != nil {
		return nil, err
	}
	if newBlock.GetHeader().Height > 0 && !bytes.Equal(merkleTrie.GetRootHash(), rootMerkleTrie.GetBytes()) {
		return nil, fmt.Errorf("root merkleTrie hash check fails")
	}
	// NOTE: the oracle 2/3-stake thresholds and the top-128 producer check depend
	// on the staking snapshot and are enforced in VerifyStakeDependent at block-
	// application time (see its doc comment). The proof authentication below
	// is a precheck: VerifyStakeDependent repeats it against the parent's key
	// registry, which in batched sync exists only once the earlier blocks of
	// the batch are applied (audit 2026-12-04 H1). Standalone callers keep the
	// full check here.
	// Bind the embedded oracle values to signed nonce transactions: every price
	// and rand entry must be backed by a signature-verified, fresh proof so a
	// producer cannot fabricate values attributed to other validators.
	if err := AuthenticateOracleProofs(newBlock, lastBlock, lastBlock.GetHeader().Height); err != nil {
		return nil, fmt.Errorf("oracle proof authentication fails: %w", err)
	}
	// GENESIS-03 precheck: a proof naming a block of a sync batch not stored
	// yet is skipped (VerifyStakeDependent decides it); found and different is
	// refused.
	if err := precheckProofAncestry(newBlock, lastBlock); err != nil {
		return nil, fmt.Errorf("oracle proof authentication fails: %w", err)
	}
	// Attestations (stage 3E section 1): every one valid, or the block is
	// not - a precheck; block application binds them (BindAttestations).
	if err := AuthenticateAttestations(newBlock, lastBlock, lastBlock.GetHeader().Height); err != nil {
		return nil, fmt.Errorf("attestation authentication fails: %w", err)
	}
	if len(newBlock.BaseBlock.BaseHeader.Encryption1[:]) == 0 || len(newBlock.BaseBlock.BaseHeader.Encryption2[:]) == 0 {
		return nil, fmt.Errorf("encryption opt data should be always present in block")
	}
	err = validateBlockTimestamp(newBlock, lastBlock, forceShouldCheck)
	if err != nil {
		return nil, err
	}
	// Signature-scheme changes are judged against the PARENT block's config,
	// on every path (S3-06): neither the node's own config nor IsSyncing - which
	// a peer can force - decides whether a block may change the scheme. The
	// stake vote is counted in VerifyStakeDependent (S4-05).
	// A block changes at most one slot (KEYS-13, checkEncryptionSlotChanges).
	changed, err := checkEncryptionSlotChanges(newBlock, lastBlock)
	if err != nil {
		return nil, err
	}
	for i, primary := range []bool{true, false} {
		if !changed[i] {
			continue
		}
		slot := newBlock.BaseBlock.BaseHeader.Encryption1
		if !primary {
			slot = newBlock.BaseBlock.BaseHeader.Encryption2
		}
		// A precheck: VerifyEncryptionVotes repeats it against the registry
		// after the parent's registrations and breaks (batched sync).
		if err := checkPauseLeavesRegisteredKey(newBlock, lastBlock, slot, primary); err != nil {
			return nil, err
		}
	}
	return merkleTrie, nil
}

// checkPauseLeavesRegisteredKey: pausing one slot's scheme makes the other
// slot's scheme the active one. Refuse it unless this block's operator already
// has a registered key for that scheme - otherwise every following block owes
// a signature no node can verify while the paused scheme's signatures are
// rejected too, a permanent deadlock in which the new key can never even be
// registered (incident 2026-09-08). Register the spare while the current
// scheme is live, then pause.
//
// Un-pausing is the mirror image: the un-paused scheme becomes the active one,
// so this block's operator must already hold a key of it (and two thirds of
// the stake must, checkUnpauseKeyQuorum).
//
// Replacing the spare breaks slot 2 (KEYS-13): every primary key vouched for
// by a spare signature within a maturity period is voided by it. The live
// primary signs the next blocks, so this block's operator must hold a key of
// it that the replacement does not void (and two thirds of the stake must,
// checkSpareReplacementKeyQuorum).
func checkPauseLeavesRegisteredKey(newBlock, lastBlock Block, slot []byte, primary bool) error {
	next, err := oqs.FromBytesToEncryptionConfig(slot)
	if err != nil {
		return err
	}
	cur, err := parentSlotConfig(lastBlock, primary)
	if err != nil {
		return err
	}
	op := newBlock.GetHeader().OperatorAccount
	parentHeight, height := lastBlock.GetHeader().Height, newBlock.GetHeader().Height
	if isUnpause(cur, next) {
		// The un-paused scheme signs this producer's next blocks.
		// A failed read of the registry is a local fault (AUD5-3A-2).
		_, kerr := pubkeys.LoadPubKeyOfSchemeAsOf(op, next.SigName, parentHeight)
		transactionsDefinition.RaiseRegistryFault(kerr)
		if kerr != nil {
			return fmt.Errorf("refusing to un-pause %q: operator %s has no registered key of it - register it first, then un-pause",
				next.SigName, op.GetHex())
		}
		return nil
	}
	if isSpareReplacement(cur, next, primary) {
		live, err := parentSlotConfig(lastBlock, true)
		if err != nil {
			return err
		}
		has, kerr := pubkeys.HasKeySurvivingBreakAt(op, live.SigName, parentHeight, height, pubkeys.Slot2)
		transactionsDefinition.RaiseRegistryFault(kerr)
		if kerr != nil || !has {
			return fmt.Errorf("refusing to replace the spare %q: operator %s has no key of the live primary %q that outlives the replacement - "+
				"a primary key registered with a spare signature within the last %d blocks is voided by it",
				cur.SigName, op.GetHex(), live.SigName, common.RecoveryCommitMaturityBlocks)
		}
		return nil
	}
	if !(next.IsPaused && !cur.IsPaused && next.SigName == cur.SigName) {
		return nil
	}
	becomesActive, err := parentSlotConfig(lastBlock, !primary)
	if err != nil {
		return err
	}
	// Read as of the parent, like every consensus rule (P-07), and count only
	// a key this very pause does not void (P-01, KEYS-13): a spare vouched for
	// by the scheme being paused less than a maturity period ago is gone after
	// this block.
	has, kerr := pubkeys.HasKeySurvivingBreakAt(op, becomesActive.SigName, parentHeight, height, slotChangeBreaks(cur, next, primary))
	transactionsDefinition.RaiseRegistryFault(kerr)
	if kerr != nil || !has {
		return fmt.Errorf("refusing to pause %q: operator %s has no key of %q, the scheme that becomes active, that outlives the pause - "+
			"a spare registered with a signature of the paused scheme within the last %d blocks is voided by it; commit to the spare when opening the account, or register it earlier",
			cur.SigName, op.GetHex(), becomesActive.SigName, common.RecoveryCommitMaturityBlocks)
	}
	return nil
}

// checkOneRevealPerIdentity refuses a block carrying more than one reveal
// (commitment or address) of the same identity (P-06). Each is verified
// against the parent state, where they all open the same commitment; only the
// first can apply, and the others used to fail in the apply pass, after
// ProcessBlockPubKey had registered the block's keys. Honest producers never
// build such a block (FilterUnbuildableTransactions).
//
// It also refuses, walking the block in order, an address reveal whose sender
// sent a commitment registration (an opening) earlier in the block (stage 3E,
// KEYS-08 residual): the reveal is verified against the parent, where the
// account is unopened, but applied after the opening it finds the account
// opened and fails - a block the check accepted. The other order, reveal
// first, applies and stays valid.
func checkOneRevealPerIdentity(txs []transactionsDefinition.Transaction) error {
	seen := map[[common.AddressLength]byte]bool{}
	registrants := map[[common.AddressLength]byte]bool{}
	for _, tx := range txs {
		if tx.IsCommitmentRegistration() {
			registrants[tx.GetSenderAddress().ByteValue] = true
			continue
		}
		if !tx.IsRecoveryReveal() {
			continue
		}
		s := tx.GetSenderAddress()
		if tx.IsAddressReveal() && registrants[s.ByteValue] {
			return refusedTx(tx.Hash.GetBytes(), false, fmt.Errorf("address reveal of %s after its commitment registration in the same block", s.GetHex()))
		}
		if seen[s.ByteValue] {
			return refusedTx(tx.Hash.GetBytes(), false, fmt.Errorf("block carries more than one recovery reveal of %s", s.GetHex()))
		}
		seen[s.ByteValue] = true
	}
	return nil
}

// TransactionHeightInWindow reports whether a transaction stamped txHeight may
// be included in a block at blockHeight (S4-01): not above the block, and at
// most MaxTransactionAgeBlocks below it.
func TransactionHeightInWindow(txHeight, blockHeight int64) bool {
	return txHeight <= blockHeight && blockHeight-txHeight <= common.MaxTransactionAgeBlocks
}

func mustDelegatedAccountID(address common.Address) int {
	id, err := account.IntDelegatedAccountFromAddress(address)
	if err != nil {
		return -1
	}
	return id
}

func IsAllTransactions(block Block) [][]byte {
	hashes := [][]byte{}
	for _, tx := range block.TransactionsHashes {
		if hash := tx.GetBytes(); !txBodyHeld(hash) {
			hashes = append(hashes, hash)
		}
	}
	return hashes
}

// AnyTransactionMissing reports whether a body the block lists is not held
// here, stopping at the first: for a header whose bodies this node will not
// fetch, which needs only that answer (R2-NETWORK-04).
func AnyTransactionMissing(block Block) bool {
	for _, tx := range block.TransactionsHashes {
		if !txBodyHeld(tx.GetBytes()) {
			return true
		}
	}
	return false
}

// txBodyHeld: the body is in a memory pool, the pool database or confirmed.
func txBodyHeld(hash []byte) bool {
	return transactionsPool.PoolsTx.HasTransaction(hash) ||
		transactionsPool.PoolTxEscrow.HasTransaction(hash) ||
		transactionsPool.PoolTxMultiSign.HasTransaction(hash) ||
		transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], hash) ||
		transactionsDefinition.CheckFromDBPoolTx(common.TransactionDBPrefix[:], hash)
}

// findTxInMemoryPools looks a transaction up in the three in-memory pools —
// the sources IsAllTransactions counts as "present" that the DB-only recovery
// in CheckBlockTransfers could not reach (sync stall, incident 2026-09-08).
func findTxInMemoryPools(hash []byte) (transactionsDefinition.Transaction, bool) {
	if tx, ok := transactionsPool.PoolsTx.GetTransactionByHash(hash); ok {
		return tx, true
	}
	if tx, ok := transactionsPool.PoolTxEscrow.GetTransactionByHash(hash); ok {
		return tx, true
	}
	if tx, ok := transactionsPool.PoolTxMultiSign.GetTransactionByHash(hash); ok {
		return tx, true
	}
	return transactionsDefinition.Transaction{}, false
}

// recoverBodyHookForTest, if set, is called by recoverBodyUnderStripe right
// after it stored the recovered body in D0, under the hash's body stripe.
var recoverBodyHookForTest func(hash []byte)

// recoverBodyUnderStripe is phase 1's recovery of a body D0 does not hold
// (CheckBlockTransfers): the confirmed DB, else the bad-transaction DB
// (never for a provisional hash) or the in-memory pools, a recovered body
// verified against the parent; the body is then written back to D0. It runs
// under the hash's body stripe (AUD5-3B-9, design section 5 item 2; order
// BlockMutex -> body stripe -> tp.rwmutex, the caller holding BlockMutex),
// and the D0 write ends the hash's provisional mark as StoreVerifiedBody
// does: a provisional store racing it finds the validated copy and stores
// nothing, and a later DropProvisionalBody cannot delete it. The verdicts and
// errors are the ones the inline code gave.
//
// The caller's LoadBody read D0 outside the stripe, so a body may have been
// stored since (a provisional sync body, a verified copy): D0 is read again
// under the stripe first, and a body found there is used exactly as the
// normal path uses it - with its provisional state - instead of being
// deleted by the recovery's first step (final review m4).
func recoverBodyUnderStripe(hash []byte, i int, lastBlock Block, tree *transactionsPool.MerkleTree) (transactionsDefinition.Transaction, bool, error) {
	var poolTx transactionsDefinition.Transaction
	isProvisional := false
	err := transactionsPool.PoolsTx.WithBodyStripe(hash, func() error {
		var err error
		if poolTx, err = transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], hash); err == nil {
			isProvisional = transactionsPool.PoolsTx.IsProvisional(hash)
			return nil
		}
		transactionsDefinition.RemoveTransactionFromDBbyHash(common.TransactionPoolHashesDBPrefix[:], hash)
		poolTx, err = transactionsDefinition.LoadFromDBPoolTx(common.TransactionDBPrefix[:], hash)
		if err != nil {
			// Try to recover from bad transaction DB during sync - never
			// for a provisional hash (AUD5-3A-7): its body was dropped
			// for a bad signature and is being fetched again; a
			// bad-transaction DB copy is not the genuine one either.
			if !transactionsPool.PoolsTx.IsProvisional(hash) {
				poolTx, err = transactionsDefinition.LoadFromDBPoolTx(common.BadTransactionDBPrefix[:], hash)
			}
			if err != nil {
				// Last resort: the in-memory pools. A transaction can sit
				// there without a loadable pool-DB entry (e.g. escrow/
				// multisig pools persist under their own prefixes), and
				// IsAllTransactions counts those as PRESENT — so no
				// missing-tx request ever fired while this loop failed
				// forever with "NOT FOUND in any DB" (sync stall,
				// incident 2026-09-08).
				if memTx, ok := findTxInMemoryPools(hash); ok {
					poolTx = memTx
				} else {
					logger.GetLogger().Printf("  tx[%d] %x NOT FOUND in any DB", i, hash[:8])
					return err
				}
			}
			// Validate the recovered bad transaction against the scheme
			// config and key registry in force for THIS block - the
			// parent's (S3-06). This used to run under the node's current
			// config and registry, which differ from the block's while
			// syncing, so it was skipped then (incident 2026-09-08); since
			// IsSyncing can be forced by a peer (S2-03), that also let a
			// live node apply an unverified body.
			if !verifyAgainstParent(&poolTx, lastBlock) {
				logger.GetLogger().Printf("  tx[%d] %x from badTx FAILED validation", i, hash[:8])
				return txSignatureFailure{
					msg: fmt.Sprintf("bad transaction failed validation: %x", hash[:8]),
					sig: &TxSignatureError{Height: lastBlock.GetHeader().Height, Hashes: [][]byte{append([]byte(nil), hash...)}},
				}
			}
			// Store to confirmed DB so re-adding to pool DB below succeeds
			err = poolTx.StoreToDBPoolTx(common.TransactionDBPrefix[:])
			if err != nil {
				return err
			}
		} else {
			// TX was found in confirmed DB — check if it is already in a Merkle tree.
			// If so, return the error immediately WITHOUT re-adding to pool DB.
			// Re-adding first (old behaviour) left a stale pool DB entry that caused
			// every subsequent block containing the same tx to also fail.
			if checkErr := checkUnincluded(hash, tree); checkErr != nil {
				return checkErr
			}
		}
		err = poolTx.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:])
		if err != nil {
			return err
		}
		if recoverBodyHookForTest != nil {
			recoverBodyHookForTest(hash)
		}
		transactionsPool.PoolsTx.EndProvisionalLocked(hash)
		return nil
	})
	return poolTx, isProvisional, err
}

// checkUnincluded classifies an unreadable inclusion index as a local fault.
func checkUnincluded(hash []byte, tree *transactionsPool.MerkleTree) error {
	err := transactionsPool.CheckTransactionInDBAndInMarkleTrie(hash, tree)
	var fault common.StorageError
	if errors.As(err, &fault) {
		return fmt.Errorf("%w: %w", ErrLocalStorage, err)
	}
	return err
}

// CheckBlockTransfers checks the block's transactions against the parent's
// state. A failed read of this node's storage during the check - the key
// registry's StorageError panic included - is returned wrapped in
// ErrLocalStorage (AUD5-3A-2): no verdict on the block, nothing to charge.
// s is the block's attestation settlement (BindAttestations, or the
// producer's CandidateSettlement): the supply rule is supply(lastBlock) +
// s.Minted == supply(block), and reward is s.Minted.
func CheckBlockTransfers(block Block, lastBlock Block, tree *transactionsPool.MerkleTree, onlyCheck bool, s AttestationSettlement) (reward int64, fee int64, err error) {
	if gerr := GuardLocalFault(func() {
		reward, fee, err = checkBlockTransfers(block, lastBlock, tree, onlyCheck, s)
	}); gerr != nil {
		return 0, 0, fmt.Errorf("%w: CheckBlockTransfers at height %d", gerr, block.GetHeader().Height)
	}
	return reward, fee, err
}

// checkBlockTransfers is judgeBlockTransfers with the bad transactions it
// found taken out of the pools and ban-counted (RemoveBadTransactionByHash)
// once it ends - unless it ends on a local fault (ErrLocalStorage, or the
// StorageError panic, which skips this): a verdict on one transaction stands
// only if the block was judged to the end. Before (AUD5-3A-3), a transaction
// marked bad on successful reads stayed marked when a later read of the same
// loop failed and the block became a local fault. A PROVISIONAL sync body
// whose signature failed (AUD5-3A-7) is only deleted from D0
// (transactionsPool.DropProvisionalBody): no bad-transaction DB copy, no ban
// count - the hash is a genuine transaction's, its supplier's signature was
// bad.
func checkBlockTransfers(block Block, lastBlock Block, tree *transactionsPool.MerkleTree, onlyCheck bool, s AttestationSettlement) (int64, int64, error) {
	var bad, dropProvisional [][]byte
	reward, fee, err := judgeBlockTransfers(block, lastBlock, tree, onlyCheck, s, &bad, &dropProvisional)
	if errors.Is(err, ErrLocalStorage) {
		return reward, fee, err
	}
	for _, hash := range bad {
		transactionsPool.RemoveBadTransactionByHash(hash, block.GetHeader().Height, tree)
	}
	for _, hash := range dropProvisional {
		transactionsPool.DropProvisionalBody(hash)
	}
	return reward, fee, err
}

// The single addend is bounded before addition, including for transaction
// types exempt from the ordinary signature verifier's gas limit.
func addBlockGas(total, gas, height int64, hash common.Hash) (int64, error) {
	if gas > common.MaxGasUsage {
		return total, fmt.Errorf("block %d: transaction %x declares gas %d above the block maximum %d", height, hash[:8], gas, common.MaxGasUsage)
	}
	if gas > 0 {
		total += gas
	}
	if total > common.MaxGasUsagePerBlock {
		return total, fmt.Errorf("block %d exceeds the block gas limit: %d > %d", height, total, common.MaxGasUsagePerBlock)
	}
	return total, nil
}

// TxSignatureError is a block whose transactions fail signature verification
// as of its parent (AUD5-3A-7): Height is the parent's, Hashes every such
// transaction (phase 3's) or the one recovered from the bad-transaction DB
// that failed (phase 1's). Block application fails exactly where it failed
// before; only the type is new. The error CheckBlockTransfers returns keeps
// its text and wraps this (errors.As): the sync handler asks again, from
// another peer, for the hashes whose body was provisional.
type TxSignatureError struct {
	Height int64
	Hashes [][]byte
}

func (e *TxSignatureError) Error() string {
	return fmt.Sprintf("transaction(s) fail signature verification as of block %d", e.Height)
}

// txSignatureFailure is the error CheckBlockTransfers returns for a
// signature failure: the text it always had, wrapping the TxSignatureError.
type txSignatureFailure struct {
	msg string
	sig *TxSignatureError
}

func (f txSignatureFailure) Error() string { return f.msg }
func (f txSignatureFailure) Unwrap() error { return f.sig }

// judgeBlockTransfers is the check proper; the bad transactions it finds are
// appended to bad, for checkBlockTransfers to remove, except provisional
// bodies whose signature failed, appended to dropProvisional.
func judgeBlockTransfers(block Block, lastBlock Block, tree *transactionsPool.MerkleTree, onlyCheck bool, s AttestationSettlement, bad, dropProvisional *[][]byte) (int64, int64, error) {
	txs := block.TransactionsHashes
	// The schemes the two slots run as of the parent: an operator's keys
	// must be of them (audit 2026-12-15). A parent whose header configs do
	// not decode is no block of a chain (CheckBaseBlock refuses its child);
	// only a test's bare parent gets the process's names.
	stakeSigName, stakeSigName2 := common.SigName(), common.SigName2()
	if n1, n2, _, _, err := lastBlock.GetSigNames(); err == nil {
		stakeSigName, stakeSigName2 = n1, n2
	}
	lastSupply := lastBlock.GetBlockSupply()
	accounts := map[[common.AddressLength]byte]account.Account{}
	// The staked balance of each staking entry the block's transactions
	// change, after the transactions before (stage 2C, spec section 2): keyed
	// by (staker, delegated account), the staker being the owner for its own
	// stake and the recipient for a lock paid into someone else's stake.
	// Application changes the entries in block order, so the minima are
	// judged on what it will see.
	stakedInBlock := map[senderAndDelegated]int64{}
	totalFee := int64(0)
	// Cumulative EVM gas across the block. MaxGasUsage was documented as the
	// block limit but never summed anywhere, so a block full of maximal
	// transactions carried an unbounded aggregate compute budget
	// (QWID-2026-11). Checked during BOTH passes — verification rejects the
	// block before any state is touched.
	totalGas := int64(0)
	// badTxErr records the first "bad transaction" (unpayable / no-account /
	// malformed-multisig) found in the block. Such transactions are dropped and
	// BANNED from the pool as they are found, but scanning CONTINUES so the whole
	// pool is purged of them in ONE pass — otherwise a transactional DDoS (a
	// flood of insufficient-funds txs) drains one-per-block and stalls production
	// for hours (incident 2026-09-08). The block that contained them is still
	// rejected (badTxErr returned after the loop): the validity verdict is
	// unchanged, only pool hygiene improves, so the next production attempt builds
	// a clean block from the surviving good transactions.
	var badTxErr error
	// An account's own stake/unstake operations are paced
	// (MinNumberOfBlocksInStake) per delegated account: a second one on the
	// same account in the same block always fails when applied, so it is
	// refused here (audit 2026-11-12 F-TX-04). One on each of two delegated
	// accounts is two entries and applies.
	lockCounts := blockLockCounts{}
	ownStakeOps := map[senderAndDelegated]bool{}
	// Rewards drawn so far by each staker's withdrawals (STATE-02), and the
	// escrow transfers cancelled so far (STATE-03): the second of either is
	// judged against the parent alone below, and fails when applied after the
	// first (audit 2026-12-05).
	withdrawn := rewardWithdrawals{}
	cancelled := map[common.Hash]bool{}
	// Fees of escrow and multisig accounts (policyFees.go).
	budgets := policyBudgets{}
	policyKeyed := policyKeys{}
	// Keys each sender adds in this block, against the per-identity limit:
	// each registration is verified against the parent alone (F-TX-04).
	newKeys := map[[common.AddressLength]byte]map[[common.AddressLength]byte]bool{}
	// Key ids registered so far in this block (KEYS-09): each registration is
	// verified against the parent alone, so two of one key - two vouched
	// registrations into two identities, two openings of two addresses built
	// from one key - both pass it, and the second would be dropped or take the
	// key over when applied.
	registering := map[[common.AddressLength]byte]bool{}
	// One identity opens once per block (final fix wave N4): a second opening
	// of it - with its other key - would overwrite the spare the first set
	// with the id of the key the first just registered.
	opening := map[[common.AddressLength]byte]bool{}
	// Room left in the pending pools for what this block will hold
	// (F-POOL-01). Settlements in the block are not counted: refusing near
	// the limit is safe, holding beyond it lost the transfer.
	held := newHeldBlockState()
	heldRoom := map[int]int{
		heldEscrow:   transactionsPool.PoolTxEscrow.FreeSlots(),
		heldMultiSig: transactionsPool.PoolTxMultiSign.FreeSlots(),
	}
	// Name the pass. This function runs twice for every block — once to verify
	// it and once to apply it — and the two lines were identical, so a healthy
	// block looked like it was being processed twice.
	pass := "applying"
	if onlyCheck {
		pass = "verifying"
	}
	logger.GetLogger().Printf("CheckBlockTransfers[%s]: block %d has %d transactions, lastSupply=%d",
		pass, block.GetHeader().Height, len(txs), lastSupply)
	// Phase 1: load every transaction of the block.
	loaded := make([]transactionsDefinition.Transaction, 0, len(txs))
	// provisional[i]: loaded[i] is a provisional sync body (AUD5-3A-7), read
	// with its body under one lock.
	provisional := make([]bool, 0, len(txs))
	for i, tx := range txs {
		hash := tx.GetBytes()
		if err := checkUnincluded(hash, tree); err != nil {
			return 0, 0, refusedTx(hash, false, err)
		}
		poolTx, isProvisional, err := transactionsPool.PoolsTx.LoadBody(hash)
		if err != nil {
			poolTx, isProvisional, err = recoverBodyUnderStripe(hash, i, lastBlock, tree)
			if err != nil {
				return 0, 0, refusedTx(hash, false, err)
			}
		}
		loaded = append(loaded, poolTx)
		provisional = append(provisional, isProvisional)
	}
	if err := checkOneRevealPerIdentity(loaded); err != nil {
		return 0, 0, err
	}

	// Phase 2: verify every signature as of the parent block. Pool bodies are
	// bound to their hashes (S3-01) but not authenticated: gossip verified
	// them under the node's state at arrival, and while syncing bx stores them
	// unverified because the keys of a historical transaction may not be
	// registered yet. Without this pass a syncing node - a mode a peer can
	// force (S2-03) - took the producer's word for every signature.
	// Done before the checks below, so a forged transaction never enters the
	// in-block balance accounting and gets a genuine one of the same sender
	// banned as unpayable.
	verified := verifyBlockTransactions(loaded, lastBlock)

	// Phase 3: per-transaction checks.
	var sigErr *TxSignatureError
	for i := range loaded {
		poolTx := loaded[i]
		hash := poolTx.GetHash().GetBytes()
		var err error
		if !verified[i] {
			if provisional[i] {
				*dropProvisional = append(*dropProvisional, hash)
			} else {
				*bad = append(*bad, hash)
			}
			if sigErr == nil {
				sigErr = &TxSignatureError{Height: lastBlock.GetHeader().Height}
			}
			sigErr.Hashes = append(sigErr.Hashes, append([]byte(nil), hash...))
			if badTxErr == nil {
				badTxErr = txSignatureFailure{
					msg: fmt.Sprintf("transaction %x fails signature verification as of block %d", hash[:8], lastBlock.GetHeader().Height),
					sig: sigErr,
				}
			}
			continue
		}
		if !TransactionHeightInWindow(poolTx.GetHeight(), block.GetHeader().Height) {
			*bad = append(*bad, poolTx.Hash.GetBytes())
			if badTxErr == nil {
				badTxErr = fmt.Errorf("transaction %x height %d outside the window for block %d", hash[:8], poolTx.GetHeight(), block.GetHeader().Height)
			}
			continue
		}

		// Not in bad: over the budget is the block's fault - it lists too many
		// of one sender's payments, each of them honest and still pooled.
		senderAcc := account.GetAccount(poolTx.TxParam.Sender.ByteValue, lastBlock.GetHeader().Height)
		if err := budgets.checkPolicyFees(&poolTx, senderAcc, block.GetHeader().Height); err != nil {
			return 0, 0, refusedTx(hash, false, fmt.Errorf("transaction %x: %w", hash[:8], err))
		}
		if err := policyKeyed.checkPolicyKey(&poolTx, senderAcc, block.GetHeader().Height); err != nil {
			return 0, 0, refusedTx(hash, false, fmt.Errorf("transaction %x: %w", hash[:8], err))
		}
		if err := checkUnusedAccount(poolTx, block.GetHeader().Height); err != nil {
			return 0, 0, refusedTx(hash, true, fmt.Errorf("transaction %x: %w", hash[:8], err))
		}

		if pool := heldPoolOf(poolTx); pool != heldNone {
			if heldRoom[pool] <= 0 {
				*bad = append(*bad, hash)
				if badTxErr == nil {
					badTxErr = fmt.Errorf("transaction %x would be held in a full %s pool",
						hash[:8], map[int]string{heldEscrow: "escrow", heldMultiSig: "multisig"}[pool])
				}
				continue
			}
			if err := heldTxRefusal(poolTx, held); err != nil {
				*bad = append(*bad, hash)
				if badTxErr == nil {
					badTxErr = err
				}
				continue
			}
			held.note(poolTx, pool)
			heldRoom[pool]--
		}
		if transactionsDefinition.OpensAccount(poolTx, lastBlock.GetHeader().Height) {
			sender := poolTx.GetSenderAddress()
			if opening[sender.ByteValue] {
				return 0, 0, refusedTx(hash, false, fmt.Errorf("transaction %x is a second opening of %s in block %d",
					hash[:8], sender.GetHex(), block.GetHeader().Height))
			}
			opening[sender.ByteValue] = true
		}
		if keyID, ok := poolTx.RegisteredKeyID(lastBlock.GetHeader().Height); ok {
			if registering[keyID.ByteValue] {
				return 0, 0, refusedTx(hash, false, fmt.Errorf("transaction %x registers key %s, which an earlier transaction of block %d registers",
					hash[:8], keyID.GetHex(), block.GetHeader().Height))
			}
			registering[keyID.ByteValue] = true
		}
		if pk := poolTx.TxData.Pubkey; len(pk.GetBytes()) > 0 {
			sender := poolTx.GetSenderAddress()
			pkAddr, aerr := common.KeyID(pk.Scheme, pk.GetBytes())
			var listed bool
			if aerr == nil {
				// A failed read is a local fault: the block is not judged, its
				// transaction not marked bad (AUD5-3A-2).
				var lerr error
				if listed, lerr = pubkeys.IsRegisteredUnder(sender, pkAddr); lerr != nil {
					return 0, 0, fmt.Errorf("%w: transaction %x: %w", ErrLocalStorage, hash[:8], lerr)
				}
			}
			if aerr == nil && !listed {
				held := 0
				// A failed read is a local fault, as above.
				cur, lerr := pubkeys.LoadAddressesAsOf(sender, lastBlock.GetHeader().Height)
				if lerr == nil {
					held = len(cur)
				} else if !errors.Is(lerr, pubkeys.ErrKeyNotFound) {
					return 0, 0, fmt.Errorf("%w: transaction %x: %w", ErrLocalStorage, hash[:8], lerr)
				}
				if newKeys[sender.ByteValue] == nil {
					newKeys[sender.ByteValue] = map[[common.AddressLength]byte]bool{}
				}
				newKeys[sender.ByteValue][pkAddr.ByteValue] = true
				if held+len(newKeys[sender.ByteValue]) > common.MaxKeysPerIdentity {
					*bad = append(*bad, hash)
					if badTxErr == nil {
						badTxErr = fmt.Errorf("transaction %x registers a key beyond the %d keys of %s",
							hash[:8], common.MaxKeysPerIdentity, sender.GetHex())
					}
					continue
				}
			}
		}

		fee, feeErr := poolTx.CalcFee()
		if feeErr != nil {
			return 0, 0, refusedTx(hash, false, feeErr)
		}
		totalFee += fee
		totalGas, err = addBlockGas(totalGas, poolTx.GasUsage, block.GetHeader().Height, poolTx.Hash)
		if err != nil {
			return 0, 0, refusedTx(hash, false, err)
		}
		amount := poolTx.TxData.Amount
		address := poolTx.GetSenderAddress()
		// Checked (audit 2026-12-05 COORD-06): Verify bounds the amount by the
		// supply, so this cannot wrap; if it ever did, a wrapped total would
		// pass the running-balance check below as a credit.
		total_amount, sumOK := common.AddInt64Checked(fee, amount)
		if !sumOK {
			*bad = append(*bad, hash)
			if badTxErr == nil {
				badTxErr = fmt.Errorf("transaction %x: fee+amount overflows: CheckBlockTransfers", hash[:8])
			}
			continue
		}
		recipientAddress := poolTx.TxData.Recipient
		if target, isCancellation := poolTx.CancellationTarget(); isCancellation {
			if _, err := validateEscrowCancellation(poolTx, block.GetHeader().Height); err != nil {
				return 0, 0, refusedTx(hash, false, fmt.Errorf("invalid escrow cancellation: %w", err))
			}
			if cancelled[target] {
				return 0, 0, refusedTx(hash, false, fmt.Errorf("invalid escrow cancellation: escrow transaction %x already cancelled in this block", target.GetBytes()[:8]))
			}
			cancelled[target] = true
		}
		// EvaluateSCForBlock cannot execute a deployment from an escrow or
		// multisig account, so accepting one would charge the fee for a
		// transaction that provably does nothing.
		if err := ValidateContractDeployment(poolTx); err != nil {
			return 0, 0, refusedTx(hash, true, err)
		}
		var n int
		if poolTx.GetLockedAmount() > 0 {
			n, err = account.IntDelegatedAccountFromAddress(poolTx.TxData.DelegatedAccountForLocking)
			if n <= 0 || n >= 256 || err != nil {
				return 0, 0, refusedTx(hash, true, fmt.Errorf("DelegatedAccountForLocking must be a delegated account less than 256: CheckBlockTransfers"))
			}
		} else {
			n, err = account.IntDelegatedAccountFromAddress(recipientAddress)
		}
		if op, isOwn := ownStakeOp(poolTx); isOwn {
			if ownStakeOps[op] {
				*bad = append(*bad, poolTx.Hash.GetBytes())
				if badTxErr == nil {
					badTxErr = fmt.Errorf("second staking operation of %s on delegated account %d in one block: CheckBlockTransfers", address.GetHex(), n)
				}
				continue
			}
			ownStakeOps[op] = true
		}
		if err == nil && n < 512 { // delegated account
			// The sender's balance after the block's earlier transactions.
			running := int64(0)
			if a, ok := accounts[address.ByteValue]; ok {
				running = a.Balance
			} else {
				running = account.GetAccount(address.ByteValue, lastBlock.GetHeader().Height).Balance
			}
			var entry senderAndDelegated
			staked := int64(0)
			isStaking := n > 0 && n < 256
			if isStaking {
				entry = senderAndDelegated{sender: address.ByteValue, n: n}
				if isThirdPartyLock(poolTx) {
					entry.sender = recipientAddress.ByteValue
				}
				var seen bool
				if staked, seen = stakedInBlock[entry]; !seen {
					staked = account.GetStakingEntry(n, entry.sender).Stake
				}
			}
			if !checkStakingTransactionUnder(poolTx, staked, running, block, stakeSigName, stakeSigName2) {
				// Drop+ban and keep scanning, like the unpayable case below
				// (S4-04): returning here purged one invalid staking transaction
				// per production attempt, so a flood of them stalled production.
				// The block is still rejected through badTxErr.
				*bad = append(*bad, poolTx.Hash.GetBytes())
				if badTxErr == nil {
					badTxErr = fmt.Errorf("staking transactions checking fails: CheckBlockTransfers")
				}
				continue
			}
			if !lockCounts.reserve(poolTx, block.GetHeader().Height) {
				return 0, 0, refusedTx(hash, false, fmt.Errorf("active stake lock limit on position"))
			}
			if isStaking {
				after, ok := common.AddInt64Checked(staked, amount)
				if !ok {
					*bad = append(*bad, hash)
					if badTxErr == nil {
						badTxErr = fmt.Errorf("transaction %x: staking sum overflows: CheckBlockTransfers", hash[:8])
					}
					continue
				}
				stakedInBlock[entry] = after
			}
			if wn, isWithdrawal := isRewardWithdrawal(poolTx); isWithdrawal && !withdrawn.draw(address.ByteValue, wn, amount) {
				*bad = append(*bad, hash)
				if badTxErr == nil {
					badTxErr = fmt.Errorf("reward withdrawals of %s from delegated account %d exceed its rewards in one block: CheckBlockTransfers", address.GetHex(), wn)
				}
				continue
			}
		}
		acc := account.GetAccount(address.ByteValue, lastBlock.GetHeader().Height)
		if !account.SenderKnown(address.ByteValue, poolTx.StakeReleaseID()) || acc.Address != address.ByteValue {
			// Sender account does not exist: drop+ban and keep scanning so the
			// whole flood is purged in one pass (see badTxErr).
			*bad = append(*bad, poolTx.Hash.GetBytes())
			if badTxErr == nil {
				badTxErr = fmt.Errorf("no account found in check block transafer: CheckBlockTransfers")
			}
			continue
		}
		if err := ApprovalShapeRefusal(poolTx); err != nil {
			*bad = append(*bad, poolTx.Hash.GetBytes())
			if badTxErr == nil {
				badTxErr = err
			}
			continue
		}

		// Running in-block balance for this sender.
		cur := acc
		if a, ok := accounts[acc.Address]; ok {
			cur = a
		}
		remaining, remOK := common.AddInt64Checked(cur.Balance, -total_amount)
		if total_amount == math.MinInt64 || !remOK || remaining < 0 {
			// Unpayable — a transactional-DDoS transaction whose sender lacks the
			// funds. Drop+ban it and SKIP WITHOUT debiting, so other transactions
			// from the same sender are still judged against the true balance.
			// Keep scanning to purge every unpayable tx this pass (see badTxErr).
			*bad = append(*bad, poolTx.Hash.GetBytes())
			if badTxErr == nil {
				badTxErr = fmt.Errorf("not enough funds on account: CheckBlockTransfers")
			}
			continue
		}
		cur.Balance = remaining
		accounts[acc.Address] = cur

	}
	// Any bad transaction found above makes THIS block invalid (unchanged
	// verdict), but the pool has now been purged+banned of ALL of them in this
	// single pass, so the next production attempt builds a clean block instead of
	// re-selecting the same flood (stall incident 2026-09-08).
	if badTxErr != nil {
		// Named for the producer (fix plan 01 C4): every transaction taken
		// out above, so it leaves all of them out of its next selection.
		return 0, 0, &TxRefusal{Hashes: append(slices.Clone(*bad), *dropProvisional...), Err: badTxErr}
	}
	// The block mints what its attestation settlement says - the producer's
	// share plus the counting attestations' pay (stage 3E section 1.4); the
	// returned reward is what it minted and payBlockRewards pays.
	reward := s.Minted

	if lastSupply+reward != block.GetBlockSupply() {
		logger.GetLogger().Println("lastSupply:", lastSupply, "block.GetBlockSupply()", block.GetBlockSupply())
		return 0, 0, fmt.Errorf("block supply checking fails: CheckBlockTransfers")
	}

	return reward, totalFee, nil
}

// ProcessBlockTransfers applies the block's transfers and rewards. It returns
// the unused hold fees paid back to settled multisig transactions (F-POOL-01):
// they leave the fees the chain holds, so the caller lowers the block's
// BlockFee by them. lastBlock is block's parent: a lock records the slots of
// its signing key as of it (stage 2C).
// s is the block's attestation settlement, the one CheckBlockTransfers
// judged the supply by: payBlockRewards pays exactly it.
func ProcessBlockTransfers(block Block, lastBlock Block, s AttestationSettlement, tree *transactionsPool.MerkleTree) (int64, error) {
	takeHoldRefunds()
	err := processBlockTransfers(block, lastBlock, s, tree)
	return takeHoldRefunds(), err
}

// removeFailedTransaction takes a transaction whose application made block
// fail out of the pools. In this node's own block it is blocked outright
// (audit 2026-12-05 STATE-01): the node chose it through its own filter, so
// ban-counting it let it break up to MaxNumberOfTxBans candidates in a row.
// In another producer's block it is only ban-counted - that producer chose
// the order, and may have arranged for an honest transaction to fail.
func removeFailedTransaction(block Block, hash []byte, tree *transactionsPool.MerkleTree) {
	height := block.GetHeader().Height
	if ownBlock(block) {
		transactionsPool.RemoveBlockBreakingTransactionByHash(hash, height)
		return
	}
	transactionsPool.RemoveBadTransactionByHash(hash, height, tree)
}

// ownBlock reports whether this node produced block: its delegated account
// and its active wallet as the operator.
func ownBlock(block Block) bool {
	w := wallet.GetActiveWallet()
	if w == nil {
		return false
	}
	h := block.GetHeader()
	return h.DelegatedAccount.ByteValue == common.GetDelegatedAccount().ByteValue &&
		h.OperatorAccount.ByteValue == w.MainAddress.ByteValue
}

func processBlockTransfers(block Block, lastBlock Block, s AttestationSettlement, tree *transactionsPool.MerkleTree) error {
	// Escrow settlement runs at the END of this function, not the start
	// (QWID-2026-37). It moves balances and then removes the escrow entry from
	// the pool and its DB mirror; running it first meant that when a LATER
	// per-transaction step failed and the whole block was rolled back via the
	// state snapshot, the escrow entry was already gone and never came back —
	// so re-application (or the canonical block at that height) settled nothing,
	// while nodes that did not process the failing candidate settled normally,
	// a silent permanent balance divergence. Deferring it past every failable
	// step means a settlement only happens when the block genuinely commits.

	// Every escrow/multisig pool change below is journalled under this
	// block's height, so a rewind can revert it (F3-07). Undoing an earlier
	// apply of this height that cannot be read or written is a local fault.
	if err := transactionsPool.BeginPendingPoolJournal(block.GetHeader().Height); err != nil {
		return fmt.Errorf("%w: %w", ErrLocalStorage, err)
	}
	defer transactionsPool.EndPendingPoolJournal()
	// The accounts this block stakes into are marked as its transactions
	// apply (stage 2C): none from an earlier, failed application.
	account.ResetOperatorTriggers()

	txs := block.TransactionsHashes
	for _, tx := range txs {
		hash := tx.GetBytes()
		err := checkUnincluded(hash, tree)
		if err != nil {
			return err
		}
		poolTx, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], hash)
		if err != nil {
			return err
		}

		// if poolTx.Height > block.GetHeader().Height {
		// 	transactionsPool.RemoveBadTransactionByHash(poolTx.Hash.GetBytes(), block.GetHeader().Height, tree)
		// 	return fmt.Errorf("transaction height is wrong: ProcessBlockTransfers")
		// }

		err = processTransactionAfter(poolTx, block.GetHeader().Height, block.GetBlockTimeStamp(), &lastBlock)
		if err != nil {
			removeFailedTransaction(block, poolTx.Hash.GetBytes(), tree)
			return err
		}
		err = ProcessTransactionsMultiSign(poolTx, block.GetHeader().Height, tree)
		if err != nil {
			removeFailedTransaction(block, poolTx.Hash.GetBytes(), tree)
			return err
		}
	}
	if err := payBlockRewards(block, s); err != nil {
		return err
	}
	// The block's RANDAO commitment becomes its delegated account's live one
	// (S4-06; stage 2C GOV-03: the commitment is the account's, not the
	// operator's).
	if err := applyRandaoCommit(block); err != nil {
		return err
	}

	// Last, after every failable step above: settle matured escrows. If this is
	// reached the block commits, so a settlement can no longer be stranded by a
	// later rollback (QWID-2026-37).
	if err := ProcessTransactionsEscrow(block.GetHeader().Height, block.GetBlockTimeStamp(), tree); err != nil {
		logger.GetLogger().Println("ProcessTransactionsEscrow: ", err)
	}

	return nil
}

// recoveryMaintenance is applyRecoveryMaintenance; a variable so a test can
// stand in for a maintenance step that changes stake.
var recoveryMaintenance = applyRecoveryMaintenance

// endOfBlockMaintenance runs after a block's transfers: the account policies
// (applyPolicyMaintenance: those due take force - in a block that marks a
// scheme as broken none does, every pending one is voided), the recovery
// maintenance (expired binds, scheme breaks - which void commitments and
// young locks and restart the clock of every pending operator change), then
// the operator step (applyOperatorChanges), so a stake change the
// maintenance makes is recorded in the same block and a clock it restarts is
// seen before promotion. It returns the delegated accounts promoted.
func endOfBlockMaintenance(newBlock, lastBlock Block) []int {
	expireAbsentMultisigSenders(newBlock.GetHeader().Height)
	recoveryMaintenance(newBlock, lastBlock)
	height := newBlock.GetHeader().Height
	promoted := applyOperatorChanges(height)
	account.ExpirePacing(height)
	account.CleanReleasedLocks(height)
	account.CleanYoungLockIndex(height)
	return promoted
}

// ApplyGenesisOperatorChanges is the operator step for the genesis block,
// which is applied through ProcessBlockTransfers without the rest of block
// application: genesis transactions that stake are recorded (at height 0
// always at once).
func ApplyGenesisOperatorChanges() {
	applyOperatorChanges(0)
}

// applyOperatorChanges is the end-of-block operator step (stage 2C, GOV-02):
// first record the candidate of every delegated account this block staked,
// unstaked or locked into, then promote the changes due - those whose block
// PendingSince + OperatorChangeDelayBlocks is the next one - so the state the
// next block is judged against already names its operator. A change recorded
// here cannot be due here. A promoted account's RANDAO commitment is cleared
// (GOV-03): the new operator cannot open its predecessor's, so its first
// block reveals nothing and commits afresh. It runs last in block
// application (endOfBlockMaintenance) and for genesis, before any staking
// snapshot of the block is stored.
func applyOperatorChanges(height int64) []int {
	account.RecordTouchedOperatorCandidates(height)
	promoted := account.PromoteDueOperators(height)
	for _, n := range promoted {
		account.ClearRandCommit(n)
	}
	return promoted
}

func RemoveAllTransactionsRelatedToBlock(newBlock Block) {
	txs := newBlock.TransactionsHashes
	for _, tx := range txs {
		hash := tx.GetBytes()
		transactionsPool.PoolsTx.RemoveTransactionByHash(hash)
		transactionsDefinition.RemoveTransactionFromDBbyHash(common.TransactionPoolHashesDBPrefix[:], hash)
	}
}

// EvaluateSmartContracts executes bl's contract and DEX transactions on top of
// lastBlock; contracts read the price lastBlock established (F-CONS-02). It
// writes nothing beside the state (EVM-05: the per-transaction output-log and
// code records it used to write before the block was known valid had no
// reader).
func EvaluateSmartContracts(bl *Block, lastBlock Block) bool {
	if ok, _, _, _, _ := EvaluateSCForBlock(bl.withContractPrice(lastBlock)); !ok {
		logger.GetLogger().Println("Evaluating Smart Contract fails")
		return false
	}
	return true
}

// verifyBlockHeaderSignature authenticates the block producer's header
// signature against the encryption configuration in force BEFORE this block —
// the parent's, not the one this block declares.
//
// A block that changes the configuration is signed under the OLD rules, because
// that is all its producer had when it signed. Judging it by the rules it
// introduces makes it invalidate its own signature: a block announcing "the
// primary scheme is paused" is signed with the primary scheme, so verifying it
// under its own config rejects it, and the pause can never be recorded. The
// same holds for a scheme replacement. This was masked while two schemes were
// live at once and surfaced once exactly one scheme could be active.
//
// It is called FIRST in CheckBlockAndTransferFunds (QWID-2026-07): the
// operator key is resolved from the registry (state before this block), so authentication needs
// nothing this block computes, and running it before transaction lookup, EVM
// execution, pool mutation, or the persistent public-key writes in
// ProcessBlockPubKey means a forged candidate cannot drive any expensive or
// persistent work — least of all a key registration that a later failed
// authentication would not roll back.
func verifyBlockHeaderSignature(newBlock *Block, lastBlock Block) error {
	head := newBlock.GetHeader()
	sigName, sigName2, isPaused, isPaused2, err := lastBlock.GetSigNames()
	if err != nil {
		return fmt.Errorf("%v: verifyBlockHeaderSignature", err)
	}
	if head.Verify(sigName, sigName2, isPaused, isPaused2) == false {
		return fmt.Errorf("header fails to verify")
	}
	return nil
}

// verifyAgainstParent verifies tx as of block lastBlock: under the signature
// schemes lastBlock leaves in force and against the keys registered by
// lastBlock or earlier (S3-06). Every input is chain state at a fixed height,
// so the verdict does not depend on the node's mode or its current tip.
func verifyAgainstParent(tx *transactionsDefinition.Transaction, lastBlock Block) bool {
	sigName, sigName2, isPaused, isPaused2, err := lastBlock.GetSigNames()
	if err != nil {
		return false
	}
	return tx.VerifyAsOf(sigName, sigName2, isPaused, isPaused2, lastBlock.GetHeader().Height)
}

// verifyBlockTransactions runs verifyAgainstParent for every transaction of a
// block, in parallel - signature checks dominate the cost, and a 5000-tx
// block verified serially would slow sync to a crawl. Each worker owns the
// slice elements it verifies (Verify recomputes the hash in place).
func verifyBlockTransactions(txs []transactionsDefinition.Transaction, lastBlock Block) []bool {
	ok := make([]bool, len(txs))
	sigName, sigName2, isPaused, isPaused2, err := lastBlock.GetSigNames()
	if err != nil {
		return ok
	}
	asOf := lastBlock.GetHeader().Height
	workers := min(runtime.NumCPU(), len(txs))
	next := make(chan int)
	var wg sync.WaitGroup
	// A registry read fault raised in a worker (the StorageError panic,
	// AUD5-3A-2) would crash the process there: no caller's recover reaches
	// another goroutine. The worker keeps it, goes on with the next item, and
	// it is raised again here, on the caller's goroutine, after every worker
	// has returned - a local fault before any other panic, so a block that
	// met one is never judged. Another panic (a bug) is raised there too,
	// where block application's recover turns it into the block's error.
	var mu sync.Mutex
	var fault, other any
	verifyOne := func(i int) {
		defer func() {
			if r := recover(); r != nil {
				mu.Lock()
				defer mu.Unlock()
				if _, isFault := storageErrorOf(r); isFault {
					if fault == nil {
						fault = r
					}
				} else if other == nil {
					other = fmt.Errorf("panic verifying transaction %d of the block: %v\n%s", i, r, debug.Stack())
				}
			}
		}()
		ok[i] = txs[i].VerifyAsOf(sigName, sigName2, isPaused, isPaused2, asOf)
	}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				verifyOne(i)
			}
		}()
	}
	for i := range txs {
		next <- i
	}
	close(next)
	wg.Wait()
	if fault != nil {
		panic(fault)
	}
	if other != nil {
		panic(other)
	}
	return ok
}

// applyPhases are the wall times of judgeBeforeApply's phases, for the
// slow-apply log of checkBlockAndTransferFunds.
type applyPhases struct{ header, stakeDep, transfers time.Duration }

// transfersError carries an error of CheckBlockTransfers out of
// judgeBeforeApply with its text and its wrapped errors unchanged.
type transfersError struct{ err error }

func (e transfersError) Error() string { return e.err.Error() }
func (e transfersError) Unwrap() error { return e.err }

// judgeBeforeApply is block application's prefix, moved unchanged out of
// checkBlockAndTransferFunds (fix plan 01 C5): the header signature, the
// state root, the staking view and the attestation settlement, the exact
// lottery, the mutation mark, the producer and stake-dependent checks, the
// known answers of the block's schemes and the transfer check. It returns the
// settlement application pays and the reward and fees the transfer check
// computed. It writes no state; CheckBlockTransfers purges the transactions
// it refuses from the pools, as it always did. CheckCandidate runs it for the
// producer's own candidate, so the producer judges what validators judge.
// newBlock is not changed.
func judgeBeforeApply(newBlock *Block, lastBlock Block, merkleTrie *transactionsPool.MerkleTree, mutating *bool, ph *applyPhases) (AttestationSettlement, int64, int64, error) {
	var none AttestationSettlement
	phase := time.Now()
	if err := verifyBlockHeaderSignature(newBlock, lastBlock); err != nil {
		return none, 0, 0, fmt.Errorf("%v: CheckBlockAndTransferFunds", err)
	}
	// The parent's staking state, read once for every stake-dependent check
	// of this block (stage 3E section 2, DELTA-06), before anything changes.
	view := account.LiveView(newBlock.GetHeader().Height)
	// S3-05: the block must be built on the state we hold - checked before
	// anything is applied, so a divergence is caught here, one block after it
	// happened, instead of never. A mismatch is dumped only for a producer
	// that passes the operator and eligibility rules on that view
	// (R2-NETWORK-02); the operator rule first, producerEligibilityRefusal
	// relies on its delegated id.
	if err := verifyStateRoot(*newBlock, func() bool {
		return producerOperatorRefusal(*newBlock) == nil && producerEligibilityRefusal(*newBlock, view) == nil
	}); err != nil {
		return none, 0, 0, fmt.Errorf("%w: CheckBlockAndTransferFunds", err)
	}
	// The attestations on that view - authenticated, A4, the counting set,
	// the bonus and the pay (stage 3E section 1.5) - and the exact lottery
	// with their bonus. CheckBaseBlock judged the lottery with the largest
	// bonus the block could have; a block that wins only with more than its
	// attestations give fails here, before anything changes.
	settlement, err := BindAttestations(view, *newBlock, lastBlock)
	if err != nil {
		return none, 0, 0, fmt.Errorf("%w: CheckBlockAndTransferFunds", err)
	}
	if err := CheckLotteryWeighted(*newBlock, lastBlock, settlement.Q); err != nil {
		return none, 0, 0, fmt.Errorf("%w with the attestation bonus %d: CheckBlockAndTransferFunds", err, settlement.Q)
	}
	// The mutation mark (AUD5-3A-4): every failure from here on may leave
	// the state half applied.
	*mutating = true
	ph.header = time.Since(phase)

	// Stake-snapshot-dependent checks, run against the parent (height-1) state
	// that is in memory before this block's transactions are applied.
	phase = time.Now()
	if err := checkBlockProducer(*newBlock, lastBlock, view); err != nil {
		return none, 0, 0, fmt.Errorf("%w: CheckBlockAndTransferFunds", err)
	}
	if err := installedSchemesKnownAnswers(*newBlock, lastBlock); err != nil {
		*mutating = false
		return none, 0, 0, fmt.Errorf("%w: signature scheme self-test: %w", ErrLocalStorage, err)
	}
	ph.stakeDep = time.Since(phase)

	phase = time.Now()
	reward, totalFee, err := CheckBlockTransfers(*newBlock, lastBlock, merkleTrie, false, settlement)
	if err != nil {
		// The text callers log and match stays CheckBlockTransfers' own;
		// CheckCandidate tells it apart (fix plan 01 C5).
		return none, 0, 0, transfersError{err}
	}
	ph.transfers = time.Since(phase)
	return settlement, reward, totalFee, nil
}

// slowApplyThreshold is the per-block apply wall time above which the sub-phase
// breakdown below is logged. The sync batch summary only splits verify/funds;
// this names WHERE inside the funds phase a slow block spends its time.
const slowApplyThreshold = 300 * time.Millisecond

// CheckBlockAndTransferFunds validates newBlock on lastBlock and applies it.
// On an error the state may be partly applied: every caller resets it to the
// parent (services.ResetAccountsAndBlocksSyncLocked). A panic during
// application is that error too (audit 2026-12-05 EVM-05): unwinding past the
// callers left the block half applied, with no reset, and a sync batch's
// deferred snapshot store could persist that state.
//
// A failed read of this node's storage (a stateDB.StorageError panic, or a
// token lookup that failed) is returned wrapped in ErrLocalStorage: the
// caller resets to the parent like for any error, but must not treat the
// block as invalid, ban-count its transactions or penalise its peer.
//
// An error from before the first state change - the header signature and
// the state root, a local fault or a panic there included - wraps
// ErrNothingApplied (AUD5-3A-4): the state is still the parent's
// (StateChanged is false). Everything after the state root counts as
// state-changing (conservative, ruling R3).
func CheckBlockAndTransferFunds(newBlock *Block, lastBlock Block, merkleTrie *transactionsPool.MerkleTree, checkWhenNotSync bool) (err error) {
	var mutating bool
	defer func() {
		if err != nil && !mutating {
			err = markNothingApplied(err)
		}
	}()
	defer func() {
		if r := recover(); r != nil {
			height := int64(-1)
			if newBlock != nil {
				height = newBlock.GetHeader().Height
			}
			if se, ok := storageErrorOf(r); ok {
				logger.GetLogger().Printf("LOCAL STORAGE FAULT in block application at height %d: %v - the block is not applied and not judged", height, se.Err)
				err = fmt.Errorf("%w at height %d: %v: CheckBlockAndTransferFunds", ErrLocalStorage, height, se.Err)
				return
			}
			logger.GetLogger().Printf("PANIC in block application at height %d: %v\n%s", height, r, debug.Stack())
			// A lock taken without defer on the apply path (state, account,
			// staking, pool) may still be held: the reset that follows can
			// then block for good.
			logger.GetLogger().Printf("WARNING: a panic was recovered in block application at height %d - restart the node: a lock held at the panic may stay held and stall it", height)
			err = fmt.Errorf("panic in block application at height %d: %v: CheckBlockAndTransferFunds", height, r)
		}
	}()
	return checkBlockAndTransferFunds(newBlock, lastBlock, merkleTrie, checkWhenNotSync, &mutating)
}

// checkBlockAndTransferFunds sets *mutating once it passes the last check
// that changes nothing (the state root); from there on a failure may have
// changed the state.
func checkBlockAndTransferFunds(newBlock *Block, lastBlock Block, merkleTrie *transactionsPool.MerkleTree, checkWhenNotSync bool, mutating *bool) error {

	applyStart := time.Now()
	var tStakeDep, tTransfers, tSC, tSupply, tPubKeys, tHeader, tProcess, tTxStore time.Duration
	defer func() {
		if total := time.Since(applyStart); total > slowApplyThreshold {
			logger.GetLogger().Printf("slow block apply %d (%d txs): total=%v stakeDep=%v transfers=%v evalSC=%v supply=%v pubkeys=%v headerVerify=%v processTransfers=%v txStore=%v",
				newBlock.GetHeader().Height, len(newBlock.TransactionsHashes),
				total.Truncate(time.Millisecond), tStakeDep.Truncate(time.Millisecond), tTransfers.Truncate(time.Millisecond),
				tSC.Truncate(time.Millisecond), tSupply.Truncate(time.Millisecond), tPubKeys.Truncate(time.Millisecond),
				tHeader.Truncate(time.Millisecond), tProcess.Truncate(time.Millisecond), tTxStore.Truncate(time.Millisecond))
		}
	}()

	// NOTE: deliberately NO deferred RemoveAllTransactionsRelatedToBlock here.
	// That defer ran on FAILURE too, so a block that could not apply because
	// SOME of its transactions were still in flight had ALL its already-fetched
	// transactions deleted from the pool DB - the next attempt then reported
	// the full set missing again and re-downloaded everything, forever (the
	// "downloads them and they go missing again" loop). A failed apply must
	// leave fetched transactions in place; the success path moves them to the
	// confirmed DB and cleans the pool itself (the txStore loop below), and
	// genuinely invalid transactions are removed point-wise by
	// RemoveBadTransactionByHash where they are detected.
	// Authenticate the producer BEFORE any expensive or persistent work
	// (QWID-2026-07): a forged candidate must not reach transaction lookup, EVM
	// execution, pool mutation, or the persistent public-key writes below. The
	// operator key is resolved from the registry (pre-block state).
	var ph applyPhases
	settlement, reward, totalFee, err := judgeBeforeApply(newBlock, lastBlock, merkleTrie, mutating, &ph)
	tHeader, tStakeDep, tTransfers = ph.header, ph.stakeDep, ph.transfers
	if err != nil {
		return err
	}
	newBlock.BlockFee = totalFee + lastBlock.BlockFee

	phase := time.Now()
	if EvaluateSmartContracts(newBlock, lastBlock) == false {
		return fmt.Errorf("evaluation of smart contracts in block fails: CheckBlockAndTransferFunds")
	}
	tSC = time.Since(phase)

	phase = time.Now()
	totals := account.Totals()
	// AC-H7 invariant (pre-distribution path): ProcessBlockTransfers is called
	// later in this function, so the block reward has NOT yet been added to any
	// balance. It is added here explicitly.
	calculatedSupply := totals.Balances + totals.Staked + totals.Rewards + reward + lastBlock.BlockFee
	expectedSupply := newBlock.GetBlockSupply()
	if calculatedSupply != expectedSupply {
		logger.GetLogger().Println("=== SUPPLY MISMATCH DEBUG ===")
		logger.GetLogger().Println("balances:", totals.Balances)
		logger.GetLogger().Println("staked:", totals.Staked)
		logger.GetLogger().Println("rewarded:", totals.Rewards)
		logger.GetLogger().Println("reward:", reward)
		logger.GetLogger().Println("lastBlock.BlockFee:", lastBlock.BlockFee)
		logger.GetLogger().Println("totalFee:", totalFee)
		logger.GetLogger().Println("Calculated:", calculatedSupply)
		logger.GetLogger().Println("Expected (block):", expectedSupply)
		logger.GetLogger().Println("Difference:", calculatedSupply-expectedSupply)
		logger.GetLogger().Println("lastBlock.Height:", lastBlock.GetHeader().Height)
		logger.GetLogger().Println("lastBlock.Supply:", lastBlock.GetBlockSupply())
		logger.GetLogger().Println("=== END SUPPLY MISMATCH DEBUG ===")
		return fmt.Errorf("block supply checking fails vs account balances: CheckBlockAndTransferFunds")
	}
	tSupply = time.Since(phase)
	hashes := newBlock.GetBlockTransactionsHashes()
	logger.GetLogger().Println("Number of transactions in block: ", len(hashes))
	if common.AttestationsEnabled() {
		logger.GetLogger().Printf("Attestations in block %d: %d embedded, %d counting, bonus q = %d/1000",
			newBlock.GetHeader().Height, len(newBlock.BaseBlock.Attestations), len(settlement.Payees), settlement.Q)
	}
	phase = time.Now()
	err = ProcessBlockPubKey(*newBlock, lastBlock)
	if err != nil {
		// A registration that could not read the registry wrote nothing
		// (AUD5-3A-1): a local fault, not a verdict on the block.
		if errors.Is(err, pubkeys.ErrRegistryRead) {
			return fmt.Errorf("%w at height %d: registering the block's keys: %v", ErrLocalStorage, newBlock.GetHeader().Height, err)
		}
		return err
	}
	tPubKeys = time.Since(phase)
	// Header signature already authenticated at the top of this function
	// (QWID-2026-07).
	phase = time.Now()
	err = merkleTrie.StoreTree(newBlock.GetHeader().Height)
	if err != nil {
		return err
	}
	refunds, err := ProcessBlockTransfers(*newBlock, lastBlock, settlement, merkleTrie)
	if err != nil {
		return err
	}
	newBlock.BlockFee -= refunds
	endOfBlockMaintenance(*newBlock, lastBlock)
	tProcess = time.Since(phase)
	phase = time.Now()
	// Archive bodies together. StoreBlock publishes their inclusion marks
	// atomically with the block and its canonical height index.
	batch := database.NewBatch()
	defer batch.Discard()
	for _, h := range hashes {
		key := append(common.TransactionPoolHashesDBPrefix[:], h.GetBytes()...)
		raw, err := database.MainDB.Get(key)
		if err != nil || len(raw) == 0 {
			return fmt.Errorf("%w: archiving transaction %x: missing pool body (%v)", ErrLocalStorage, h.GetBytes(), err)
		}
		batch.Put(append(common.TransactionDBPrefix[:], h.GetBytes()...), raw)
		batch.Delete(key)
	}
	if err := database.MainDB.CommitBatch(batch); err != nil {
		return fmt.Errorf("%w: archiving transaction bodies: %w", ErrLocalStorage, err)
	}
	for _, h := range hashes {
		transactionsPool.PoolsTx.RemoveTransactionByHash(h.GetBytes())
	}
	// Confirmed now: their solicited records have nothing left to keep
	// (stage 2C task 9 - bounds that bookkeeping by what is still pending).
	transactionsPool.PoolsTx.ForgetSolicitedBodies(hashes)
	tTxStore = time.Since(phase)
	// Success: sweep any in-memory pool remnants of this block (the loop above
	// already moved every transaction pool->confirmed; this is idempotent).
	RemoveAllTransactionsRelatedToBlock(*newBlock)
	// Delete the D0 bodies of the pool entries that left without inclusion
	// since the last block (audit 2026-12-04, D0 leak). Every caller holds
	// common.BlockMutex, so no other block application is reading D0 now;
	// inside a batch (sync, kept-suffix re-application) it waits for the
	// batch's end, as a later block of the batch may need such a body.
	// Pooled reveals that can no longer apply leave on every node (KEYS-12).
	afterBlockPoolCleanup(newBlock.GetHeader().Height)
	err = ProcessBlockEncryption(*newBlock, lastBlock)
	if err != nil {
		// Deliberately logged and not returned: the block itself is valid and has
		// already been applied, so the node must keep following the chain. What
		// failed is this node's own adoption of the new signature scheme — most
		// often because the wallet has no recovery phrase to derive the new key
		// from (see AddNewEncryptionToActiveWallet). Consequence: the node stays
		// in sync but cannot sign under the new scheme until the operator
		// restores the wallet.
		logger.GetLogger().Println("WALLET DID NOT ADOPT THE CHAIN'S NEW ENCRYPTION SCHEME — node keeps syncing "+
			"but cannot produce blocks or sign transactions under it; operator action required:", err)
	}
	return nil
}

// payBlockRewards distributes the minted amount using post-transaction stake.
// A payee whose stake has left contributes its portion to the producer.
func payBlockRewards(block Block, s AttestationSettlement) error {
	h := block.GetHeader()
	n, err := account.IntDelegatedAccountFromAddress(h.DelegatedAccount)
	if err != nil || n < 1 || n > 255 {
		return fmt.Errorf("invalid producer delegated account")
	}
	pct := int64(block.GetRewardPercentage())
	if pct < 0 || pct > 500 {
		return fmt.Errorf("invalid producer reward percentage %d", pct)
	}
	remaining := s.Minted
	for _, p := range s.Payees {
		if p.Pay < 0 || p.Pay > remaining || p.ID < 1 || p.ID > 255 {
			return fmt.Errorf("invalid attestation payout for delegated account %d", p.ID)
		}
		remaining -= p.Pay
	}
	if remaining < 0 {
		return fmt.Errorf("negative minted reward %d", s.Minted)
	}
	for _, p := range s.Payees {
		if account.GetDelegated(p.ID).Total == 0 {
			remaining += p.Pay
			continue
		}
		if err := account.DistributeReward(p.ID, p.Pay, h.Height); err != nil {
			return err
		}
	}
	return payProducerReward(n, h.OperatorAccount.ByteValue, remaining, pct, h.Height)
}

func payProducerReward(n int, operator [20]byte, amount, perMille, height int64) error {
	if account.GetDelegated(n).Total == 0 {
		return account.CreditReward(n, operator, amount, height)
	}
	cut, rest, err := account.RewardCut(amount, perMille)
	if err != nil {
		return err
	}
	if err := account.DistributeReward(n, rest, height); err != nil {
		return err
	}
	return account.CreditReward(n, operator, cut, height)
}
