package blocks

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 2B, KEYS-13 (design section 5): a block changes at most one
// signature-scheme slot, and a spare replacement - which voids the primary
// keys the spare vouched for within a maturity period - needs its producer
// and operators of two thirds of the eligible stake to hold a primary key it
// does not void. Before, a re-keyed validator set lost every key it signs
// with to one vote, and the chain halted.

func TestBlockChangingBothSlotsIsRefused(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t) // the shape rule reads the scheme records (stage 3E)
	parent := blockWithEnc(100, falcon512(t, false), mayo5(t))
	if _, err := checkEncryptionSlotChanges(blockWithEnc(101, falcon512(t, true), mayo5(t)), parent); err != nil {
		t.Fatalf("setup: a pause alone was refused: %v", err)
	}
	if _, err := checkEncryptionSlotChanges(blockWithEnc(101, falcon512(t, false), falconPadded1024(t, true)), parent); err != nil {
		t.Fatalf("setup: a spare replacement alone was refused: %v", err)
	}
	both := blockWithEnc(101, falcon512(t, true), falconPadded1024(t, true))
	if _, err := checkEncryptionSlotChanges(both, parent); !isOneSlotRefusal(err) {
		t.Fatalf("a block pausing the primary and replacing the spare: %v, want the one-slot refusal", err)
	}
	// Refused by the one-slot rule itself, not for lack of votes.
	if err := VerifyEncryptionVotes(both, parent); !isOneSlotRefusal(err) {
		t.Fatalf("the vote check on a block changing both slots: %v, want the one-slot refusal", err)
	}
}

func TestSpareReplacementWhilePrimaryPausedInTheBlockIsRefused(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t) // the shape rule reads the scheme records (stage 3E)
	live := blockWithEnc(100, falcon512(t, false), mayo5(t))
	// Paused in the block itself: the new spare would be the only live
	// scheme, and nobody holds a key of it. The one-slot rule refuses it.
	if _, err := checkEncryptionSlotChanges(blockWithEnc(101, falcon512(t, true), falconPadded1024(t, true)), live); !isOneSlotRefusal(err) {
		t.Fatalf("a spare replacement next to a pause of the primary: %v, want the one-slot refusal", err)
	}
	// Paused in the parent: the spare is the live scheme. The shape rule
	// refuses it first (a live scheme is paused before it is replaced); the
	// explicit "primary live" rule behind it is unreachable.
	paused := blockWithEnc(100, falcon512(t, true), mayo5(t))
	_, err := checkEncryptionSlotChanges(blockWithEnc(101, falcon512(t, true), falconPadded1024(t, true)), paused)
	if err == nil || !strings.Contains(err.Error(), "before replacing it") {
		t.Fatalf("a spare replacement while the primary is paused: %v, want the shape refusal", err)
	}
}

// keyedValidator is an identity whose only primary key of the current
// scheme was vouched for at height 100 by a signature of voucher's slot.
func keyedValidator(t *testing.T, marker byte, voucher byte) common.Address {
	t.Helper()
	id := testAddress(marker)
	if err := registerPubKey(enclosed(t, freshPrimaryKey(t), id, true), 100, voucher, common.SigName(), common.SigName2()); err != nil {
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
	paused := encCfg(t, common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), true)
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
		account.RecordOperatorCandidate(id, 0)
	}
	min := common.MinStakingForNode
	stake(1, keyedValidator(t, 1, pubkeys.Slot1), min)
	stake(2, keyedValidator(t, 2, pubkeys.Slot2), 3*min)
	primary, spare := liveCfg(t)
	want := replacementSpare(t)
	if err := checkSchemeChangeKeyQuorums(want, blockWithEnc(101, primary, spare), false, account.LiveView(102)); err == nil {
		t.Fatal("a spare replacement voiding three quarters of the eligible stake's keys passed the quorum")
	}
	later := 100 + common.RecoveryCommitMaturityBlocks
	if err := checkSchemeChangeKeyQuorums(want, blockWithEnc(later-1, primary, spare), false, account.LiveView(later)); err != nil {
		t.Fatalf("the replacement a maturity period later was refused: %v", err)
	}
}

func isOneSlotRefusal(err error) bool {
	return err != nil && strings.Contains(err.Error(), "at most one signature-scheme slot")
}

// Minor 1, fix round 1: the producer check also runs in the authoritative
// pass. In batched sync CheckBaseBlock sees the registry from before the
// batch: an earlier block of the batch that broke a slot is not in its break
// record yet, so the precheck accepts a producer whose key that break voided.
func TestProducerKeyCheckRunsInTheAuthoritativePass(t *testing.T) {
	logger.InitLogger()
	primaryOnlyStageBKey(t)
	primary, spare := liveCfg(t)
	pausedPrimary := encCfg(t, common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), true)
	// The producer's only spare was vouched for by a spare signature at 100.
	op := testAddress(9)
	if err := registerPubKey(enclosed(t, secondaryKey(t), op, false), 100, pubkeys.Slot2, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	parent := blockWithEnc(150, primary, spare)
	pausing := blockWithEnc(151, pausedPrimary, spare)
	pausing.BaseBlock.BaseHeader.OperatorAccount = op

	// Precheck, registry before the batch: a pause (slot 1) leaves the key.
	if err := checkPauseLeavesRegisteredKey(pausing, parent, pausedPrimary, true); err != nil {
		t.Fatalf("setup: the precheck refused: %v", err)
	}
	// Block 150 of the batch replaced the spare (slot 2): applied, it voids
	// the producer's spare.
	if err := pubkeys.RecordSchemeBreak(150, pubkeys.Slot2); err != nil {
		t.Fatal(err)
	}
	err := VerifyEncryptionVotes(pausing, parent)
	if err == nil || !strings.Contains(err.Error(), "refusing to pause") {
		t.Fatalf("the authoritative pass: %v, want the producer refusal", err)
	}
}

// Minor 3, fix round 1: the spare-replacement quorum reached through
// VerifyEncryptionVotes with enough votes. With the un-pause quorum alone the
// refused case would pass.
func TestSpareReplacementQuorumThroughVerifyEncryptionVotes(t *testing.T) {
	for _, c := range []struct {
		name    string
		bigKeys byte
		ok      bool
	}{
		{"three quarters of the stake on keys the replacement voids", pubkeys.Slot2, false},
		{"every key survives", pubkeys.Slot1, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			logger.InitLogger()
			primaryOnlyStageBKey(t)
			saved := account.StakingAccounts
			t.Cleanup(func() { account.StakingAccounts = saved })
			for i := range account.StakingAccounts {
				account.StakingAccounts[i] = account.StakingAccountsType{AllStakingAccounts: map[[20]byte]account.StakingAccount{}}
			}
			min := common.MinStakingForNode
			small, big := keyedValidator(t, 1, pubkeys.Slot1), keyedValidator(t, 2, c.bigKeys)
			for id, s := range map[int]struct {
				op     common.Address
				amount int64
			}{1: {small, min}, 2: {big, 3 * min}} {
				var a [20]byte
				copy(a[:], s.op.GetBytes())
				account.StakingAccounts[id].AllStakingAccounts[a] = account.StakingAccount{
					StakedBalance: s.amount, Address: a, OperationalAccount: true, OperationalSince: int64(id)}
				account.RecordOperatorCandidate(id, 0)
			}
			primary, spare := liveCfg(t)
			want := replacementSpare(t)
			parent := blockWithEnc(101, primary, spare)
			blk := blockWithEnc(102, primary, want)
			blk.BaseBlock.BaseHeader.OperatorAccount = small // its key survives
			signer := freshPrimaryKey(t)
			for _, id := range []uint8{1, 2} {
				n := nonceTxWithVotes(id, 101, nil, want)
				n.TxParam = transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: testAddress(0x40 + id), SendingTime: 1}
				signer.signNonce(t, n)
				blk.BaseBlock.OracleProofs = append(blk.BaseBlock.OracleProofs, n.GetBytes())
			}
			err := VerifyEncryptionVotes(blk, parent)
			if c.ok && err != nil {
				t.Fatalf("a voted replacement with surviving keys was refused: %v", err)
			}
			if !c.ok && (err == nil || !strings.Contains(err.Error(), "refusing to replace the spare")) {
				t.Fatalf("%v, want the spare-replacement quorum refusal", err)
			}
		})
	}
}

// Final fix wave N4: the sequence of headers the guard exists for. Block 100
// has the primary paused; the validators' new primary keys arrived vouched
// for by the spare at 100. Block 101 un-pauses the primary (one slot, the
// un-pause quorum counts those keys); block 102 replaces the spare (one slot)
// and would void them all: refused, as is doing both in one block (by the
// shape rule, the spare being live in the parent). The same
// replacement a maturity period after the keys passes.
func TestUnpauseThenSpareReplacementAsAHeaderSequence(t *testing.T) {
	logger.InitLogger()
	primaryOnlyStageBKey(t)
	saved := account.StakingAccounts
	t.Cleanup(func() { account.StakingAccounts = saved })
	for i := range account.StakingAccounts {
		account.StakingAccounts[i] = account.StakingAccountsType{AllStakingAccounts: map[[20]byte]account.StakingAccount{}}
	}
	min := common.MinStakingForNode
	ops := []common.Address{keyedValidator(t, 1, pubkeys.Slot2), keyedValidator(t, 2, pubkeys.Slot2)}
	for i, op := range ops {
		var a [20]byte
		copy(a[:], op.GetBytes())
		account.StakingAccounts[i+1].AllStakingAccounts[a] = account.StakingAccount{
			StakedBalance: 2 * min, Address: a, OperationalAccount: true, OperationalSince: int64(i + 1)}
		account.RecordOperatorCandidate(i+1, 0)
	}
	primary, spare := liveCfg(t)
	paused := encCfg(t, common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), true)
	want := replacementSpare(t)

	h100 := blockWithEnc(100, paused, spare)
	h101 := blockWithEnc(101, primary, spare)
	if ch, err := checkEncryptionSlotChanges(h101, h100); err != nil || !ch[0] || ch[1] {
		t.Fatalf("the un-pause at 101: changed %v, %v", ch, err)
	}
	if err := checkSchemeChangeKeyQuorums(primary, h100, true, account.LiveView(101)); err != nil {
		t.Fatalf("the un-pause quorum refused keys in force: %v", err)
	}
	h102 := blockWithEnc(102, primary, want)
	h102.BaseBlock.BaseHeader.OperatorAccount = ops[0]
	if ch, err := checkEncryptionSlotChanges(h102, h101); err != nil || ch[0] || !ch[1] {
		t.Fatalf("the spare replacement at 102 as a shape: changed %v, %v", ch, err)
	}
	if err := checkSchemeChangeKeyQuorums(want, h101, false, account.LiveView(102)); err == nil {
		t.Fatal("a spare replacement right after the un-pause, voiding every validator's primary key, passed the quorum")
	}
	if err := checkPauseLeavesRegisteredKey(h102, h101, want, false); err == nil {
		t.Fatal("a producer whose only primary key the replacement voids was accepted")
	}
	// Both in one block: refused (the shape rule or the one-slot rule).
	both := blockWithEnc(101, primary, want)
	if _, err := checkEncryptionSlotChanges(both, h100); err == nil {
		t.Fatal("un-pause and spare replacement in one block passed")
	}

	later := 100 + common.RecoveryCommitMaturityBlocks
	parent := blockWithEnc(later-1, primary, spare)
	if err := checkSchemeChangeKeyQuorums(want, parent, false, account.LiveView(later)); err != nil {
		t.Fatalf("the replacement a maturity period after the keys was refused: %v", err)
	}
	hl := blockWithEnc(later, primary, want)
	hl.BaseBlock.BaseHeader.OperatorAccount = ops[0]
	if err := checkPauseLeavesRegisteredKey(hl, parent, want, false); err != nil {
		t.Fatalf("the producer a maturity period later was refused: %v", err)
	}
}
