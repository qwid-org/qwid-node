package account

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func TestLiveSettlementBeforeStakeChange(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	a, b := [common.AddressLength]byte{1}, [common.AddressLength]byte{2}
	if err := SetGenesisStake(a, 1, 3, 0, 0, 0, false); err != nil {
		t.Fatal(err)
	}
	if err := SetGenesisStake(b, 1, 1, 0, 0, 0, false); err != nil {
		t.Fatal(err)
	}
	for h := int64(1); h <= 3; h++ {
		if err := DistributeReward(1, 8, h); err != nil {
			t.Fatal(err)
		}
	}
	if err := Stake(a, 1, 4, 50, 50, false); err != nil {
		t.Fatal(err)
	}
	for h := int64(51); h <= 53; h++ {
		if err := DistributeReward(1, 8, h); err != nil {
			t.Fatal(err)
		}
	}
	if got := Withdrawable(1, a); got != 39 {
		t.Fatalf("withdrawable %d want 39", got)
	}
	if err := WithdrawReward(a, 1, -40, 54); err == nil {
		t.Fatal("excess withdrawal accepted")
	}
	if err := WithdrawReward(a, 1, -39, 54); err != nil {
		t.Fatal(err)
	}
	if GetBalance(a) != 39 || Withdrawable(1, a) != 0 || Totals().Rewards != 9 {
		t.Fatal("withdrawal did not conserve minted supply")
	}
	if !AccumulatorInvariantHolds(GetDelegated(1), AllStakingEntriesForTest(1)) {
		t.Fatal("accumulator invariant")
	}
}
