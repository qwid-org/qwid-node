package blocks

import (
	"bytes"
	"errors"
	"fmt"
	"math/big"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// Proof-of-synergy lottery (whitepaper 3.3.3, audit 2026-11-12 F-CONS-01).
//
// A block wins when the hash of its NONCE passes the difficulty. The nonce is
// the whitepaper's "unique string value": the block's UNIX second, the
// delegated account, the parent's RANDAO mix and the height. It changes once a
// second, so an account holds exactly one ticket per second - "the first node
// to solve the PoW" without anything to grind. The operator's address is not
// in it (stage 2C, GOV-03): with it, moving operatorship to another address
// was another draw for the same stake.
//
// The lottery used to be the hash of the whole header, signature included.
// Falcon signs afresh, and validly, every time, and the header carries fields
// the producer chooses freely (RandCommit, its reward share, the transactions,
// which oracle proofs to embed): every signing or edit was a new ticket. None
// of that enters the nonce. The parent's RANDAO mix stands in for the parent's
// hash, which its producer could have ground to win this block too; the mix
// follows from a reveal committed before - and, from policyFeeActivation on,
// from a chain of seeds its producer cannot choose block by block
// (randao_chain.go).
//
// The header carries the nonce in SignatureMessage; validators recompute it.
// Every input of the nonce is covered by the header signature (the second via
// BodyHash, the parent via PreviousHash), so the producer signs it.

const nonceDomain = "QWID-NONCE-v1"

// ErrNoWinningSecond: this producer holds no winning ticket in the seconds it
// may stamp a block with - not its turn.
var ErrNoWinningSecond = errors.New("no winning second for this producer")

// ErrStakeNotMatured: the producer's delegated account holds less than the
// node minimum once its recent deposits are left out.
var ErrStakeNotMatured = errors.New("delegated account stake not matured")

// NonceMessage is the block nonce for a block of height stamped ts, produced
// for delegated on top of parent: LB(domain) || ts || delegated || parent's
// RANDAO mix || height.
func NonceMessage(ts int64, delegated common.Address, parent Block, height int64) []byte {
	b := common.BytesToLenAndBytes([]byte(nonceDomain))
	b = append(b, common.GetByteInt64(ts)...)
	b = append(b, delegated.GetBytes()...)
	mix := parentMix(parent)
	b = append(b, mix.GetBytes()...)
	return append(b, common.GetByteInt64(height)...)
}

func blockNonce(newBlock, parent Block) []byte {
	h := newBlock.GetHeader()
	return NonceMessage(newBlock.GetBlockTimeStamp(), h.DelegatedAccount, parent, h.Height)
}

func lotteryHash(nonce []byte) common.Hash {
	b, err := common.CalcHashToByte(nonce)
	if err != nil {
		panic(fmt.Sprintf("lottery hash: %v", err))
	}
	return common.GetHashFromBytes(b)
}

// LotteryTicket is the ticket of newBlock built on parent.
func LotteryTicket(newBlock, parent Block) common.Hash {
	return lotteryHash(blockNonce(newBlock, parent))
}

// lotteryValue is the 128-bit AND of the ticket's halves; smaller is better.
func lotteryValue(h common.Hash) *big.Int {
	and := make([]byte, 16)
	for i := 0; i < 16; i++ {
		and[i] = h[i] & h[i+16]
	}
	return new(big.Int).SetBytes(and)
}

// CheckLottery is the lottery's PRECHECK (stage 3E section 1.5), run by
// CheckBaseBlock without the staking state - in batched sync block k+1 is
// judged before block k is stored. It verifies that newBlock carries its
// block nonce and that the nonce wins at the block's difficulty with the
// largest bonus the block could have: q = 0 for a block without
// attestations (C is empty), q = AttestationBonusResolution for one with
// them. The binding judgement, with the q of the block's settlement, is
// CheckLotteryWeighted in block application; whatever it accepts the
// precheck accepts. Genesis has no parent and no lottery.
func CheckLottery(newBlock, parent Block) error {
	q := int64(0)
	if len(newBlock.BaseBlock.Attestations) > 0 {
		q = common.AttestationBonusResolution
	}
	return CheckLotteryWeighted(newBlock, parent, q)
}

// CheckLotteryWeighted verifies that newBlock carries its block nonce and
// that the nonce wins at the block's difficulty with the attestation bonus q
// (validProofWithBonus). Block application passes the q of the block's
// settlement (BindAttestations), the producer that of its candidate.
func CheckLotteryWeighted(newBlock, parent Block, q int64) error {
	if newBlock.GetHeader().Height == 0 {
		return nil
	}
	nonce := blockNonce(newBlock, parent)
	if !bytes.Equal(nonce, newBlock.GetHeader().SignatureMessage) {
		return fmt.Errorf("the header does not carry the block nonce")
	}
	// The counting attestations' stake eases the threshold; the ticket
	// itself is fixed.
	if !validProofWithBonus(lotteryHash(nonce), newBlock.GetHeader().Difficulty, q) {
		return fmt.Errorf("proof of synergy fails of block")
	}
	return nil
}

// WinningSecond returns the earliest second in [from, to] - after the parent's
// - in which delegated wins the lottery at height at difficulty d, under the
// attestation bonus q of the block it would build (its candidate
// settlement's Q; an upper bound in ProducerMayTry). d is the block's one
// difficulty (NextDifficulty, stage 3E section 4): it does not depend on
// the second stamped.
func WinningSecond(parent Block, delegated common.Address, height, from, to, q int64, d int32) (int64, bool) {
	pts := parent.GetBlockTimeStamp()
	if from <= pts {
		from = pts + 1
	}
	for s := from; s <= to; s++ {
		if validProofWithBonus(lotteryHash(NonceMessage(s, delegated, parent, height)), d, q) {
			return s, true
		}
	}
	return 0, false
}

// BetterAtEqualHeight orders two blocks of the same height on the same parent:
// the earlier second wins ("the first node to solve"), then the smaller ticket,
// then the smaller block hash. The order is strict and every node agrees on it.
func BetterAtEqualHeight(a, b, parent Block) bool {
	if a.GetBlockTimeStamp() != b.GetBlockTimeStamp() {
		return a.GetBlockTimeStamp() < b.GetBlockTimeStamp()
	}
	if c := lotteryValue(LotteryTicket(a, parent)).Cmp(lotteryValue(LotteryTicket(b, parent))); c != 0 {
		return c < 0
	}
	return bytes.Compare(a.BlockHash.GetBytes(), b.BlockHash.GetBytes()) < 0
}

// ProducerStakeMatured reports whether delegated account n may produce the
// block of the given height: it holds the node minimum without the deposits
// of the last MinNumberOfBlocksInStake blocks. Whoever produces the parent
// knows the RANDAO mix this block's lottery uses; without the delay it could
// fund, in that very block, the delegated account whose ticket wins next.
func ProducerStakeMatured(n int, height int64) bool {
	return account.MaturedStakeInDelegatedAccount(n, height-1) >= common.MinStakingForNode
}

// ProducerEligibleIn applies the producer rules of VerifyStakeDependent -
// top-128 eligibility and the matured node minimum - to newBlock against a
// staking snapshot read without touching the live state (audit 2026-12-04 H2).
// It lets a node judge a block on another branch, against the stake of that
// block's parent, before it rewinds anything.
func ProducerEligibleIn(view *account.DelegatedView, newBlock Block) error {
	h := newBlock.GetHeader()
	id := mustDelegatedAccountID(h.DelegatedAccount)
	if view == nil || view.Height() != h.Height {
		return fmt.Errorf("no delegated view for block %d", h.Height)
	}
	if !view.IsTop128StakingNode(id, h.OperatorAccount) {
		return fmt.Errorf("block producer is not an eligible top-128 staking node")
	}
	if view.Matured(id) < common.MinStakingForNode {
		return fmt.Errorf("%w: the producer's delegated account needs the node minimum staked for %d blocks",
			ErrStakeNotMatured, common.MinNumberOfBlocksInStake)
	}
	return nil
}
