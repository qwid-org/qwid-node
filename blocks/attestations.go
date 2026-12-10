package blocks

import (
	"bytes"
	"fmt"
	"math/bits"
	"sort"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Attestations (stage 3E design section 1, which supersedes
// docs/SPEC_attestation_difficulty.md).
//
// An attestation is an ordinary validator nonce - the same shape, signed by
// the operator of a delegated account - sent by an operator who cannot
// produce: its account is outside the top 128 or below the node minimum.
// A block embeds them in BaseBlock.Attestations. Those that count
// (ProofCounts) weigh by their accounts' matured stake: together, A of all
// eligible matured stake E_all, they ease the block's lottery threshold by
// q = A x 1000 / E_all thousandths (validProofWithBonus), and each is paid
// its account's share of the attestation part of the reward, pro rata over
// all attester stake E_att. Splitting stake over many accounts buys neither
// odds nor pay. Attestations never count towards the price or the
// signature-scheme votes. One function decides the counting set, q and the
// pay (settle, through BindAttestations / SettleAttestations /
// CandidateSettlement), for block application, the live refusal and the
// producer alike; every input is the parent's staking state, read through
// one view, before the block's transactions apply.

// freshNonceAccountOf returns the delegated account of a nonce built on the
// parent of a block at height - its Height is height and it names the
// parent's hash - and whether it is such a nonce.
func freshNonceAccountOf(tx *transactionsDefinition.Transaction, height int64, parentHash common.Hash) (int, bool) {
	if tx.Height != height {
		return 0, false
	}
	opt := tx.TxData.OptData
	if len(opt) < 8+common.HashLength || !bytes.Equal(opt[8:8+common.HashLength], parentHash.GetBytes()) {
		return 0, false
	}
	id, err := common.GetIDFromDelegatedAccountAddress(tx.TxData.Recipient)
	if err != nil || id <= 0 || id > 255 {
		return 0, false
	}
	return int(id), true
}

// primarySigned reports whether tx is NOT a valid secondary-slot signature:
// signed in the primary slot, unsigned, or under a flag other than 0 or 1
// (common.SignatureFlag, stage 3E section 5) - what a paused primary leaves
// out.
func primarySigned(tx *transactionsDefinition.Transaction) bool {
	primary, ok := common.SignatureFlag(tx.GetSignature().GetBytes())
	return !ok || primary
}

// attestationBudgetError: a block's encoded attestations must fit
// common.MaxAttestationBudgetBytes, like the oracle proofs their budget
// (oracleProofBudgetError). Checked before anything is decoded.
func attestationBudgetError(atts [][]byte) error {
	used := int64(4)
	for _, pb := range atts {
		used += int64(len(pb)) + 4
	}
	if used > int64(common.MaxAttestationBudgetBytes) {
		return fmt.Errorf("attestations take %d bytes, over the block's budget of %d", used, common.MaxAttestationBudgetBytes)
	}
	return nil
}

// AuthenticateAttestations checks a block's attestations without the staking
// state (rules A1-A3 and A5 of the spec): within the budget, each one a
// signed nonce of a live scheme for this block's height and parent, one per
// delegated account, none for the producer's own account. Any failure makes
// the block invalid - the settlement relies on it. Signatures are verified
// against the key registry as of block asOf - the parent's height in block
// validation; the binding run is the one of block application (H1, see
// AuthenticateOracleProofs).
func AuthenticateAttestations(newBlock, lastBlock Block, asOf int64) error {
	atts := newBlock.BaseBlock.Attestations
	if len(atts) == 0 {
		return nil
	}
	if !common.AttestationsEnabled() {
		return fmt.Errorf("attestations are switched off but the block carries %d", len(atts))
	}
	// H3: the reward is split into AttestationSlots parts; more attestations
	// than slots would mint more than the reward.
	if int64(len(atts)) > common.AttestationSlots {
		return fmt.Errorf("block carries %d attestations but the chain has %d slots", len(atts), common.AttestationSlots)
	}
	if err := attestationBudgetError(atts); err != nil {
		return err
	}
	h := newBlock.GetHeader()
	producer, err := common.GetIDFromDelegatedAccountAddress(h.DelegatedAccount)
	if err != nil {
		return fmt.Errorf("block names no delegated account: %w", err)
	}
	sigName, sigName2, err := AttestationSchemeNames(h.Encryption1, h.Encryption2, lastBlock)
	if err != nil {
		return fmt.Errorf("cannot resolve signature schemes for attestations: %w", err)
	}
	isPaused, isPaused2 := proofPauseFlags(lastBlock)
	seen := map[int]struct{}{}
	for i, pb := range atts {
		tx, err := decodeProof(pb)
		if err != nil {
			return fmt.Errorf("attestation %d: %w", i, err)
		}
		id, ok := freshNonceAccountOf(tx, h.Height, h.PreviousHash)
		if !ok {
			return fmt.Errorf("attestation %d is not a nonce for height %d on this block's parent", i, h.Height)
		}
		if id == int(producer) {
			return fmt.Errorf("attestation %d is for the producer's own account", i)
		}
		if _, dup := seen[id]; dup {
			return fmt.Errorf("attestation %d repeats delegated account %d", i, id)
		}
		seen[id] = struct{}{}
		if !tx.VerifyNonceAsOf(sigName, sigName2, isPaused, isPaused2, asOf) {
			return fmt.Errorf("attestation %d signature verification failed", i)
		}
	}
	return nil
}

// AttestationSchemeNames is the one rule for the scheme names an attestation
// is verified under in a child of parent whose header carries the slot
// configs enc1 and enc2 (fix plan 03, R4-CONSENSUS-01 (a)): the child's own
// names, decoded as Block.GetSigNames decodes them - the rule validators
// apply today (AuthenticateAttestations), the producer's selection
// (AuthorizedAttestations, with the candidate's slots) and the lottery
// evidence. parent is unused until the next reset, where the rule becomes
// the parent's names (plan 03 (b), a validity change).
func AttestationSchemeNames(enc1, enc2 []byte, parent Block) (sigName, sigName2 string, err error) {
	child := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Encryption1: enc1, Encryption2: enc2}}}
	sigName, sigName2, _, _, err = child.GetSigNames()
	return sigName, sigName2, err
}

// AuthorizeAttestationSigners checks rule A4 against view, the parent's
// staking state for the attesting block's height: every attestation is
// signed by the attester of the account it names (account.IsAttester).
func AuthorizeAttestationSigners(view *account.DelegatedView, atts [][]byte) error {
	for i, pb := range atts {
		tx, err := decodeProof(pb)
		if err != nil {
			return fmt.Errorf("attestation %d: %w", i, err)
		}
		id, err := common.GetIDFromDelegatedAccountAddress(tx.TxData.Recipient)
		if err != nil || id <= 0 || id > 255 {
			return fmt.Errorf("attestation %d names no delegated account", i)
		}
		if !view.IsAttester(int(id), tx.GetSenderAddress()) {
			return fmt.Errorf("attestation %d is not signed by the attester of delegated account %d", i, id)
		}
	}
	return nil
}

// AuthorizedAttestations is the producer's selection (stage 3E section 1.6):
// of the stored nonces, the attestations a block at height on lastBlock,
// produced for delegated account producerID, carries. It keeps those the
// validator rules accept - verified as of the parent, fresh, not the
// producer's, one per delegated account (the first stored), signed by the
// account's attester (view.IsAttester) - and that count (ProofCounts), sorts
// them by their account's matured stake, heaviest first, then by delegated
// id, and takes them in that order while fewer than AttestationSlots are
// taken and the encoding fits MaxAttestationBudgetBytes (one that does not
// fit is skipped, the next tried). view is the parent's staking state for
// height (the producer builds one view per candidate); a view of another
// height selects nothing. enc1 and enc2 are the candidate's header slots:
// signatures are verified under AttestationSchemeNames of them, the names
// validators verify the block's attestations under (fix plan 03 (a)) - at a
// spare replacement they differ from the parent's.
//
// A failed read of the key registry while selecting (AUD5-3A-2) keeps no
// attestation: the candidate carries none rather than one this node could not
// judge, and the fault is logged at most once a minute.
func AuthorizedAttestations(view *account.DelegatedView, atts [][]byte, lastBlock Block, height int64, producerID int, enc1, enc2 []byte) (kept [][]byte) {
	if err := GuardLocalFault(func() { kept = authorizedAttestations(view, atts, lastBlock, height, producerID, enc1, enc2) }); err != nil {
		noteProducerFilterFault(len(atts), "attestation(s)", err)
		return [][]byte{}
	}
	return kept
}

func authorizedAttestations(view *account.DelegatedView, atts [][]byte, lastBlock Block, height int64, producerID int, enc1, enc2 []byte) [][]byte {
	if !common.AttestationsEnabled() || view == nil || view.Height() != height {
		return nil
	}
	primaryPaused, isPaused2 := proofPauseFlags(lastBlock)
	// H1b: re-verify each stored nonce against the parent's key registry, as
	// AuthenticateAttestations will - a key the parent superseded or voided
	// would otherwise get every candidate rejected - and under the names it
	// will use: the candidate's (fix plan 03 (a)).
	sigName, sigName2, serr := AttestationSchemeNames(enc1, enc2, lastBlock)
	if serr != nil {
		return nil
	}
	asOf := lastBlock.GetHeader().Height
	type candidate struct {
		id int
		pb []byte
	}
	seen := map[int]struct{}{}
	cands := make([]candidate, 0, len(atts))
	for _, pb := range atts {
		tx, err := decodeProof(pb)
		if err != nil || (primaryPaused && primarySigned(tx)) {
			continue
		}
		id, ok := freshNonceAccountOf(tx, height, lastBlock.GetBlockHash())
		if !ok || id == producerID {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		if !view.IsAttester(id, tx.GetSenderAddress()) {
			continue
		}
		if !tx.VerifyNonceAsOf(sigName, sigName2, primaryPaused, isPaused2, asOf) {
			continue
		}
		// Only an attestation that counts weighs and is paid; one that does
		// not would take a slot and its budget for nothing.
		if !ProofCounts(tx, lastBlock) {
			continue
		}
		seen[id] = struct{}{}
		cands = append(cands, candidate{id: id, pb: pb})
	}
	sort.SliceStable(cands, func(i, j int) bool {
		mi, mj := view.Matured(cands[i].id), view.Matured(cands[j].id)
		if mi != mj {
			return mi > mj
		}
		return cands[i].id < cands[j].id
	})
	used := int64(4)
	out := make([][]byte, 0, len(cands))
	for _, c := range cands {
		if int64(len(out)) >= common.AttestationSlots {
			break
		}
		need := int64(len(c.pb)) + 4
		if used+need > int64(common.MaxAttestationBudgetBytes) {
			continue
		}
		used += need
		out = append(out, c.pb)
	}
	return out
}

// AttestationPayee is one counting attestation of a block: its delegated
// account, its signer (the account's operator) and what the block pays it.
type AttestationPayee struct {
	ID     int
	Signer [common.AddressLength]byte
	Pay    int64
}

// AttestationSettlement is what a block's attestations decide (stage 3E
// section 1.5): the lottery bonus Q (0..AttestationBonusResolution), the
// counting attestations with their pay, in block order, and what the block
// mints - the producer's share plus the pay. The supply check, the payment
// and the producer's supply line all use it; nothing recomputes it from a
// staking read after the block's transactions.
type AttestationSettlement struct {
	Q      int64
	Payees []AttestationPayee
	Minted int64
}

// BindAttestations is the binding judgement of a block's attestations in
// block application: AuthenticateAttestations against the parent's key
// registry (A1-A3, A5), rule A4 on view (every signer the attester of the
// account it names) and the settlement. view is the parent's staking state
// for bl's height.
func BindAttestations(view *account.DelegatedView, bl, parent Block) (AttestationSettlement, error) {
	if err := AuthenticateAttestations(bl, parent, parent.GetHeader().Height); err != nil {
		return AttestationSettlement{}, fmt.Errorf("attestation authentication fails: %w", err)
	}
	return SettleAttestations(view, bl, parent)
}

// SettleAttestations is BindAttestations without the signature
// authentication, for a block CheckBaseBlock already authenticated on the
// same parent (the live refusal) and for the producer's candidate, whose
// attestations AuthorizedAttestations verified: rule A4 on view, then the
// settlement.
func SettleAttestations(view *account.DelegatedView, bl, parent Block) (AttestationSettlement, error) {
	if view == nil || view.Height() != bl.GetHeader().Height {
		return AttestationSettlement{}, fmt.Errorf("%w: the staking view is for height %d, the block is at %d",
			ErrLocalStorage, view.Height(), bl.GetHeader().Height)
	}
	if err := AuthorizeAttestationSigners(view, bl.BaseBlock.Attestations); err != nil {
		return AttestationSettlement{}, fmt.Errorf("attestation authorization fails: %w", err)
	}
	return settle(view, bl.BaseBlock.Attestations, parent, account.GetReward(parent.GetBlockSupply()))
}

// CandidateSettlement is the settlement of the block a producer for
// delegated would build at height on lastBlock carrying atts - what
// WinningSecond and the supply line need before the block exists. Validators
// settle the built block with BindAttestations to the same value.
//
// A failed read of the key registry (ProofCounts) is returned wrapped in
// ErrLocalStorage: the producer builds nothing that round.
func CandidateSettlement(view *account.DelegatedView, lastBlock Block, height int64, delegated common.Address, atts [][]byte) (s AttestationSettlement, err error) {
	bl := Block{BaseBlock: BaseBlock{
		BaseHeader:   BaseHeader{Height: height, PreviousHash: lastBlock.GetBlockHash(), DelegatedAccount: delegated},
		Attestations: atts,
	}}
	if gerr := GuardLocalFault(func() { s, err = SettleAttestations(view, bl, lastBlock) }); gerr != nil {
		return AttestationSettlement{}, gerr
	}
	return s, err
}

// NoAttestationSettlement is the settlement of a block on parent that
// carries no attestation: no bonus, nobody but the producer paid; with
// attestations on the block mints the producer's share only, off the whole
// reward.
func NoAttestationSettlement(parent Block) AttestationSettlement {
	return noAttestations(account.GetReward(parent.GetBlockSupply()))
}

// GenesisSettlement is the genesis block's: it mints reward, all of it the
// producer's.
func GenesisSettlement(reward int64) AttestationSettlement {
	return AttestationSettlement{Minted: reward}
}

func noAttestations(reward int64) AttestationSettlement {
	if !common.AttestationsEnabled() {
		return AttestationSettlement{Minted: reward}
	}
	return AttestationSettlement{Minted: producerShare(reward)}
}

// producerShare is Pp = R x AttestationProducerPerMille / 1000.
func producerShare(reward int64) int64 {
	return reward * common.AttestationProducerPerMille / 1000
}

// settle decides, for the attestations atts of a block on parent minting
// reward R, judged on view (the parent's staking state for the block's
// height): the counting set C - the attestations ProofCounts accepts - the
// bonus q from A, their accounts' matured stake, over E_all, and each one's
// pay floor(S x m / E_att), S = R - Pp. Integers only, 128-bit
// intermediates (stage 3E Global Constraints). The attestations have passed
// A1-A5 and A4 (one per account, none the producer's, each signed by its
// account's attester); settle relies on it.
func settle(view *account.DelegatedView, atts [][]byte, parent Block, reward int64) (AttestationSettlement, error) {
	if !common.AttestationsEnabled() || len(atts) == 0 {
		return noAttestations(reward), nil
	}
	pp := producerShare(reward)
	share := reward - pp
	eAtt := view.EAtt()
	out := AttestationSettlement{Minted: pp}
	a := int64(0)
	for i, pb := range atts {
		tx, err := decodeProof(pb)
		if err != nil {
			return AttestationSettlement{}, fmt.Errorf("attestation %d: %w", i, err)
		}
		if !ProofCounts(tx, parent) {
			continue
		}
		id, err := common.GetIDFromDelegatedAccountAddress(tx.TxData.Recipient)
		if err != nil || id <= 0 || id > 255 {
			return AttestationSettlement{}, fmt.Errorf("attestation %d names no delegated account", i)
		}
		m := view.Matured(int(id))
		a += m
		pay := attestationPay(share, m, eAtt)
		out.Payees = append(out.Payees, AttestationPayee{ID: int(id), Signer: tx.GetSenderAddress().ByteValue, Pay: pay})
		out.Minted += pay
	}
	if len(out.Payees) > 0 {
		out.Q = attestationBonus(a, view.EAll())
	}
	return out, nil
}

// attestationBonus is q (stage 3E section 1.3): min(1000, A x 1000 / E_all),
// floored, 0 when E_all <= 0. The product is taken in 128 bits and divided
// only when it is below E_all x 2^64, else q is 1000; A <= E_att <= E_all
// holds for every real view, the clamp only guards.
func attestationBonus(a, eAll int64) int64 {
	if a <= 0 || eAll <= 0 {
		return 0
	}
	hi, lo := bits.Mul64(uint64(a), uint64(common.AttestationBonusResolution))
	if hi >= uint64(eAll) {
		return common.AttestationBonusResolution
	}
	quo, _ := bits.Div64(hi, lo, uint64(eAll))
	if quo > uint64(common.AttestationBonusResolution) {
		return common.AttestationBonusResolution
	}
	return int64(quo)
}

// attestationPay is floor(share x m / eAtt) (stage 3E section 1.4), in 128
// bits; 0 when nothing can be paid. m <= eAtt for every attester of a real
// view, so the quotient fits; a larger m is clamped to eAtt.
func attestationPay(share, m, eAtt int64) int64 {
	if share <= 0 || m <= 0 || eAtt <= 0 {
		return 0
	}
	if m > eAtt {
		m = eAtt
	}
	hi, lo := bits.Mul64(uint64(share), uint64(m))
	quo, _ := bits.Div64(hi, lo, uint64(eAtt))
	return int64(quo)
}
