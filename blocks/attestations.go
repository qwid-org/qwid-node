package blocks

import (
	"bytes"
	"fmt"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Attestations (docs/SPEC_attestation_difficulty.md).
//
// An attestation is an ordinary validator nonce - the same shape, signed by
// the operator of a delegated account - sent by an operator who cannot
// produce: its account is outside the top 128 or below the node minimum.
// A block embeds them in BaseBlock.Attestations. Each one, together with every
// fresh validator nonce in OracleProofs, eases the block's lottery threshold
// (validProofWithAttestations), so producers want to embed them, and each
// embedded attestation is paid a fixed share of the block reward. Attestations
// never count towards the price or the signature-scheme votes.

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

// attestationCount is the a of validProofWithAttestations: the number of
// distinct delegated accounts, other than the producer's, whose nonce for this
// block's height and parent the block embeds - as an attestation or as a
// validator's oracle proof. It reads the structure only: the block is invalid
// unless every embedded attestation and proof also verifies and is
// authorised (AuthenticateAttestations, AuthorizeAttestationSigners and the
// oracle proof checks), so counting before those checks is sound. The one
// thing a verified proof can still be is primary-signed under a primary the
// parent paused (F-CONS-06) - possibly forged; such a proof does not count.
func attestationCount(bl Block, parent Block) int64 {
	if !common.AttestationsEnabled() {
		return 0
	}
	h := bl.GetHeader()
	producer, err := common.GetIDFromDelegatedAccountAddress(h.DelegatedAccount)
	if err != nil {
		producer = -1
	}
	primaryPaused, _ := proofPauseFlags(parent)
	seen := map[int]struct{}{}
	for _, list := range [][][]byte{bl.BaseBlock.Attestations, bl.BaseBlock.OracleProofs} {
		for _, pb := range list {
			tx, err := decodeProof(pb)
			if err != nil || (primaryPaused && primarySigned(tx)) {
				continue
			}
			id, ok := freshNonceAccountOf(tx, h.Height, h.PreviousHash)
			if !ok || id == int(producer) {
				continue
			}
			seen[id] = struct{}{}
		}
	}
	return int64(len(seen))
}

func primarySigned(tx *transactionsDefinition.Transaction) bool {
	sig := tx.GetSignature().GetBytes()
	return len(sig) == 0 || sig[0] == 0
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
// the block invalid - attestationCount relies on it. Signatures are verified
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
	sigName, sigName2, _, _, err := newBlock.GetSigNames()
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

// AuthorizedAttestations is the producer's filter: of the stored nonces, the
// attestations a block at height on lastBlock, produced for delegated account
// producerID, may carry - the rules validators apply, a primary-signed one
// dropped under a primary the parent paused, kept within the budget.
//
// A failed read of the key registry while filtering (AUD5-3A-2) keeps no
// attestation: the candidate carries none rather than one this node could not
// judge, and the fault is logged at most once a minute.
func AuthorizedAttestations(atts [][]byte, lastBlock Block, height int64, producerID int) (kept [][]byte) {
	return AuthorizedAttestationsOn(account.LiveView(height), atts, lastBlock, producerID)
}

// AuthorizedAttestationsOn is AuthorizedAttestations judging the signers on
// view, the parent's staking state for the candidate's height (a producer
// builds one view per candidate, stage 3E section 2).
func AuthorizedAttestationsOn(view *account.DelegatedView, atts [][]byte, lastBlock Block, producerID int) (kept [][]byte) {
	if err := GuardLocalFault(func() { kept = authorizedAttestations(view, atts, lastBlock, producerID) }); err != nil {
		noteProducerFilterFault(len(atts), "attestation(s)", err)
		return [][]byte{}
	}
	return kept
}

func authorizedAttestations(view *account.DelegatedView, atts [][]byte, lastBlock Block, producerID int) [][]byte {
	if !common.AttestationsEnabled() {
		return nil
	}
	primaryPaused, isPaused2 := proofPauseFlags(lastBlock)
	// H1b: re-verify each stored nonce against the parent's key registry, as
	// AuthenticateAttestations will - a key the parent superseded or voided
	// would otherwise get every candidate rejected.
	sigName, sigName2, _, _, serr := lastBlock.GetSigNames()
	if serr != nil {
		return nil
	}
	asOf := lastBlock.GetHeader().Height
	height := view.Height()
	seen := map[int]struct{}{}
	used := int64(4)
	out := make([][]byte, 0, len(atts))
	for _, pb := range atts {
		if int64(len(out)) >= common.AttestationSlots {
			break
		}
		tx, err := decodeProof(pb)
		if err != nil || (primaryPaused && primarySigned(tx)) {
			continue
		}
		if !tx.VerifyNonceAsOf(sigName, sigName2, primaryPaused, isPaused2, asOf) {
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
		need := int64(len(pb)) + 4
		if used+need > int64(common.MaxAttestationBudgetBytes) {
			continue
		}
		used += need
		seen[id] = struct{}{}
		out = append(out, pb)
	}
	return out
}

// AttestationRewardSplit divides a block reward R: the producer's share and
// what one embedded attestation is paid. With attestations off the producer
// gets everything.
func AttestationRewardSplit(reward int64) (producer, perSlot int64) {
	if !common.AttestationsEnabled() || reward <= 0 {
		return reward, 0
	}
	producer = reward * common.AttestationProducerPerMille / 1000
	return producer, (reward - producer) / common.AttestationSlots
}

// MintedReward is what a block with k attestations adds to the supply: the
// producer's share and one slot per attestation. Slots nobody filled are not
// minted, so a producer gains nothing by leaving an attestation out.
func MintedReward(reward int64, k int) int64 {
	producer, perSlot := AttestationRewardSplit(reward)
	return producer + int64(k)*perSlot
}

// attestationPayee is an embedded attestation's delegated account and signer.
type attestationPayee struct {
	id     int
	signer [common.AddressLength]byte
}

func attestationPayees(atts [][]byte) ([]attestationPayee, error) {
	out := make([]attestationPayee, 0, len(atts))
	for i, pb := range atts {
		var tx transactionsDefinition.Transaction
		decoded, _, err := tx.GetFromBytes(pb)
		if err != nil {
			return nil, fmt.Errorf("attestation %d: %w", i, err)
		}
		id, err := common.GetIDFromDelegatedAccountAddress(decoded.TxData.Recipient)
		if err != nil || id <= 0 || id > 255 {
			return nil, fmt.Errorf("attestation %d names no delegated account", i)
		}
		out = append(out, attestationPayee{id: int(id), signer: decoded.GetSenderAddress().ByteValue})
	}
	return out, nil
}

// CandidateAttestationCount is attestationCount of the block a producer for
// delegated would build at height on lastBlock with these oracle proofs and
// attestations - what WinningSecond needs before the block exists.
func CandidateAttestationCount(lastBlock Block, height int64, delegated common.Address, oracleProofs, atts [][]byte) int64 {
	bl := Block{BaseBlock: BaseBlock{
		BaseHeader:   BaseHeader{Height: height, PreviousHash: lastBlock.GetBlockHash(), DelegatedAccount: delegated},
		OracleProofs: oracleProofs,
		Attestations: atts,
	}}
	return attestationCount(bl, lastBlock)
}
