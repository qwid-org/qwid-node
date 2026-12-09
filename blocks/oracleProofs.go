package blocks

import (
	"bytes"
	"errors"
	"fmt"
	"sort"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// oracleSubmission is the authenticated content of one validator's oracle nonce
// transaction: its height and the signed price. (RAND comes from RANDAO,
// S4-06; the nonce's former rand slot is ignored.)
type oracleSubmission struct {
	height int64
	price  int64
}

// oracleOptDataMinLen is the smallest OptData that carries oracle values:
// 8-byte height + 32-byte parent hash + 8-byte price + 8-byte rand.
const oracleOptDataMinLen = 8 + common.HashLength + 16

// verifiedDecoder decodes one embedded oracle proof and returns the decoded
// nonce transaction only if it deserializes and its signature verifies.
type verifiedDecoder func(proof []byte) (*transactionsDefinition.Transaction, error)

type oracleProofAuthorizer func(id int, sender common.Address) bool

// extractOracleSubmission pulls the delegated id and signed (height, price)
// out of a decoded oracle nonce transaction. It does not check the
// signature; that is the decoder's responsibility.
func extractOracleSubmission(tx *transactionsDefinition.Transaction) (uint8, oracleSubmission, error) {
	id, err := account.IntDelegatedAccountFromAddress(tx.TxData.Recipient)
	if err != nil || id <= 0 || id >= 256 {
		return 0, oracleSubmission{}, fmt.Errorf("oracle proof recipient is not a delegated account")
	}
	if tx.TxData.Amount != 0 {
		return 0, oracleSubmission{}, fmt.Errorf("oracle nonce transaction must have zero amount")
	}
	if len(tx.TxData.OptData) < oracleOptDataMinLen {
		return 0, oracleSubmission{}, fmt.Errorf("oracle nonce OptData too short: %d", len(tx.TxData.OptData))
	}
	o := tx.TxData.OptData[8+common.HashLength:]
	return uint8(id), oracleSubmission{
		height: tx.Height,
		price:  common.GetInt64FromByte(o[:8]),
	}, nil
}

// authenticateOracleProofs is the testable core: the decoder (which verifies
// signatures) is injected. It builds the set of authenticated submissions from
// the proofs and then confirms every embedded price triple is backed by one of
// them.
// counts says whether a proof's price counts (ProofCounts); one that does not
// stays embedded but is left out of the price data. nil counts every proof.
func authenticateOracleProofs(blockHeight int64, proofs [][]byte, priceData []byte, decode verifiedDecoder, counts func(*transactionsDefinition.Transaction) bool) error {
	subs := make(map[uint8]oracleSubmission)
	seen := make(map[uint8]bool)
	for _, pb := range proofs {
		tx, err := decode(pb)
		if err != nil {
			return err
		}
		// Freshness: the submission cannot be from the future and must be within
		// the oracle window, matching the block-side aggregation filter.
		if tx.Height > blockHeight || blockHeight > tx.Height+common.OraclesHeightDistance {
			return fmt.Errorf("oracle proof height %d not fresh for block %d", tx.Height, blockHeight)
		}
		id, sub, err := extractOracleSubmission(tx)
		if err != nil {
			return err
		}
		if seen[id] {
			return fmt.Errorf("duplicate oracle proof for delegated id %d", id)
		}
		seen[id] = true
		if counts != nil && !counts(tx) {
			continue // embedded, but its price does not count (second signature)
		}
		subs[id] = sub
	}
	if err := matchOracleData(subs, priceData); err != nil {
		return err
	}
	// S4-06: and nothing embedded may be left out. Without this a producer
	// could embed a proof (counting its signer's stake towards the 2/3) while
	// dropping the value it disliked from the median.
	if !bytes.Equal(priceData, encodeOracleData(subs)) {
		return fmt.Errorf("oracle data is not exactly the values of the embedded proofs")
	}
	return nil
}

// encodeOracleData is the canonical price data for a set of submissions:
// ascending delegated id, one (id, height, price) triple per non-zero price -
// the layout ParsePriceData reads and GeneratePriceData writes.
func encodeOracleData(subs map[uint8]oracleSubmission) (priceData []byte) {
	ids := make([]int, 0, len(subs))
	for id := range subs {
		ids = append(ids, int(id))
	}
	sort.Ints(ids)
	priceData = []byte{}
	for _, i := range ids {
		sub := subs[uint8(i)]
		if sub.price > 0 {
			priceData = append(priceData, uint8(i))
			priceData = append(priceData, common.GetByteInt64(sub.height)...)
			priceData = append(priceData, common.GetByteInt64(sub.price)...)
		}
	}
	return priceData
}

// oracleDataFromProofs derives the canonical price data from embedded proofs;
// the producer uses it so its data and proofs can never disagree.
func oracleDataFromProofs(proofs [][]byte, decode verifiedDecoder) (priceData []byte, err error) {
	subs := make(map[uint8]oracleSubmission)
	for _, pb := range proofs {
		tx, err := decode(pb)
		if err != nil {
			return nil, err
		}
		id, sub, err := extractOracleSubmission(tx)
		if err != nil {
			return nil, err
		}
		if _, dup := subs[id]; dup {
			return nil, fmt.Errorf("duplicate oracle proof for delegated id %d", id)
		}
		subs[id] = sub
	}
	return encodeOracleData(subs), nil
}

// OracleDataFromProofs is oracleDataFromProofs for proofs this node collected
// and verified on receipt.
func OracleDataFromProofs(proofs [][]byte) (priceData []byte, err error) {
	return oracleDataFromProofs(proofs, decodeProof)
}

// matchOracleData requires every (id, height, price) entry embedded in the
// block's price data to be backed by an authenticated submission with the
// identical id, height, and price. This is what stops a producer from putting
// fabricated oracle values (attributed to other validators) into a block.
func matchOracleData(subs map[uint8]oracleSubmission, priceData []byte) error {
	priceMap, _, _, err := oracles.ParsePriceData(priceData)
	if err != nil {
		return err
	}
	for id, po := range priceMap {
		sub, ok := subs[id]
		if !ok {
			return fmt.Errorf("price entry for delegated id %d has no signed proof", id)
		}
		if sub.height != po.Height || sub.price != po.Price {
			return fmt.Errorf("price entry for delegated id %d does not match its signed proof", id)
		}
	}
	return nil
}

// sigNamesAtProofHeight resolves the signature-scheme configuration recorded
// in the chain at the given height, using the in-memory blocks first. The
// final authentication runs in block application (VerifyStakeDependent, H1),
// after every ancestor is stored, so it always finds the stored block. Only
// the precheck of batched sync (CheckBaseBlock in the first pass) can meet a
// block of the same not-yet-stored batch; it falls back to the parent's
// config, and the apply pass decides.
func sigNamesAtProofHeight(height int64, lastBlock Block) (string, string, bool, bool, error) {
	// The vote for H is signed before H's replacement takes effect.
	if height > lastBlock.GetHeader().Height {
		return lastBlock.GetSigNames()
	}
	if height > 0 {
		if b, err := LoadBlock(height - 1); err == nil {
			return b.GetSigNames()
		}
	}
	return lastBlock.GetSigNames()
}

// proofPauseFlags are the pause flags an embedded oracle proof is verified
// under: the PRIMARY slot is paused when the containing block's parent pauses
// it, and the secondary slot never is.
//
// A primary pause is the chain's verdict that the scheme may be broken
// (schemeBroken). Verifying proofs with no pause gate at all let whoever can
// forge that scheme - and may produce a block - fabricate the nonces of the
// other validators after the pause: two thirds of the stake "voting" for any
// scheme change, un-pausing the broken scheme included, or any price (audit
// 2026-11-12 F-CONS-06). The parent's own header is read, so the verdict is
// the same on every node and in every mode, and a block that pauses the
// primary still counts the proofs signed before it.
//
// The secondary is not gated: its liveness is derived from the primary's
// (GetSigNames), and headers from the era when both schemes were live would
// read as a paused spare, re-judging the proofs of that era by today's rule -
// the chain once stopped exactly so.
func proofPauseFlags(lastBlock Block) (bool, bool) {
	enc1, err := FromBytesToEncryptionConfig(lastBlock.GetHeader().Encryption1, true)
	if err != nil {
		return false, false
	}
	return enc1.IsPaused, false
}

// ProofCounts reports whether a decoded proof's vote and price count in a
// block built on lastBlock.
//
//   - Pause gate (F-CONS-06): with the primary paused, a primary-signed proof
//     does not count.
//   - Second signature (audit 2026-11-14): with the primary live, a validator
//     holding an eligible spare key (pubkeys.SecondFactorKeysAsOf) counts only
//     when its nonce is signed with the primary AND carries a second
//     signature by one of those spare keys. A validator without one counts
//     with its single signature - after a replacement of the spare scheme
//     nobody holds an eligible key for a while, and the chain must keep its
//     price and its votes.
//
// A proof that does not count leaves its block valid; it is left out of the
// price and the vote tally - and, for an attestation, out of the bonus and
// the pay (stage 3E section 1.2).
func ProofCounts(tx *transactionsDefinition.Transaction, lastBlock Block) bool {
	return ProofCountsAsOf(tx, lastBlock, lastBlock.GetHeader().Height)
}

// ProofCountsAsOf is ProofCounts with the key registry read as of block asOf
// instead of lastBlock's height: the lottery evidence, which judges headers
// above our tip, reads it as of min(parent height, our height) (ruling R14).
// The pause flags and scheme names are lastBlock's either way.
func ProofCountsAsOf(tx *transactionsDefinition.Transaction, lastBlock Block, asOf int64) bool {
	primaryPaused, _ := proofPauseFlags(lastBlock)
	// The slot flag is exactly 0 or 1 (stage 3E section 5): no signature, or
	// another flag, counts nowhere.
	sigPrimary, ok := common.SignatureFlag(tx.GetSignature().GetBytes())
	if !ok {
		return false
	}
	if primaryPaused {
		return !sigPrimary
	}
	if !sigPrimary {
		return false
	}
	sigName, sigName2, _, _, err := lastBlock.GetSigNames()
	if err != nil {
		return false
	}
	len2, err := oqs.PubKeyLength(sigName2)
	if err != nil {
		return true // no known spare scheme: no second factor to require
	}
	eligible, err := pubkeys.SecondFactorKeysAsOf(tx.GetSenderAddress(), false, len2, asOf)
	// A failed read decides nothing about the proof - it changes the price
	// and the vote tallies: a local fault (AUD5-3A-2).
	transactionsDefinition.RaiseRegistryFault(err)
	if err != nil {
		return false
	}
	if len(eligible) == 0 {
		return true
	}
	sig2, msg, ok := transactionsDefinition.NonceSecondSignature(*tx)
	if !ok || len(sig2) < 2 || sig2[0] != 1 {
		return false
	}
	for _, pk := range eligible {
		if wallet.Verify(msg, sig2, pk.GetBytes(), sigName, sigName2, false, false) {
			return true
		}
	}
	return false
}

// filterPausedProofs drops the proofs a block built on lastBlock must not
// carry under proofPauseFlags, so a producer never builds a block validators
// reject.
func filterPausedProofs(proofs [][]byte, lastBlock Block) [][]byte {
	out := make([][]byte, 0, len(proofs))
	for _, pb := range proofs {
		tx, err := decodeProof(pb)
		if err != nil || !ProofCounts(tx, lastBlock) {
			continue
		}
		out = append(out, pb)
	}
	return out
}

// AuthenticateOracleProofs verifies every oracle proof embedded in newBlock
// against the key registry as of block asOf and requires the block's price
// data to be exactly the values of the proofs that count (ProofCounts, as of
// lastBlock). Block validation passes asOf = lastBlock's height. The binding
// verdict is the one of block application (VerifyStakeDependent), where the
// registry holds exactly the parent's keys and scheme breaks (audit
// 2026-12-04 H1); CheckBaseBlock runs it too, as a precheck that, in batched
// sync, sees the registry from before the batch.
func AuthenticateOracleProofs(newBlock, lastBlock Block, asOf int64) error {
	if err := oracleProofBudgetError(newBlock.BaseBlock.OracleProofs); err != nil {
		return err
	}
	blockHeight := newBlock.GetHeader().Height
	// Resolving a config re-validates the scheme against liboqs (a keypair
	// generation), so cache it per height for the duration of this block check —
	// proofs cluster on a handful of heights.
	type sigNames struct {
		sigName, sigName2   string
		isPaused, isPaused2 bool
	}
	cache := map[int64]sigNames{}
	counts := func(tx *transactionsDefinition.Transaction) bool { return ProofCounts(tx, lastBlock) }
	return authenticateOracleProofs(blockHeight, newBlock.BaseBlock.OracleProofs, newBlock.BaseBlock.PriceOracleData, func(pb []byte) (*transactionsDefinition.Transaction, error) {
		var tx transactionsDefinition.Transaction
		decoded, _, err := tx.GetFromBytes(pb)
		if err != nil {
			return nil, fmt.Errorf("cannot decode oracle proof: %w", err)
		}
		names, ok := cache[decoded.Height]
		if !ok {
			sigName, sigName2, isPaused, isPaused2, err := sigNamesAtProofHeight(decoded.Height, lastBlock)
			if err != nil {
				return nil, fmt.Errorf("cannot resolve signature schemes for oracle proof at height %d: %w", decoded.Height, err)
			}
			names = sigNames{sigName, sigName2, isPaused, isPaused2}
			cache[decoded.Height] = names
		}
		isPaused, isPaused2 := proofPauseFlags(lastBlock)
		if !decoded.VerifyNonceAsOf(names.sigName, names.sigName2, isPaused, isPaused2, asOf) {
			return nil, fmt.Errorf("oracle proof signature verification failed")
		}
		return &decoded, nil
	}, counts)
}

// authorizeOracleProofSigners binds every delegated id named by a proof to the
// operational account selected by the staking snapshot. Signature validity is
// checked separately by AuthenticateOracleProofs; keeping this check in the
// stake-dependent phase makes it use the parent state during block application.
func authorizeOracleProofSigners(proofs [][]byte, decode verifiedDecoder, authorize oracleProofAuthorizer) error {
	for _, pb := range proofs {
		tx, err := decode(pb)
		if err != nil {
			return err
		}
		id, _, err := extractOracleSubmission(tx)
		if err != nil {
			return err
		}
		if !authorize(int(id), tx.GetSenderAddress()) {
			return fmt.Errorf("oracle proof signer is not the authorized operator for delegated id %d", id)
		}
	}
	return nil
}

// operatorOfBlockAt authorises the operator of an account for the block at
// height (account.OperatorAt, stage 2C) in the live staking state, read once
// (one view) when it is made.
func operatorOfBlockAt(height int64) oracleProofAuthorizer {
	return operatorIn(account.LiveView(height))
}

// operatorIn authorises the eligible operator of an account in view.
func operatorIn(view *account.DelegatedView) oracleProofAuthorizer {
	return view.IsTop128StakingNode
}

// AuthorizeOracleProofSigners validates proof authority against view, the
// parent's staking state for the proof-carrying block's height.
func AuthorizeOracleProofSigners(view *account.DelegatedView, proofs [][]byte) error {
	return authorizeOracleProofSigners(proofs, func(pb []byte) (*transactionsDefinition.Transaction, error) {
		var tx transactionsDefinition.Transaction
		decoded, rest, err := tx.GetFromBytes(pb)
		if err != nil {
			return nil, fmt.Errorf("cannot decode oracle proof for authorization: %w", err)
		}
		if len(rest) != 0 {
			return nil, fmt.Errorf("oracle proof has %d trailing bytes", len(rest))
		}
		return &decoded, nil
	}, operatorIn(view))
}

// AuthorizedOracleProofs keeps the proofs whose signer is, in the current
// staking snapshot, the operator of the delegated account they name - the
// rule validators apply in AuthorizeOracleProofSigners. A producer must
// filter by it: a proof stays in the store for OraclesHeightDistance blocks,
// and if a stake change hands its delegated account to another operator
// meanwhile, the block carrying it is rejected. Every candidate then carries
// the same stale proof, no block is accepted, the height never moves on, and
// the proof never ages out - the chain halts for good.
//
// A stored proof is also re-verified against the parent's key registry
// (audit 2026-12-04 H1b): one signed before the parent superseded or voided
// its signer's key still decodes and names an authorised signer, but every
// validator rejects it (AuthenticateOracleProofs, asOf = the parent).
//
// And a proof must name the candidate's ancestry (GENESIS-03,
// ProofAncestryRefusal): one built on a block our chain has since replaced
// would get the candidate refused.
//
// A failed read of the key registry while filtering (AUD5-3A-2) keeps no
// proof: the candidate carries none rather than one this node could not
// judge, and the fault is logged at most once a minute.
func AuthorizedOracleProofs(proofs [][]byte, lastBlock Block) (kept [][]byte) {
	return AuthorizedOracleProofsOn(account.LiveView(lastBlock.GetHeader().Height+1), proofs, lastBlock)
}

// AuthorizedOracleProofsOn is AuthorizedOracleProofs judging the signers on
// view, the parent's staking state for the candidate's height (a producer
// builds one view per candidate, stage 3E section 2).
func AuthorizedOracleProofsOn(view *account.DelegatedView, proofs [][]byte, lastBlock Block) (kept [][]byte) {
	if err := GuardLocalFault(func() { kept = authorizedOracleProofs(view, proofs, lastBlock) }); err != nil {
		noteProducerFilterFault(len(proofs), "oracle proof(s)", err)
		return [][]byte{}
	}
	return kept
}

func authorizedOracleProofs(view *account.DelegatedView, proofs [][]byte, lastBlock Block) [][]byte {
	authorized := filterAuthorizedOracleProofs(filterPausedProofs(filterProofsVerifiedAtParent(filterProofsOnAncestry(proofs, lastBlock), lastBlock), lastBlock), decodeProof, operatorIn(view))
	type ranked struct {
		proof []byte
		id    int
		stake int64
	}
	ranks := make([]ranked, 0, len(authorized))
	for _, pb := range authorized {
		tx, err := decodeProof(pb)
		if err != nil {
			continue
		}
		id, _, err := extractOracleSubmission(tx)
		if err != nil {
			continue
		}
		ranks = append(ranks, ranked{pb, int(id), view.Matured(int(id))})
	}
	sort.Slice(ranks, func(i, j int) bool {
		a, b := ranks[i], ranks[j]
		if a.stake != b.stake {
			return a.stake > b.stake
		}
		if a.id != b.id {
			return a.id < b.id
		}
		return bytes.Compare(a.proof, b.proof) < 0
	})
	for i, c := range ranks {
		authorized[i] = c.proof
	}
	return FitOracleProofs(authorized[:len(ranks)])
}

// ErrProofAncestorUnknown: the block an oracle proof names as its parent
// could not be read to compare. Only the CheckBaseBlock precheck may skip such
// a proof; where the binding check runs it is a refusal.
var ErrProofAncestorUnknown = errors.New("the ancestor an oracle proof names is not available")

// ProofAncestryRefusal (GENESIS-03, consensus from genesis): a validator
// nonce embedded in containing as an oracle proof must name, as its parent
// (OptData[8:40]), containing's ancestor at proof.Height-1. Without it a
// producer could embed nonces built on another branch - their votes and
// prices counting in a chain their signers never saw. A proof for
// containing's own height names its parent, read from containing's header;
// an older one names a block read through ancestorHash, which reports
// ok=false when that block is not available (ErrProofAncestorUnknown).
// proof.Height < 1 is refused: there is no block below the genesis.
//
// Attestations need no such rule: they are already bound to the parent -
// a nonce for the block's own height naming its PreviousHash
// (freshNonceAccountOf).
func ProofAncestryRefusal(proof transactionsDefinition.Transaction, containing Block, ancestorHash func(height int64) ([]byte, bool)) error {
	h := containing.GetHeader().Height
	if proof.Height < 1 {
		return fmt.Errorf("oracle proof at height %d names no ancestor", proof.Height)
	}
	if proof.Height > h {
		return fmt.Errorf("oracle proof at height %d is above its block %d", proof.Height, h)
	}
	opt := proof.TxData.OptData
	if len(opt) < 8+common.HashLength {
		return fmt.Errorf("oracle proof carries no parent hash")
	}
	named := opt[8 : 8+common.HashLength]
	at := proof.Height - 1
	var want []byte
	if at == h-1 {
		want = containing.GetHeader().PreviousHash.GetBytes()
	} else {
		got, ok := ancestorHash(at)
		if !ok {
			return fmt.Errorf("%w: height %d", ErrProofAncestorUnknown, at)
		}
		want = got
	}
	if !bytes.Equal(named, want) {
		return fmt.Errorf("oracle proof at height %d names %x as its parent, not the block's ancestor %x",
			proof.Height, named[:8], want[:min(8, len(want))])
	}
	return nil
}

// storedAncestors reads the block hash at a height of our stored chain, for
// heights up to top. Where it is used, the stored blocks at and below top are
// the containing block's ancestors: the parent is stored at top (block
// application, kept-suffix re-application, the fork gate, the producer) or top
// is our tip, on which a sync batch builds (the precheck). Blocks only enter
// the by-height index linked to the one below, and a rewind removes those
// above its target before another branch is stored, so the index never mixes
// branches below top. A record above top - left by an abandoned branch, or a
// block of a batch not stored yet - is never read.
//
// The lookup remembers each height's answer, found or not: one check or
// producer filter call meets thousands of proofs but at most
// OraclesHeightDistance distinct heights, and takes a fresh lookup each time.
// Not safe for concurrent use.
func storedAncestors(top int64) func(int64) ([]byte, bool) {
	type answer struct {
		hash []byte
		ok   bool
	}
	memo := map[int64]answer{}
	return func(height int64) ([]byte, bool) {
		if height < 0 || height > top {
			return nil, false
		}
		if a, seen := memo[height]; seen {
			return a.hash, a.ok
		}
		hb, err := loadAncestorHash(height)
		a := answer{hb, err == nil && len(hb) == common.HashLength}
		if !a.ok {
			a.hash = nil
		}
		memo[height] = a
		return a.hash, a.ok
	}
}

// loadAncestorHash is the stored-chain read behind storedAncestors (a seam
// for tests).
var loadAncestorHash = LoadHashOfBlock

// proofAncestryError applies ProofAncestryRefusal to every proof embedded in
// newBlock. skipUnknown is the precheck's mode: a proof whose ancestor cannot
// be read is passed over, unlogged and charging nobody; the binding check
// (block application) decides it.
func proofAncestryError(newBlock Block, ancestorHash func(int64) ([]byte, bool), skipUnknown bool) error {
	for _, pb := range newBlock.BaseBlock.OracleProofs {
		tx, err := decodeProof(pb)
		if err != nil {
			return err
		}
		if err := ProofAncestryRefusal(*tx, newBlock, ancestorHash); err != nil {
			if skipUnknown && errors.Is(err, ErrProofAncestorUnknown) {
				continue
			}
			return err
		}
	}
	return nil
}

// verifyProofAncestry is the binding GENESIS-03 check, in block application
// (VerifyStakeDependent): the parent is stored, so is every ancestor, and one
// that cannot be read refuses the block.
func verifyProofAncestry(newBlock, lastBlock Block) error {
	return proofAncestryError(newBlock, storedAncestors(lastBlock.GetHeader().Height), false)
}

// precheckProofAncestry is CheckBaseBlock's run of the rule. In a sync batch
// the parent and the blocks between it and our tip are not stored yet: only
// what our stored chain holds up to our height is read, and a proof naming a
// block above it is skipped - the apply pass decides. A hash that is found and
// differs is refused. On every other path (live, fork gate, kept suffix) the
// parent is stored and our height is at least its height, so every ancestor is
// found and this is the binding check.
func precheckProofAncestry(newBlock, lastBlock Block) error {
	top := min(lastBlock.GetHeader().Height, common.GetHeight())
	return proofAncestryError(newBlock, storedAncestors(top), true)
}

// filterProofsOnAncestry keeps the proofs a child of lastBlock may embed under
// ProofAncestryRefusal, read as verifyProofAncestry reads them.
func filterProofsOnAncestry(proofs [][]byte, lastBlock Block) [][]byte {
	child := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{
		Height:       lastBlock.GetHeader().Height + 1,
		PreviousHash: lastBlock.GetBlockHash(),
	}}}
	ancestors := storedAncestors(lastBlock.GetHeader().Height)
	out := make([][]byte, 0, len(proofs))
	for _, pb := range proofs {
		tx, err := decodeProof(pb)
		if err != nil || ProofAncestryRefusal(*tx, child, ancestors) != nil {
			continue
		}
		out = append(out, pb)
	}
	return out
}

// filterProofsVerifiedAtParent keeps the stored oracle proofs whose signature
// verifies against the key registry as of lastBlock, under the scheme
// configuration AuthenticateOracleProofs uses for a child of lastBlock (the
// candidate carries its parent's configuration).
func filterProofsVerifiedAtParent(proofs [][]byte, lastBlock Block) [][]byte {
	asOf := lastBlock.GetHeader().Height
	isPaused, isPaused2 := proofPauseFlags(lastBlock)
	out := make([][]byte, 0, len(proofs))
	for _, pb := range proofs {
		tx, err := decodeProof(pb)
		if err != nil {
			continue
		}
		sigName, sigName2, _, _, err := sigNamesAtProofHeight(tx.Height, lastBlock)
		if err != nil || !tx.VerifyNonceAsOf(sigName, sigName2, isPaused, isPaused2, asOf) {
			logger.GetLogger().Println("leaving out an oracle proof whose signature does not verify against the parent's key registry")
			continue
		}
		out = append(out, pb)
	}
	return out
}

// FitOracleProofs keeps proofs, in order, while their encoding fits
// common.MaxOracleProofBudgetBytes, so the block carrying them fits the nonce
// topic it is broadcast on (common.MaxMsgSizeNonce), and leaves out a proof
// above MaxOracleProofSize (GENESIS-04). Leaving a proof out is always
// allowed: the price data lists exactly the embedded proofs.
func FitOracleProofs(proofs [][]byte) [][]byte {
	used := int64(4) // the count prefix
	out := make([][]byte, 0, len(proofs))
	for _, pb := range proofs {
		if len(pb) > MaxOracleProofSize {
			logger.GetLogger().Println("leaving out an oracle proof larger than MaxOracleProofSize")
			continue
		}
		need := int64(len(pb)) + 4
		if used+need > int64(common.MaxOracleProofBudgetBytes) {
			logger.GetLogger().Println("leaving out an oracle proof: the block's proof budget is full")
			continue
		}
		used += need
		out = append(out, pb)
	}
	return out
}

// oracleProofBudgetError is the consensus rule behind FitOracleProofs (audit
// 2026-11-15): a block's encoded oracle proofs - count prefix and each
// length-prefixed proof - must fit common.MaxOracleProofBudgetBytes, so every
// valid block fits the nonce topic it is broadcast on. Each proof must also
// be at most MaxOracleProofSize (GENESIS-04), the limit the block decoder
// applies, so a block's validity does not depend on whether it was decoded.
// Checked before any proof is decoded or verified.
func oracleProofBudgetError(proofs [][]byte) error {
	used := int64(4)
	for i, pb := range proofs {
		if len(pb) > MaxOracleProofSize {
			return fmt.Errorf("oracle proof %d takes %d bytes, over MaxOracleProofSize %d", i, len(pb), MaxOracleProofSize)
		}
		used += int64(len(pb)) + 4
	}
	if used > int64(common.MaxOracleProofBudgetBytes) {
		return fmt.Errorf("oracle proofs take %d bytes, over the block's budget of %d", used, common.MaxOracleProofBudgetBytes)
	}
	return nil
}

func filterAuthorizedOracleProofs(proofs [][]byte, decode verifiedDecoder, authorize oracleProofAuthorizer) [][]byte {
	out := make([][]byte, 0, len(proofs))
	for _, pb := range proofs {
		tx, err := decode(pb)
		if err != nil {
			continue
		}
		id, _, err := extractOracleSubmission(tx)
		if err != nil {
			continue
		}
		if !authorize(int(id), tx.GetSenderAddress()) {
			logger.GetLogger().Println("leaving out the oracle proof of delegated account", id,
				"- its signer no longer operates it")
			continue
		}
		out = append(out, pb)
	}
	return out
}
