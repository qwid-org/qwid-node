package blocks

import (
	"bytes"
	"fmt"
	"sync/atomic"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Lottery evidence (AUD5-3A-5, DELTA-03) - NODE-LOCAL, never block validity.
//
// CheckLottery counts a block's attestations and fresh validator nonces by
// structure alone (attestationCount): sound in block validation, where the
// block is invalid unless every one of them also verifies and is authorised.
// A node acting on a HEADER before full validation - linking it into a
// branch, arming the verified-ahead record that stops its own production -
// has run none of those checks, so an eligible producer could pad unsigned
// attestations for an up to twofold easier lottery. CheckLotteryEvidence is
// the judgement for those paths: it counts only what it authenticated on our
// own registry and staking snapshot. CheckLottery and attestationCount are not
// touched.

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
//     bonus the header is accepted with nothing authenticated;
//  3. otherwise only the distinct non-producer delegated accounts whose fresh
//     nonce (attestationCount's filter, the paused-primary rule included)
//     is authorised on s - an attestation by the account's attester
//     (StakingSnapshot.IsAttester), a validator's oracle proof by an eligible
//     operator of the account (StakingSnapshot.IsTop128StakingNode, the rule
//     of AuthorizeOracleProofSigners) - and verifies as a nonce under bl's own
//     scheme names and the parent's pause flags (as AuthenticateAttestations
//     and AuthenticateOracleProofs verify them) against our key registry as
//     of asOf count towards the bonus. What cannot be judged on our state (no
//     snapshot, the block's scheme names unreadable, a key we do not hold)
//     counts 0.
//
// Unlike AuthenticateAttestations it refuses nothing for more attestations
// than slots, a repeated account or one for the producer's own account: only
// authentic, authorised, distinct accounts other than the producer's count,
// the bonus saturates at AttestationBonusDenominator, and such a block is
// invalid in full validation anyway - padding of that kind buys no bonus here.
//
// A failed read of the key registry panics with a storage error, as every
// registry reader does (AUD5-3A-2): callers run it under GuardLocalFault.
func CheckLotteryEvidence(bl, parent Block, s *account.StakingSnapshot, asOf int64) error {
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
	if validProofWithAttestations(ticket, h.Difficulty, 0) {
		return nil
	}
	if authenticatedBonusWins(bl, parent, s, asOf, ticket) {
		return nil
	}
	return fmt.Errorf("proof of synergy fails with the authenticated attestations")
}

// authenticatedBonusWins counts, one delegated account at a time, the
// authenticated fresh nonces of bl and reports whether the ticket wins with
// them. It stops as soon as it does, and judges each account's first fresh
// nonce only (at most one signature check per account, as attestationCount
// counts each account once).
func authenticatedBonusWins(bl, parent Block, s *account.StakingSnapshot, asOf int64, ticket common.Hash) bool {
	if !common.AttestationsEnabled() || s == nil {
		return false
	}
	sigName, sigName2, _, _, err := bl.GetSigNames()
	if err != nil {
		return false
	}
	h := bl.GetHeader()
	producer, err := common.GetIDFromDelegatedAccountAddress(h.DelegatedAccount)
	if err != nil {
		producer = -1
	}
	primaryPaused, isPaused2 := proofPauseFlags(parent)
	view := s.View() // the delegated totals, once per call
	judged := map[int]struct{}{}
	n := int64(0)
	lists := []struct {
		items      [][]byte
		authorised func(id int, sender common.Address) bool
	}{
		{bl.BaseBlock.Attestations, func(id int, sender common.Address) bool { return view.IsAttester(id, sender, h.Height) }},
		{bl.BaseBlock.OracleProofs, func(id int, sender common.Address) bool { return view.IsTop128StakingNode(id, sender, h.Height) }},
	}
	for _, list := range lists {
		for _, pb := range list.items {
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
			if !list.authorised(id, tx.GetSenderAddress()) || !verifyEvidenceNonce(tx, sigName, sigName2, primaryPaused, isPaused2, asOf) {
				continue
			}
			n++
			if validProofWithAttestations(ticket, h.Difficulty, n) {
				return true
			}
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
func AuthorizeAttestationSignersIn(s *account.StakingSnapshot, atts [][]byte, height int64) error {
	if len(atts) == 0 {
		return nil
	}
	view := s.View()
	for i, pb := range atts {
		tx, err := decodeProof(pb)
		if err != nil {
			return fmt.Errorf("attestation %d: %w", i, err)
		}
		id, err := common.GetIDFromDelegatedAccountAddress(tx.TxData.Recipient)
		if err != nil || id <= 0 || id > 255 {
			return fmt.Errorf("attestation %d names no delegated account", i)
		}
		if !view.IsAttester(int(id), tx.GetSenderAddress(), height) {
			return fmt.Errorf("attestation %d is not signed by the attester of delegated account %d in our staking snapshot", i, id)
		}
	}
	return nil
}
