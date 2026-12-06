package blocks

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
)

// Stage 2B, KEYS-13 (design section 5): a block changes at most one
// signature-scheme slot, and a spare replacement - which voids the primary
// keys the spare vouched for within a maturity period - needs its producer
// and operators of two thirds of the eligible stake to hold a primary key it
// does not void. Before, a re-keyed validator set lost every key it signs
// with to one vote, and the chain halted.

func TestBlockChangingBothSlotsIsRefused(t *testing.T) {
	logger.InitLogger()
	parent := blockWithEnc(100, falcon512(t, false), mayo5(t))
	if _, err := checkEncryptionSlotChanges(blockWithEnc(101, falcon512(t, true), mayo5(t)), parent); err != nil {
		t.Fatalf("setup: a pause alone was refused: %v", err)
	}
	if _, err := checkEncryptionSlotChanges(blockWithEnc(101, falcon512(t, false), falcon1024(t, true)), parent); err != nil {
		t.Fatalf("setup: a spare replacement alone was refused: %v", err)
	}
	both := blockWithEnc(101, falcon512(t, true), falcon1024(t, true))
	if _, err := checkEncryptionSlotChanges(both, parent); err == nil {
		t.Fatal("a block pausing the primary and replacing the spare was accepted")
	}
	if err := VerifyEncryptionVotes(both, parent); err == nil {
		t.Fatal("the vote check accepted a block changing both slots")
	}
}

func TestSpareReplacementWhilePrimaryPausedInTheBlockIsRefused(t *testing.T) {
	logger.InitLogger()
	live := blockWithEnc(100, falcon512(t, false), mayo5(t))
	// Paused in the block itself: the new spare would be the only live
	// scheme, and nobody holds a key of it.
	if _, err := checkEncryptionSlotChanges(blockWithEnc(101, falcon512(t, true), falcon1024(t, true)), live); err == nil {
		t.Fatal("a spare replacement next to a pause of the primary was accepted")
	}
	// Paused in the parent: the spare is the live scheme.
	paused := blockWithEnc(100, falcon512(t, true), mayo5(t))
	if _, err := checkEncryptionSlotChanges(blockWithEnc(101, falcon512(t, true), falcon1024(t, true)), paused); err == nil {
		t.Fatal("a spare replacement while the primary is paused was accepted")
	}
}

// keyedValidator is an identity whose only primary key of the current
// scheme was vouched for at height 100 by a signature of voucher's slot.
func keyedValidator(t *testing.T, marker byte, voucher byte) common.Address {
	t.Helper()
	id := testAddress(marker)
	if err := registerPubKey(enclosed(t, freshPrimaryKey(t), id, true), 100, voucher); err != nil {
		t.Fatal(err)
	}
	return id
}

// The halt of C12(ii): after a primary replacement, validators' new primary
// keys arrive vouched for by the spare; the primary is un-paused; a spare
// replacement within a maturity period would void them all.
func TestSpareReplacementNeedsSurvivingProducerKeys(t *testing.T) {
	logger.InitLogger()
	primaryOnlyStageBKey(t) // fresh registry
	primary, spare := liveCfg(t)
	want := replacementSpare(t)

	ops := map[int]common.Address{
		1: keyedValidator(t, 1, pubkeys.Slot1), // 10: vouched by the primary
		2: keyedValidator(t, 2, pubkeys.Slot2), // 20: vouched by the spare
		3: keyedValidator(t, 3, pubkeys.Slot2), // 70: vouched by the spare
	}
	stakes := map[int]int64{1: 10, 2: 20, 3: 70}
	stakeAndOperator := func(id int) (int64, common.Address) { return stakes[id], ops[id] }

	quorum := func(blockHeight int64) error {
		parent := blockWithEnc(blockHeight-1, primary, spare)
		return checkSpareReplacementKeyQuorum(want, parent, false, 100, stakeAndOperator,
			operatorHasKeySurvivingSpareBreak(blockHeight-1, blockHeight))
	}
	producer := func(blockHeight int64, op common.Address) error {
		parent := blockWithEnc(blockHeight-1, primary, spare)
		b := blockWithEnc(blockHeight, primary, want)
		b.BaseBlock.BaseHeader.OperatorAccount = op
		return checkPauseLeavesRegisteredKey(b, parent, want, false)
	}

	// The un-pause at 101 counted those keys: they are in force.
	paused := encCfg(t, common.SigName(), common.PubKeyLength(false), common.PrivateKeyLength(), common.SignatureLength(false), true)
	if err := checkUnpauseKeyQuorum(primary, blockWithEnc(100, paused, spare), true, 100, stakeAndOperator, operatorHasKeyAsOf(100)); err != nil {
		t.Fatalf("setup: the un-pause quorum refused keys in force: %v", err)
	}

	if err := quorum(102); err == nil {
		t.Fatal("a spare replacement voiding the primary keys of 90% of the stake was accepted")
	}
	if err := producer(102, ops[3]); err == nil {
		t.Fatal("a producer whose primary key the replacement voids was accepted")
	}
	if err := producer(102, ops[1]); err != nil {
		t.Fatalf("a producer with a primary-vouched key was refused: %v", err)
	}

	// Two thirds survive once the big validator's key is primary-vouched.
	ops[3] = keyedValidator(t, 4, pubkeys.Slot1)
	if err := quorum(102); err != nil {
		t.Fatalf("80%% of the stake holding surviving keys was refused: %v", err)
	}
	ops[3] = keyedValidator(t, 5, pubkeys.Slot2)

	// A maturity period after the keys were registered the replacement
	// voids nothing.
	later := 100 + common.RecoveryCommitMaturityBlocks
	if err := quorum(later); err != nil {
		t.Fatalf("the replacement a maturity period later was refused: %v", err)
	}
	if err := producer(later, ops[3]); err != nil {
		t.Fatalf("the producer a maturity period later was refused: %v", err)
	}
}

// Producers apply the same rule before proposing (EncryptionChangeRefusal):
// the producer's key is checked before any vote is counted.
func TestProducerSpareReplacementVoteRefusedWithoutSurvivingKey(t *testing.T) {
	logger.InitLogger()
	primaryOnlyStageBKey(t)
	primary, spare := liveCfg(t)
	want := replacementSpare(t)
	op := keyedValidator(t, 2, pubkeys.Slot2)
	err := EncryptionChangeRefusal(nil, blockWithEnc(101, primary, spare), want, false, 102, op)
	if err == nil || !strings.Contains(err.Error(), "outlives the replacement") {
		t.Fatalf("a producer whose primary key the replacement voids may propose it: %v", err)
	}
}

// The stake quorum runs on the parent's staking state for validators and
// producers alike (checkSchemeChangeKeyQuorums).
func TestSpareReplacementQuorumUsesEligibleStake(t *testing.T) {
	logger.InitLogger()
	primaryOnlyStageBKey(t)
	saved := account.StakingAccounts
	t.Cleanup(func() { account.StakingAccounts = saved })
	for i := range account.StakingAccounts {
		account.StakingAccounts[i] = account.StakingAccountsType{AllStakingAccounts: map[[20]byte]account.StakingAccount{}}
	}
	stake := func(id int, op common.Address, amount int64) {
		var a [20]byte
		copy(a[:], op.GetBytes())
		account.StakingAccounts[id].AllStakingAccounts[a] = account.StakingAccount{
			StakedBalance: amount, Address: a, OperationalAccount: true, OperationalSince: int64(id)}
	}
	min := common.MinStakingForNode
	stake(1, keyedValidator(t, 1, pubkeys.Slot1), min)
	stake(2, keyedValidator(t, 2, pubkeys.Slot2), 3*min)
	primary, spare := liveCfg(t)
	want := replacementSpare(t)
	if err := checkSchemeChangeKeyQuorums(want, blockWithEnc(101, primary, spare), false, 102); err == nil {
		t.Fatal("a spare replacement voiding three quarters of the eligible stake's keys passed the quorum")
	}
	later := 100 + common.RecoveryCommitMaturityBlocks
	if err := checkSchemeChangeKeyQuorums(want, blockWithEnc(later-1, primary, spare), false, later); err != nil {
		t.Fatalf("the replacement a maturity period later was refused: %v", err)
	}
}
