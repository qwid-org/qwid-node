package blocks

import (
	"encoding/binary"
	"fmt"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// RANDAO: the chain's randomness as a commit-reveal accumulator (S4-06).
//
// RAND used to be the hash of the validator proposals a producer chose to
// embed. Any subset carrying more than 2/3 of the stake verified, so the
// producer could grind subsets for the RAND it liked - or embed too little and
// publish 0. Commit-reveal among the validators would not have fixed it: the
// producer would still pick which reveals to include, since nodes see
// different gossip and no rule can demand a reveal a validator never saw.
//
// So every block mixes exactly one contribution, its producer's own:
//
//	block H for delegated account N (by its operator):
//	  RandReveal = seed whose commitment the last block produced for N
//	               recorded (required while that commitment is younger than
//	               RandaoCommitExpiry; empty when N has none or it lapsed)
//	  RandCommit = commitment to the seed N's next block will reveal
//	  RandMix    = mixHash(parentMix, H, RandReveal)
//	  RandOracle = randFromMix(RandMix)
//
// That is the rule below policyFeeActivation. It leaves the producer of two
// blocks in a row a free choice: it picks the second one's seed knowing the
// mix that seed is folded into, so it can try seeds until the next lottery is
// its own again, and so on for good. From policyFeeActivation on the seeds of
// an account are a chain fixed in advance (randao_chain.go).
//
// The reveal is checked against the chain's record, so the producer's
// remaining lever is whether to produce at all: one bit per block, paid for
// with the block reward.
// RandOracle is derived from the block's OWN mix, so a transaction cannot be
// placed knowing the value it will see.
//
// The commitment is the delegated account's (stage 2C, GOV-03), not its
// operator's: moving operatorship to another address gives no fresh,
// reveal-free draw. A new operator cannot open its predecessor's commitment,
// so the promotion that installs it clears the commitment (at the end of
// the block before its first, a height fixed a day ahead -
// blocks.applyOperatorChanges).
//
// Seeds derive from the producer's wallet secret and the commitment height
// (wallet.RandaoSeed), so a restart or rewind never loses them.

const (
	randaoMixDomain    = "QWID-RANDAO-mix-v1"
	randaoCommitDomain = "QWID-RANDAO-commit-v1"
	randaoRandDomain   = "QWID-RAND-v1"
	randaoSeedLength   = common.HashLength
)

// HashDomains are the domains of the consensus hashes defined in blocks: the
// block nonce of the lottery and the RANDAO mix, commitment and RAND (they
// enter genesis.ProtocolConstants, line SigningDomains).
func HashDomains() []string {
	return []string{nonceDomain, randaoMixDomain, randaoCommitDomain, randaoRandDomain}
}

func domainHash(domain string, parts ...[]byte) common.Hash {
	b := append([]byte{}, common.BytesToLenAndBytes([]byte(domain))...)
	for _, p := range parts {
		b = append(b, common.BytesToLenAndBytes(p)...)
	}
	h, err := common.CalcHashToByte(b)
	if err != nil {
		// Blake2b over an in-memory buffer cannot fail.
		panic(fmt.Sprintf("RANDAO hash: %v", err))
	}
	return common.GetHashFromBytes(h)
}

// RandaoCommitment is the commitment to a seed.
func RandaoCommitment(seed []byte) common.Hash {
	return domainHash(randaoCommitDomain, seed)
}

// parentMix is the accumulator a block at height parent.Height+1 builds on.
// Genesis carries no RANDAO fields; its hash seeds the chain.
func parentMix(parent Block) common.Hash {
	if parent.GetHeader().Height == 0 {
		return parent.BlockHash
	}
	return parent.BaseBlock.RandMix
}

// mixHash folds one block's reveal (possibly empty) into the accumulator.
func mixHash(prev common.Hash, height int64, reveal []byte) common.Hash {
	return domainHash(randaoMixDomain, prev.GetBytes(), common.GetByteInt64(height), reveal)
}

// randFromMix is the RandOracle value of a block: 63 bits of a hash of its
// mix, non-negative because the EVM precompile clamps negatives to zero.
func randFromMix(mix common.Hash) int64 {
	h := domainHash(randaoRandDomain, mix.GetBytes())
	return int64(binary.BigEndian.Uint64(h[:8]) >> 1)
}

// RandaoFields computes what a producer puts in its block at height on top of
// parent, given the seed it reveals (nil for none) and its next seed.
func RandaoFields(parent Block, height int64, reveal, nextSeed []byte) (commit, mix common.Hash, rand int64) {
	mix = mixHash(parentMix(parent), height, reveal)
	return RandaoCommitment(nextSeed), mix, randFromMix(mix)
}

// RevealDue reports whether a delegated account whose recorded commitment
// was made at commitHeight must reveal in a block at height.
func RevealDue(commitHeight, height int64) bool {
	return commitHeight > 0 && height-commitHeight <= common.RandaoCommitExpiry
}

// verifyRandaoStateless checks what needs only the block and its parent: the
// field shapes, the mix and the RAND derived from it. Called from
// CheckBaseBlock, so batched sync checks it ahead of application.
func verifyRandaoStateless(newBlock, lastBlock Block) error {
	if newBlock.GetHeader().Height == 0 {
		return nil
	}
	bb := newBlock.BaseBlock
	if len(bb.RandReveal) != 0 && len(bb.RandReveal) != randaoSeedLength {
		return fmt.Errorf("RANDAO reveal has %d bytes, want 0 or %d", len(bb.RandReveal), randaoSeedLength)
	}
	if bb.RandCommit == (common.Hash{}) {
		return fmt.Errorf("block carries no RANDAO commitment")
	}
	// The validator-proposal RAND is gone; nothing may ride in its place.
	if len(bb.RandOracleData) != 0 {
		return fmt.Errorf("rand oracle data must be empty, RAND comes from RANDAO")
	}
	want := mixHash(parentMix(lastBlock), newBlock.GetHeader().Height, bb.RandReveal)
	if bb.RandMix != want {
		return fmt.Errorf("RANDAO mix does not follow from the parent and the reveal")
	}
	if bb.RandOracle != randFromMix(bb.RandMix) {
		return fmt.Errorf("rand oracle is not derived from the RANDAO mix")
	}
	return nil
}

// verifyRandaoReveal checks the reveal against the commitment the chain holds
// for the block's delegated account. Needs the parent's staking state, so it
// runs in VerifyStakeDependent.
func verifyRandaoReveal(newBlock Block) error {
	height := newBlock.GetHeader().Height
	if height == 0 {
		return nil
	}
	n := mustDelegatedAccountID(newBlock.GetHeader().DelegatedAccount)
	if n < 1 || n > 255 {
		return fmt.Errorf("wrong delegated account for RANDAO")
	}
	commit, since := account.GetRandCommit(n)
	return RandaoRefusal(n, commit, since, height, newBlock.BaseBlock.RandReveal, newBlock.BaseBlock.RandCommit)
}

// applyRandaoCommit records the block's commitment as its delegated
// account's live one, under the height its seed was chosen at: this block's,
// or that of the chain of seeds it continues. Part of block application.
func applyRandaoCommit(block Block) error {
	height := block.GetHeader().Height
	if height == 0 {
		return nil
	}
	n := mustDelegatedAccountID(block.GetHeader().DelegatedAccount)
	if n < 1 || n > 255 {
		return fmt.Errorf("wrong delegated account for RANDAO")
	}
	var commit [common.HashLength]byte
	copy(commit[:], block.BaseBlock.RandCommit.GetBytes())
	_, since := account.GetRandCommit(n)
	if RandaoStepOf(n, since, height).choosesSeed() {
		since = height
	}
	return account.SetRandCommit(n, commit, since)
}
