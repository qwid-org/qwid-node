package account

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func TestOnlyStakeChangeCutsDeposits(t *testing.T) {
	t.Cleanup(SnapshotStateForTest())
	ResetStakingForTest()
	addr := [20]byte{0x36}
	const n = 2
	const h = int64(100)
	if err := Stake(addr, n, common.MinStakingUser, h, 1000, false); err != nil {
		t.Fatal(err)
	}
	before := GetStakingEntry(n, addr)
	if len(before.Deposits) != 1 {
		t.Fatalf("missing deposit: %+v", before)
	}
	if err := RewardStakerTransitional(addr[:], 17, h+100, n); err != nil {
		t.Fatal(err)
	}
	after := GetStakingEntry(n, addr)
	if after.Rewards != 17 {
		t.Fatalf("rewards %d", after.Rewards)
	}
	after.Rewards = 0
	if !bytes.Equal(EncodeStakingEntry(before), EncodeStakingEntry(after)) {
		t.Fatal("reward credit changed entry fields other than rewards")
	}
	if err := Unstake(addr, n, -common.MinStakingUser, h+100, 2000); err != nil {
		t.Fatal(err)
	}
	e := GetStakingEntry(n, addr)
	if len(e.Deposits) != 0 || e.LastStakeHeight != h+100 || e.Rewards != 17 {
		t.Fatalf("after full exit: %+v", e)
	}
}

func TestLiveViewReadsNoStakingEntries(t *testing.T) {
	t.Cleanup(SnapshotStateForTest())
	ResetStakingForTest()
	op := [20]byte{0xce}
	for i := 1; i <= 10000; i++ {
		a := [20]byte{byte(i), byte(i >> 8)}
		SetStakingEntryForTest(7, StakingEntry{Staker: a, Stake: common.MinStakingForNode/10000 + 1})
	}
	SetDelegatedForTest(7, func(d *Delegated) { d.Operator = op })
	before := EntryReadsForTest()
	v := LiveView(100)
	want := 10000 * (common.MinStakingForNode/10000 + 1)
	if v.Total(7) != want || v.Matured(7) != want || v.EAll() != want || v.EAtt() != 0 || !v.IsTop128StakingNode(7, common.Address{ByteValue: op}) {
		t.Fatal("incorrect delegated view")
	}
	if used := EntryReadsForTest() - before; used != 0 {
		t.Fatalf("view read %d staking entries", used)
	}
}

func TestSupplyTotalsPreserveEachComponent(t *testing.T) {
	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	a := [20]byte{0x52}
	if err := SetGenesisStake(a, 1, 1000, 0, 0, 10, false); err != nil {
		t.Fatal(err)
	}
	if err := RewardStakerTransitional(a[:], 121, 5, 1); err != nil {
		t.Fatal(err)
	}
	SetBalance(a, 75)
	if err := WithdrawReward(a, 1, -11, 6); err != nil {
		t.Fatal(err)
	}
	if err := Unstake(a, 1, -1000, 100, 150); err != nil {
		t.Fatal(err)
	}
	want := SupplyTotals{Balances: 75, Rewards: 110}
	before := ScansForTest()
	if got := Totals(); got != want {
		t.Fatalf("supply %+v, want %+v", got, want)
	}
	if !assertBalances && ScansForTest() != before {
		t.Fatal("supply read scanned staking or account records")
	}
}
