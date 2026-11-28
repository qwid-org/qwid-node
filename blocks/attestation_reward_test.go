package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

func TestAttestationRewardSplit(t *testing.T) {
	if p, s := AttestationRewardSplit(1_000_000); p != 1_000_000 || s != 0 {
		t.Fatalf("with attestations off the split is %d/%d, want the whole reward to the producer", p, s)
	}
	withAttestationsEnabled(t)
	p, s := AttestationRewardSplit(1_000_000)
	if p != 900_000 || s != 100_000/127 {
		t.Fatalf("split = %d/%d, want 900000/%d", p, s, 100_000/127)
	}
	if MintedReward(1_000_000, 3) != p+3*s {
		t.Fatal("minted reward is not the producer share plus one slot per attestation")
	}
	if MintedReward(1_000_000, 0) != p {
		t.Fatal("a block without attestations mints more than the producer share")
	}
}

func stakedBalanceRewards(n int, a common.Address) int64 {
	return account.GetStakingAccountByAddressBytes(a.GetBytes(), n).StakingRewards
}

// Each embedded attestation pays its account one slot, pro rata to that
// account's stakers (no operator fee, spec D-2); the producer's account gets
// the producer share as before.
func TestPayBlockRewardsPaysEveryAttestingAccountItsSlot(t *testing.T) {
	logger.InitLogger()
	withAttestationsEnabled(t)
	k := registeredStageBKey(t)
	initTestStaking()
	producer, delegator := testAddress(0x51), testAddress(0x52)
	if err := account.Stake(producer.GetBytes(), common.MinStakingForNode, 100, 1, 1, true, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := account.Stake(k.addr.GetBytes(), 3_000_000_000, 100, 1, 5, true, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := account.Stake(delegator.GetBytes(), 1_000_000_000, 100, 1, 5, false, 0, 0); err != nil {
		t.Fatal(err)
	}
	const lastSupply = int64(1_000_000_000_000)
	R := account.GetReward(lastSupply)
	p, s := AttestationRewardSplit(R)
	minted := MintedReward(R, 1)

	bl := Block{BaseBlock: BaseBlock{
		BaseHeader: BaseHeader{Height: 10, PreviousHash: common.Hash{0x11},
			DelegatedAccount: common.GetDelegatedAccountAddress(1), OperatorAccount: producer},
		RewardPercentage: 0,
		Supply:           lastSupply + minted,
	}}
	bl.BaseBlock.Attestations = [][]byte{attestationFor(t, k, 5, 10, common.Hash{0x11})}

	if err := payBlockRewards(bl, minted); err != nil {
		t.Fatal(err)
	}
	if got := stakedBalanceRewards(1, producer); got != p {
		t.Fatalf("producer got %d, want the producer share %d", got, p)
	}
	op, del := stakedBalanceRewards(5, k.addr), stakedBalanceRewards(5, delegator)
	if op+del != s {
		t.Fatalf("the attesting account got %d, want one slot %d", op+del, s)
	}
	if del != s/4 {
		t.Fatalf("the delegator got %d, want its quarter %d", del, s/4)
	}
}

func TestPayBlockRewardsRefusesAWrongMintedAmount(t *testing.T) {
	logger.InitLogger()
	withAttestationsEnabled(t)
	k := registeredStageBKey(t)
	initTestStaking()
	producer := testAddress(0x51)
	if err := account.Stake(producer.GetBytes(), common.MinStakingForNode, 100, 1, 1, true, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := account.Stake(k.addr.GetBytes(), 3_000_000_000, 100, 1, 5, true, 0, 0); err != nil {
		t.Fatal(err)
	}
	const lastSupply = int64(1_000_000_000_000)
	R := account.GetReward(lastSupply)
	minted := MintedReward(R, 1) + 1
	bl := Block{BaseBlock: BaseBlock{
		BaseHeader: BaseHeader{Height: 10, PreviousHash: common.Hash{0x11},
			DelegatedAccount: common.GetDelegatedAccountAddress(1), OperatorAccount: producer},
		Supply: lastSupply + minted,
	}}
	bl.BaseBlock.Attestations = [][]byte{attestationFor(t, k, 5, 10, common.Hash{0x11})}
	if err := payBlockRewards(bl, minted); err == nil {
		t.Fatal("a reward that is not the producer share plus one slot per attestation was paid")
	}
}

// With attestations off the producer's account gets the whole reward, as
// before.
func TestPayBlockRewardsWithoutAttestationsPaysTheProducerAll(t *testing.T) {
	logger.InitLogger()
	withBalanceTestDB(t)
	initTestStaking()
	producer := testAddress(0x51)
	if err := account.Stake(producer.GetBytes(), common.MinStakingForNode, 100, 1, 1, true, 0, 0); err != nil {
		t.Fatal(err)
	}
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10,
		DelegatedAccount: common.GetDelegatedAccountAddress(1), OperatorAccount: producer}}}
	if err := payBlockRewards(bl, 12345); err != nil {
		t.Fatal(err)
	}
	if got := stakedBalanceRewards(1, producer); got != 12345 {
		t.Fatalf("producer got %d, want 12345", got)
	}
}

// The block's supply grows by the producer share plus one slot per embedded
// attestation - not by the whole reward.
func TestSupplyCheckCountsTheAttestationSlots(t *testing.T) {
	logger.InitLogger()
	withAttestationsEnabled(t)
	k := registeredStageBKey(t)
	fund(k.addr)
	last := parentAt(t, 99)
	R := account.GetReward(last.GetBlockSupply())
	blk := childOf(last)
	blk.BaseBlock.Attestations = [][]byte{attestationFor(t, k, 5, 100, common.Hash{})}

	blk.BaseBlock.Supply = last.GetBlockSupply() + MintedReward(R, 1)
	minted, _, err := CheckBlockTransfers(blk, last, nil, true)
	if err != nil {
		t.Fatalf("a block minting the producer share and one slot was refused: %v", err)
	}
	if minted != MintedReward(R, 1) {
		t.Fatalf("CheckBlockTransfers reports %d minted, want %d", minted, MintedReward(R, 1))
	}
	blk.BaseBlock.Supply = last.GetBlockSupply() + R
	if _, _, err := CheckBlockTransfers(blk, last, nil, true); err == nil {
		t.Fatal("a block minting the whole reward despite attestations was accepted")
	}
}

// A slot whose account can no longer take it - its stake left in this very
// block - goes to the producer, so the block pays out exactly what it minted.
func TestAnUnpayableAttestationSlotGoesToTheProducer(t *testing.T) {
	logger.InitLogger()
	withAttestationsEnabled(t)
	k := registeredStageBKey(t)
	initTestStaking()
	producer := testAddress(0x51)
	if err := account.Stake(producer.GetBytes(), common.MinStakingForNode, 100, 1, 1, true, 0, 0); err != nil {
		t.Fatal(err)
	}
	const lastSupply = int64(1_000_000_000_000)
	R := account.GetReward(lastSupply)
	p, s := AttestationRewardSplit(R)
	minted := MintedReward(R, 1)
	bl := Block{BaseBlock: BaseBlock{
		BaseHeader: BaseHeader{Height: 10, PreviousHash: common.Hash{0x11},
			DelegatedAccount: common.GetDelegatedAccountAddress(1), OperatorAccount: producer},
		Supply: lastSupply + minted,
	}}
	// account 5 holds no stake at all any more
	bl.BaseBlock.Attestations = [][]byte{attestationFor(t, k, 5, 10, common.Hash{0x11})}
	if err := payBlockRewards(bl, minted); err != nil {
		t.Fatal(err)
	}
	if got := stakedBalanceRewards(1, producer); got != p+s {
		t.Fatalf("producer got %d, want its share plus the unpayable slot %d", got, p+s)
	}
}
