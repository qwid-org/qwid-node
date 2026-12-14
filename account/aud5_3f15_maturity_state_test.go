package account

import (
	"bytes"
	"math/rand"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func TestOnlyStakeChangeCutsDeposits(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStakingForTest()
	addr := [common.AddressLength]byte{0x36}
	const n = 2
	const h = int64(100)
	if err := Stake(addr, n, common.MinStakingUser, h, 1000, false); err != nil {
		t.Fatal(err)
	}
	before := GetStakingEntry(n, addr)
	if len(before.Deposits) != 1 {
		t.Fatalf("missing deposit: %+v", before)
	}
	if err := CreditReward(n, addr, 17, h+100); err != nil {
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
	op := [common.AddressLength]byte{0xce}
	for i := 1; i <= 10000; i++ {
		a := [common.AddressLength]byte{byte(i), byte(i >> 8)}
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
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	a := [common.AddressLength]byte{0x52}
	if err := SetGenesisStake(a, 1, 1000, 0, 0, 10, false); err != nil {
		t.Fatal(err)
	}
	if err := CreditReward(1, a, 121, 5); err != nil {
		t.Fatal(err)
	}
	SetBalance(a, 75)
	if err := WithdrawReward(a, 1, -11, 6); err != nil {
		t.Fatal(err)
	}
	if err := Unstake(a, 1, -1000, 100, 150); err != nil {
		t.Fatal(err)
	}
	want := SupplyTotals{Balances: 86, Rewards: 110}
	before := ScansForTest()
	if got := Totals(); got != want {
		t.Fatalf("supply %+v, want %+v", got, want)
	}
	if !assertBalances && ScansForTest() != before {
		t.Fatal("supply read scanned staking or account records")
	}
}

func TestDelegatedAggregatesAfterTwoThousandStakeChanges(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStakingForTest()
	const ids = 4
	const owners = 12
	type position struct {
		stake, lastOwner int64
		deposits         []HeightAmount
	}
	var positions [ids][owners]position
	r := rand.New(rand.NewSource(315))
	payer := [common.AddressLength]byte{99}
	for h := int64(100); h < 2100; h++ {
		id, k := r.Intn(ids), r.Intn(owners)
		a := [common.AddressLength]byte{byte(k + 1)}
		pos := &positions[id][k]
		amount := int64(1 + r.Intn(10000))
		if pos.stake > 0 && h-pos.lastOwner >= common.MinNumberOfBlocksInStake && r.Intn(4) == 0 {
			amount = min(amount, pos.stake)
			if err := Unstake(a, id+1, -amount, h, h); err != nil {
				t.Fatalf("height %d: %v", h, err)
			}
			pos.stake -= amount
			pos.lastOwner = h
			if pos.stake == 0 {
				pos.deposits = nil
			}
		} else {
			if err := StakeLockedFor(a, payer, id+1, amount, amount, amount, h, h, 1); err != nil {
				t.Fatalf("height %d: %v", h, err)
			}
			pos.stake += amount
			pos.deposits = append(pos.deposits, HeightAmount{Height: h, Amount: amount})
		}
		d := GetDelegated(id + 1)
		var total int64
		var stakers uint32
		for _, p := range positions[id] {
			total += p.stake
			if p.stake > 0 {
				stakers++
			}
		}
		if total != d.Total || stakers != d.Stakers || len(d.Schedule) > 37 {
			t.Fatalf("height %d aggregate %+v", h, d)
		}
		for p := h; p <= h+common.MinNumberOfBlocksInStake; p++ {
			var want int64
			for _, entry := range positions[id] {
				mature := entry.stake
				for _, dep := range entry.deposits {
					if dep.Height > p-common.MinNumberOfBlocksInStake {
						mature -= dep.Amount
					}
				}
				want += max(0, mature)
			}
			if got := MaturedStakeInDelegatedAccount(id+1, p); got != want {
				t.Fatalf("height %d parent %d: matured %d, want %d", h, p, got, want)
			}
		}
		var supply int64
		for _, group := range positions {
			for _, entry := range group {
				supply += entry.stake
			}
		}
		if got := Totals().Staked; got != supply {
			t.Fatalf("height %d staked %d, want %d", h, got, supply)
		}
	}
}

func TestScheduleAtMost37Items(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStakingForTest()
	for h := int64(1); h <= 60; h++ {
		if err := StakeLockedFor([common.AddressLength]byte{1}, [common.AddressLength]byte{2}, 3, 100, 100, 100, h, h, 1); err != nil {
			t.Fatal(err)
		}
		want := int(min(h, common.MinNumberOfBlocksInStake+1))
		d, e := GetDelegated(3), GetStakingEntry(3, [common.AddressLength]byte{1})
		if len(d.Schedule) != want || len(e.Deposits) != want {
			t.Fatalf("height %d: schedule %d, deposits %d, want %d", h, len(d.Schedule), len(e.Deposits), want)
		}
	}
}
