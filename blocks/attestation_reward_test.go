package blocks

import (
	"math/big"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// Without attestations a block mints the producer's share with attestations
// on, the whole reward with them off (stage 3E section 1.4).
func TestNoAttestationSettlementMintsTheProducerShare(t *testing.T) {
	parent := Block{BaseBlock: BaseBlock{Supply: 1_000_000_000_000}}
	R := account.GetReward(parent.GetBlockSupply())
	if s := NoAttestationSettlement(parent); s.Minted != R || s.Q != 0 || len(s.Payees) != 0 {
		t.Fatalf("with attestations off: %+v, want the whole reward %d to the producer", s, R)
	}
	withAttestationsEnabled(t)
	if s := NoAttestationSettlement(parent); s.Minted != R*900/1000 || s.Q != 0 || len(s.Payees) != 0 {
		t.Fatalf("a block without attestations: %+v, want the producer share %d only", s, R*900/1000)
	}
	if s := GenesisSettlement(12345); s.Minted != 12345 || len(s.Payees) != 0 {
		t.Fatalf("genesis settlement %+v, want all of the reward to the producer", s)
	}
}

func stakedBalanceRewards(n int, a common.Address) int64 {
	return account.Withdrawable(n, a.ByteValue)
}

// Independent fixed-point calculation for a distribution into a fresh record.
func firstAccrued(amount, stake, total int64) int64 {
	scaled := new(big.Int).Lsh(big.NewInt(amount), 64)
	scaled.Quo(scaled, big.NewInt(total))
	scaled.Mul(scaled, big.NewInt(stake))
	return scaled.Rsh(scaled, 64).Int64()
}

// Each counting attestation's pay goes into its account, pro rata to that
// account's stakers (no operator fee, spec D-2); the producer's account gets
// the rest of what was minted.
func TestPayBlockRewardsPaysEveryAttestingAccountItsShare(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	withAttestationsEnabled(t)
	k := registeredStageBKey(t)
	initTestStaking()
	producer, delegator := testAddress(0x51), testAddress(0x52)
	if err := account.Stake(producer.ByteValue, 1, common.MinStakingForNode, 100, 1, true); err != nil {
		t.Fatal(err)
	}
	if err := account.Stake(k.addr.ByteValue, 5, 3_000_000_000, 100, 1, true); err != nil {
		t.Fatal(err)
	}
	if err := account.Stake(delegator.ByteValue, 5, 1_000_000_000, 100, 1, false); err != nil {
		t.Fatal(err)
	}
	const p, pay = int64(9_000_000), int64(400_000)
	s := AttestationSettlement{Q: 3, Minted: p + pay, Payees: []AttestationPayee{{ID: 5, Signer: k.addr.ByteValue, Pay: pay}}}
	bl := Block{BaseBlock: BaseBlock{
		BaseHeader: BaseHeader{Height: 10, PreviousHash: common.Hash{0x11},
			DelegatedAccount: common.GetDelegatedAccountAddress(1), OperatorAccount: producer},
		RewardPercentage: 0,
	}}
	if err := payBlockRewards(bl, s); err != nil {
		t.Fatal(err)
	}
	if got := stakedBalanceRewards(1, producer); got != firstAccrued(p, common.MinStakingForNode, common.MinStakingForNode) {
		t.Fatalf("producer got %d, want the producer share %d", got, p)
	}
	op, del := stakedBalanceRewards(5, k.addr), stakedBalanceRewards(5, delegator)
	if account.GetDelegated(5).Unsettled != pay || op != firstAccrued(pay, 3_000_000_000, 4_000_000_000) {
		t.Fatalf("the attesting account got %d, want its pay %d", op+del, pay)
	}
	if del != firstAccrued(pay, 1_000_000_000, 4_000_000_000) {
		t.Fatalf("the delegator got %d, want its quarter %d", del, pay/4)
	}
}

// A settlement that pays the attestations more than it mints is refused.
func TestPayBlockRewardsRefusesAWrongMintedAmount(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	withAttestationsEnabled(t)
	k := registeredStageBKey(t)
	initTestStaking()
	producer := testAddress(0x51)
	if err := account.Stake(producer.ByteValue, 1, common.MinStakingForNode, 100, 1, true); err != nil {
		t.Fatal(err)
	}
	if err := account.Stake(k.addr.ByteValue, 5, 3_000_000_000, 100, 1, true); err != nil {
		t.Fatal(err)
	}
	s := AttestationSettlement{Minted: 100, Payees: []AttestationPayee{{ID: 5, Signer: k.addr.ByteValue, Pay: 101}}}
	bl := Block{BaseBlock: BaseBlock{
		BaseHeader: BaseHeader{Height: 10, PreviousHash: common.Hash{0x11},
			DelegatedAccount: common.GetDelegatedAccountAddress(1), OperatorAccount: producer},
	}}
	if err := payBlockRewards(bl, s); err == nil {
		t.Fatal("a settlement paying more than it mints was paid")
	}
}

// With attestations off the producer's account gets the whole reward, as
// before.
func TestPayBlockRewardsWithoutAttestationsPaysTheProducerAll(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	withBalanceTestDB(t)
	initTestStaking()
	producer := testAddress(0x51)
	if err := account.Stake(producer.ByteValue, 1, common.MinStakingForNode, 100, 1, true); err != nil {
		t.Fatal(err)
	}
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10,
		DelegatedAccount: common.GetDelegatedAccountAddress(1), OperatorAccount: producer}}}
	if err := payBlockRewards(bl, AttestationSettlement{Minted: 12345}); err != nil {
		t.Fatal(err)
	}
	if got := stakedBalanceRewards(1, producer); got != firstAccrued(12345, common.MinStakingForNode, common.MinStakingForNode) {
		t.Fatalf("producer got %d, want 12345", got)
	}
}

// The block's supply grows by what its settlement mints - the producer share
// plus the counting attestation's pay - not by the whole reward.
func TestSupplyCheckFollowsTheSettlement(t *testing.T) {
	logger.InitLogger()
	withAttestationsEnabled(t)
	k := primaryOnlyStageBKey(t)
	fund(k.addr)
	initTestStaking()
	operate(t, testAddress(0x51), 1, common.MinStakingForNode, 40)
	operate(t, k.addr, 5, 3_000_000_000, 40)
	operate(t, testAddress(0x53), 6, 3_000_000_000, 40) // an attester that does not attest
	last := parentAt(t, 99)
	last.BlockHash = common.Hash{0x11}
	R := account.GetReward(last.GetBlockSupply())
	blk := childOf(last)
	blk.BaseBlock.BaseHeader.PreviousHash = last.BlockHash
	blk.BaseBlock.Attestations = [][]byte{attestationFor(t, k, 5, 100, last.BlockHash)}
	s, err := SettleAttestations(account.LiveView(100), blk, last)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Payees) != 1 || s.Minted >= R {
		t.Fatalf("settlement %+v: want one payee and less than R = %d minted (half the attester stake attested)", s, R)
	}

	blk.BaseBlock.Supply = last.GetBlockSupply() + s.Minted
	minted, _, err := CheckBlockTransfers(blk, last, nil, true, s)
	if err != nil {
		t.Fatalf("a block minting its settlement was refused: %v", err)
	}
	if minted != s.Minted {
		t.Fatalf("CheckBlockTransfers reports %d minted, want %d", minted, s.Minted)
	}
	blk.BaseBlock.Supply = last.GetBlockSupply() + R
	if _, _, err := CheckBlockTransfers(blk, last, nil, true, s); err == nil {
		t.Fatal("a block minting the whole reward despite its settlement was accepted")
	}
}

// Pay an account can no longer take - its stake left in this very block -
// goes to the producer, so the block pays out exactly what it minted
// (ruling R5).
func TestAnUnpayableAttestationShareGoesToTheProducer(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	withAttestationsEnabled(t)
	k := registeredStageBKey(t)
	initTestStaking()
	producer := testAddress(0x51)
	if err := account.Stake(producer.ByteValue, 1, common.MinStakingForNode, 100, 1, true); err != nil {
		t.Fatal(err)
	}
	const p, pay = int64(9_000_000), int64(1_000_000)
	s := AttestationSettlement{Minted: p + pay, Payees: []AttestationPayee{{ID: 5, Signer: k.addr.ByteValue, Pay: pay}}}
	bl := Block{BaseBlock: BaseBlock{
		BaseHeader: BaseHeader{Height: 10, PreviousHash: common.Hash{0x11},
			DelegatedAccount: common.GetDelegatedAccountAddress(1), OperatorAccount: producer},
	}}
	// account 5 holds no stake at all any more
	if err := payBlockRewards(bl, s); err != nil {
		t.Fatal(err)
	}
	if got := stakedBalanceRewards(1, producer); got != firstAccrued(p+pay, common.MinStakingForNode, common.MinStakingForNode) {
		t.Fatalf("producer got %d, want its share plus the unpayable pay %d", got, p+pay)
	}
}
