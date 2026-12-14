package account

import (
	"slices"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func TestStakingHistoryEvents(t *testing.T) {
	defer TakeWriterForTest()()

	withStakingTestDB(t)
	ResetStateForTest()
	owner, payer := [common.AddressLength]byte{1}, [common.AddressLength]byte{2}
	min := common.MinStakingUser
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(SetGenesisStake(owner, 2, min, 0, 0, 1, true))
	check(Stake(owner, 2, min, 50, 100, false))
	check(Unstake(owner, 2, -min, 86, 120))
	check(StakeLockedFor(owner, payer, 2, min, min, MinLockRelease(min), 90, 130, 1))
	check(StakeLocked(owner, 2, min, min, MinLockRelease(min), 122, 140, false, 1))
	check(CreditReward(2, owner, 13, 122))
	check(WithdrawReward(owner, 2, -7, 122))
	_, err := VoidLocks(1, 123, 150)
	check(err)
	events, seqs, next, err := ReadStakingEvents(owner, 0, 3)
	check(err)
	if !slices.Equal(seqs, []int64{6, 5, 4}) || next != 4 || events[0].Kind != EventLockUnlocked || events[0].Counterparty != owner || events[1].Kind != EventLockReturned || events[1].Counterparty != payer || events[2].Kind != EventRewardWithdrawal || events[2].Amount != 7 {
		t.Fatalf("first page %+v %v %d", events, seqs, next)
	}
	events, seqs, next, err = ReadStakingEvents(owner, next, 100)
	check(err)
	if !slices.Equal(seqs, []int64{3, 2, 1, 0}) || next != 0 || events[1].Kind != EventLockReceived || events[1].Counterparty != payer || events[2].Kind != EventUnstake || events[3].Kind != EventStake {
		t.Fatalf("second page %+v %v %d", events, seqs, next)
	}
	events, seqs, next, err = ReadStakingEvents(payer, 0, 100)
	check(err)
	if len(events) != 1 || events[0].Kind != EventLockPaid || events[0].Counterparty != owner {
		t.Fatalf("payer %+v", events)
	}
	got, ids, cursor, err := DecodeStakingEvents(EncodeStakingEvents(events, seqs, next))
	check(err)
	if !slices.Equal(events, got) || !slices.Equal(ids, seqs) || cursor != next {
		t.Fatal("wire page differs")
	}
}
