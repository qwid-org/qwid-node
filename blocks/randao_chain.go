package blocks

import (
	"bytes"
	"fmt"
	"math/bits"

	"github.com/qwid-org/qwid-node/common"
)

// The seeds of a delegated account from policyFeeActivation on. A producer used
// to choose each block's seed freely. One that also won the next block knew the
// mix the seed would be folded into, so it could try seeds until it won the
// block after that as well, and keep every block from then on.
//
// Now an account chooses once and then has no choice:
//
//	choose  a block of an account without a live chain reveals nothing and
//	        commits to the top of a new chain of seeds, each the commitment to
//	        the one below it;
//	wait    for randaoMaturity blocks its blocks reveal nothing and repeat the
//	        commitment: whoever chose the chain cannot know the mix it will
//	        meet, as other accounts reveal theirs meanwhile;
//	next    after that every block reveals the next seed down, and that seed
//	        is itself the new commitment.
//
// A chain ends with the account's period of RandaoCommitExpiry blocks, so an
// operator that lost its wallet secret is stopped for a day at most, as before.
// The periods of the accounts begin at different heights (randaoPeriod), so
// they never all wait at once.
//
// A commitment made below the activation height is opened once under the old
// rule ("open"); the block that opens it chooses the chain. The stored height
// (Delegated.RandCommitHeight) is the one the chain was chosen at.

// randaoMaturity is how many blocks a new chain waits (about 10 minutes).
const randaoMaturity int64 = 60

// RandaoStep is what a block of an account does with the account's commitment.
type RandaoStep int

const (
	RandaoChoose RandaoStep = iota // no reveal, a free commitment
	RandaoOpen                     // the reveal opens it, a free commitment
	RandaoWait                     // no reveal, the same commitment
	RandaoNext                     // the reveal opens it and is the new commitment
)

func (s RandaoStep) choosesSeed() bool { return s == RandaoChoose || s == RandaoOpen }

// Reveals reports whether a block in this step carries a reveal.
func (s RandaoStep) Reveals() bool { return s == RandaoOpen || s == RandaoNext }

// randaoPeriod numbers the periods of delegated account n. The bits of n are
// reversed, so neighbouring numbers start far apart, and no two accounts start
// within 33 blocks of each other.
func randaoPeriod(n int, height int64) int64 {
	shift := int64(bits.Reverse8(uint8(n))) * common.RandaoCommitExpiry / 256
	return (height + shift) / common.RandaoCommitExpiry
}

// RandaoStepOf is the step of a block at height for delegated account n whose
// commitment was chosen at since (0: none).
func RandaoStepOf(n int, since, height int64) RandaoStep {
	if since == 0 {
		return RandaoChoose
	}
	if !policyFeesBind(height) || !policyFeesBind(since) {
		if RevealDue(since, height) {
			return RandaoOpen
		}
		return RandaoChoose
	}
	switch {
	case randaoPeriod(n, since) != randaoPeriod(n, height):
		return RandaoChoose
	case height-since < randaoMaturity:
		return RandaoWait
	}
	return RandaoNext
}

// RandaoFreeFrom is the first height at which account n needs no reveal of the
// commitment chosen at since, for a producer that cannot open it.
func RandaoFreeFrom(n int, since int64) int64 {
	if !policyFeesBind(since) {
		return since + common.RandaoCommitExpiry + 1
	}
	h := since + 1
	for randaoPeriod(n, h) == randaoPeriod(n, since) {
		h++
	}
	return h
}

// RandaoRefusal is the rule for the reveal and the commitment of a block at
// height, against the account's commitment before the block.
func RandaoRefusal(n int, held [common.HashLength]byte, since, height int64, reveal []byte, commit common.Hash) error {
	step := RandaoStepOf(n, since, height)
	if !step.Reveals() {
		if len(reveal) != 0 {
			return fmt.Errorf("RANDAO reveal without a live commitment")
		}
		if step == RandaoWait && !bytes.Equal(commit.GetBytes(), held[:]) {
			return fmt.Errorf("the delegated account's RANDAO commitment from height %d may not change yet", since)
		}
		return nil
	}
	if len(reveal) == 0 {
		return fmt.Errorf("the delegated account committed at height %d and must reveal", since)
	}
	if !bytes.Equal(RandaoCommitment(reveal).GetBytes(), held[:]) {
		return fmt.Errorf("RANDAO reveal does not open the delegated account's commitment from height %d", since)
	}
	if step == RandaoNext && !bytes.Equal(commit.GetBytes(), reveal) {
		return fmt.Errorf("the RANDAO commitment must be the seed this block reveals")
	}
	return nil
}

// RandaoNewCommitment is the commitment a block at height makes in a step that
// chooses: to seed itself under the old rule, to the top of the chain that
// grows from seed under the new one. The chain holds a seed for every block of
// a period.
func RandaoNewCommitment(seed []byte, height int64) common.Hash {
	c := RandaoCommitment(seed)
	if !policyFeesBind(height) {
		return c
	}
	for i := int64(1); i < common.RandaoCommitExpiry; i++ {
		c = RandaoCommitment(c.GetBytes())
	}
	return c
}

// RandaoSeedBehind finds the seed that opens held: seed itself, or one in the
// chain that grows from it. False: held was not made from seed.
func RandaoSeedBehind(seed []byte, held [common.HashLength]byte) ([]byte, bool) {
	s := seed
	for i := int64(0); i < common.RandaoCommitExpiry; i++ {
		c := RandaoCommitment(s)
		if bytes.Equal(c.GetBytes(), held[:]) {
			return s, true
		}
		s = c.GetBytes()
	}
	return nil, false
}
