package account

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Testnet 2026-12 (delegated account 8): the operator left, and the next
// staker took the account at once - under the v2 rules the incumbent without
// its own node stake loses the role in the block that sees it, and an account
// nobody else held stake in takes its candidate at once. The account's RANDAO
// commitment was the old operator's: the new one cannot open it (the seed
// comes from the old wallet), every block must reveal it while it is younger
// than RandaoCommitExpiry, so the new operator produced nothing for a day.
// Only the delayed promotion cleared the commitment. Every change of the
// stored operator to a new address clears it now.
func TestOperatorTakingTheAccountAtOnceClearsThePredecessorsRandaoCommitment(t *testing.T) {
	c := newOpChain(t)
	saved := common.ConsensusRules
	common.ConsensusRules = common.ConsensusRulesV2
	t.Cleanup(func() { common.ConsensusRules = saved })
	old, next := opAddr(31), opAddr(32)
	c.block(100, c.stake(old, big, true))
	c.wantAt(101, old)
	func() {
		defer TakeWriterForTest()()
		if err := SetRandCommit(c.n, [common.HashLength]byte{9, 9}, 115); err != nil {
			t.Fatal(err)
		}
	}()
	c.block(200, c.unstake(old, big))
	c.block(201, c.stake(next, big, true))
	c.wantAt(202, next)
	if commit, at := GetRandCommit(c.n); at != 0 || commit != ([common.HashLength]byte{}) {
		t.Fatalf("the new operator inherited the RANDAO commitment of height %d: it cannot open it and produces nothing until height %d",
			at, at+common.RandaoCommitExpiry+1)
	}
}

// The operator itself keeps its commitment through blocks that touch the
// account without changing who operates it.
func TestOperatorKeepsItsRandaoCommitmentWhileItOperates(t *testing.T) {
	c := newOpChain(t)
	saved := common.ConsensusRules
	common.ConsensusRules = common.ConsensusRulesV2
	t.Cleanup(func() { common.ConsensusRules = saved })
	op, delegator := opAddr(31), opAddr(33)
	c.block(100, c.stake(op, big, true))
	func() {
		defer TakeWriterForTest()()
		if err := SetRandCommit(c.n, [common.HashLength]byte{9, 9}, 115); err != nil {
			t.Fatal(err)
		}
	}()
	c.block(200, c.stake(delegator, common.MinStakingUser, false))
	c.block(300, c.stake(op, common.MinStakingUser, true))
	c.wantAt(301, op)
	if _, at := GetRandCommit(c.n); at != 115 {
		t.Fatalf("the operator's own RANDAO commitment was cleared (height %d, want 115)", at)
	}
}
