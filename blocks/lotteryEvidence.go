package blocks

import (
	"bytes"
	"fmt"
	"sync/atomic"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Lottery evidence (AUD5-3A-5, DELTA-03; stage 3E section 1.5) - NODE-LOCAL,
// never block validity.
//
// CheckLottery, the precheck, allows a block with attestations the largest
// bonus (q = 1000) without reading anything; block application judges the
// lottery with the block's settlement. A node acting on a HEADER before full
// validation - linking it into a branch, arming the verified-ahead record that
// stops its own production - has run neither, so an eligible producer could
// pad unsigned attestations for a twofold easier lottery. CheckLotteryEvidence
// is the judgement for those paths: it counts only the attester stake it
// authenticated on our own registry and on our staking snapshot AT the
// block's parent, so it never counts more than the binding rule on the same
// parent state. CheckLottery is not touched.

// evidenceAuthentications counts the signature checks of CheckLotteryEvidence
// (step 3), for the tests.
var evidenceAuthentications atomic.Int64

// EvidenceAuthenticationsForTest is the number of signature checks
// CheckLotteryEvidence has made so far.
func EvidenceAuthenticationsForTest() int64 { return evidenceAuthentications.Load() }

// CheckLotteryEvidence judges bl's lottery on parent for a node acting on the
// header before validating the block:
//
//  1. the body must hash to the header's BodyHash - a relay cannot alter the
//     lists the bonus is read from;
//  2. the header must carry the block nonce, and if the ticket wins with no
//     bonus (q = 0) the header is accepted with nothing authenticated;
//  3. otherwise a bonus counts ONLY when s is our staking snapshot at the
//     parent's height (controller decision 5: on an older snapshot - the
//     nearest within MinNumberOfBlocksInStake below, ruling R23 - the header
//     links only if it wins without bonus). Then, over the ATTESTATIONS only
//     (validators' oracle proofs no longer count, owner decision 1), the
//     matured stake (view.Matured) of each distinct non-producer delegated
//     account whose first fresh nonce is signed by the account's attester on
//     s (view.IsAttester), verifies under bl's own scheme names and the
//     parent's pause flags against our key registry as of asOf, and counts
//     (ProofCountsAsOf, the registry as of asOf) is added to A; the bonus is
//     attestationBonus(A, E_all of the snapshot), and the judgement stops as
//     soon as the ticket wins. What cannot be judged on our state (no
//     snapshot or another one, the block's scheme names unreadable, a key we
//     do not hold) counts 0.
//
// Unlike AuthenticateAttestations it refuses nothing for more attestations
// than slots, a repeated account or one for the producer's own account: only
// authentic, authorised, counting, distinct accounts other than the
// producer's count, so on the parent's snapshot the bonus is at most the
// settlement's - padding of that kind buys nothing here, and such a block is
// invalid in full validation anyway.
//
// A failed read of the key registry panics with a storage error, as every
// registry reader does (AUD5-3A-2): callers run it under GuardLocalFault.
func CheckLotteryEvidence(bl, parent Block, s *account.DelegatedView, asOf int64) error {
	body, err := bl.BaseBlock.CalcBodyHash()
	if err != nil {
		return fmt.Errorf("cannot hash the block body: %w", err)
	}
	if !bytes.Equal(body.GetBytes(), bl.GetHeader().BodyHash.GetBytes()) {
		return fmt.Errorf("block body does not match the signed body hash")
	}
	h := bl.GetHeader()
	if h.Height == 0 {
		return nil
	}
	nonce := blockNonce(bl, parent)
	if !bytes.Equal(nonce, h.SignatureMessage) {
		return fmt.Errorf("the header does not carry the block nonce")
	}
	ticket := lotteryHash(nonce)
	if validProofWithBonus(ticket, h.Difficulty, 0) {
		return nil
	}
	if authenticatedBonusWins(bl, parent, s, asOf, ticket) {
		return nil
	}
	return fmt.Errorf("proof of synergy fails with the authenticated attestations")
}

// authenticatedBonusWins accumulates, one delegated account at a time, the
// matured stake of bl's authenticated, authorised, counting attestations and
// reports whether the ticket wins with the bonus they give. It stops as soon
// as it does, and judges each account's first fresh attestation only (at most
// one signature check per account).
func authenticatedBonusWins(bl, parent Block, s *account.DelegatedView, asOf int64, ticket common.Hash) bool {
	if !common.AttestationsEnabled() || s == nil || s.StateHeight() != parent.GetHeader().Height || s.Height() != bl.GetHeader().Height {
		return false
	}
	h := bl.GetHeader()
	sigName, sigName2, err := AttestationSchemeNames(h.Encryption1, h.Encryption2, parent)
	if err != nil {
		return false
	}
	producer, err := common.GetIDFromDelegatedAccountAddress(h.DelegatedAccount)
	if err != nil {
		producer = -1
	}
	primaryPaused, isPaused2 := proofPauseFlags(parent)
	view := s
	eAll := view.EAll()
	judged := map[int]struct{}{}
	a := int64(0)
	for _, pb := range bl.BaseBlock.Attestations {
		tx, err := decodeProof(pb)
		if err != nil || (primaryPaused && primarySigned(tx)) {
			continue
		}
		id, ok := freshNonceAccountOf(tx, h.Height, h.PreviousHash)
		if !ok || id == int(producer) {
			continue
		}
		if _, done := judged[id]; done {
			continue
		}
		judged[id] = struct{}{}
		if !view.IsAttester(id, tx.GetSenderAddress()) || !verifyEvidenceNonce(tx, sigName, sigName2, primaryPaused, isPaused2, asOf) {
			continue
		}
		if !ProofCountsAsOf(tx, parent, asOf) {
			continue
		}
		a += view.Matured(id)
		if validProofWithBonus(ticket, h.Difficulty, attestationBonus(a, eAll)) {
			return true
		}
	}
	return false
}

func verifyEvidenceNonce(tx *transactionsDefinition.Transaction, sigName, sigName2 string, isPaused, isPaused2 bool, asOf int64) bool {
	evidenceAuthentications.Add(1)
	return tx.VerifyNonceAsOf(sigName, sigName2, isPaused, isPaused2, asOf)
}

// AuthorizeAttestationSignersIn is rule A4 (AuthorizeAttestationSigners) on a
// staking snapshot instead of the live state: every attestation is signed by
// the attester of the account it names, for the block at height. The fork
// gate runs it on the snapshot of the competing block's parent.
func AuthorizeAttestationSignersIn(s *account.DelegatedView, atts [][]byte, height int64) error {
	if len(atts) == 0 {
		return nil
	}
	view := s
	if view == nil || view.Height() != height {
		return fmt.Errorf("no delegated view for block %d", height)
	}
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
			return fmt.Errorf("attestation %d is not signed by the attester of delegated account %d in our staking snapshot", i, id)
		}
	}
	return nil
}
