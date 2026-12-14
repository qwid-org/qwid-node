package account

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func TestRecordViewUsesParentMaturityAndBlockOperator(t *testing.T) {
	var records [256]Delegated
	const n = 7
	const start = 10
	first := [common.AddressLength]byte{1}
	next := [common.AddressLength]byte{2}
	records[n] = Delegated{
		Total: common.MinStakingForNode, Operator: first, PendingOperator: next, PendingSince: start,
		Schedule: []HeightAmount{{Height: start, Amount: 1}},
	}
	for _, h := range []int64{start + 1, start + common.MinNumberOfBlocksInStake, start + common.MinNumberOfBlocksInStake + 1, start + common.OperatorChangeDelayBlocks - 1, start + common.OperatorChangeDelayBlocks} {
		view := NewDelegatedView(&records, h)
		want := int64(common.MinStakingForNode)
		if h <= start+common.MinNumberOfBlocksInStake {
			want--
		}
		op := first
		if h >= start+common.OperatorChangeDelayBlocks {
			op = next
		}
		if view.Matured(n) != want || view.EAll() != want || !view.IsTop128StakingNode(n, common.Address{ByteValue: op}) {
			t.Fatalf("height %d: matured %d, E_all %d, operator %x", h, view.Matured(n), view.EAll(), view.Operator(n).ByteValue)
		}
	}
}

func TestConcurrentRewardCreditsPreserveEveryAmount(t *testing.T) {
	t.Cleanup(SnapshotStateForTest())
	ResetStakingForTest()
	addr := [common.AddressLength]byte{3}
	WithWriterForTest(func() {
		defer TakeWriterForTest()()

		if err := SetGenesisStake(addr, 1, common.MinStakingUser, 0, 0, 1, false); err != nil {
			t.Fatal(err)
		}
	})
	const count = 64
	done := make(chan error, count)
	for i := 0; i < count; i++ {
		go func() {
			defer TakeWriterForTest()()
			done <- CreditReward(1, addr, 1, 1)
		}()
	}
	for i := 0; i < count; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if got := GetStakingEntry(1, addr).Rewards; got != count {
		t.Fatalf("credits total %d, want %d", got, count)
	}
}

func TestStakingFamilySnapshotsDetachValuesAndDeleteDefaultRecords(t *testing.T) {
	defer TakeWriterForTest()()

	UseMemStoreForTest()
	family := &liveStaking
	addr := [common.AddressLength]byte{9}
	d := Delegated{Total: 7, Stakers: 1, Schedule: []HeightAmount{{Height: 10, Amount: 7}}}
	e := StakingEntry{Stake: 7, Staker: addr, Deposits: []HeightAmount{{Height: 10, Amount: 7}}}
	family.putDelegated(2, d)
	family.putEntry(2, e)
	d.Schedule[0].Amount = 1
	e.Deposits[0].Amount = 1
	if family.delegated[2].Schedule[0].Amount != 7 || family.entry(2, addr).Deposits[0].Amount != 7 {
		t.Fatal("staking records retain caller-owned slices")
	}
	BindStore(family.kv)
	ReloadMirrors()
	restored := &liveStaking
	if got := NewDelegatedView(&restored.delegated, 50).Matured(2); got != 7 {
		t.Fatalf("matured stake after restore %d", got)
	}
	if got := restored.entry(2, addr); got.Staker != addr || got.Stake != 7 || got.Deposits[0].Amount != 7 {
		t.Fatalf("restored entry %+v", got)
	}
	restored.putDelegated(2, Delegated{})
	restored.putEntry(2, StakingEntry{Staker: addr})
	if len(testRecords(restored.kv)) != 0 || restored.delegated[2].Total != 0 || restored.entry(2, addr).Stake != 0 {
		t.Fatal("default staking records survived deletion")
	}
}
