package account

import (
	"github.com/qwid-org/qwid-node/common"
	"testing"
)

func TestBindExpiryBoundaryPinned(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	key := [32]byte{1}
	bind := RecoveryBind{Height: 10}
	SetRecoveryBindForTest(key, bind)
	end := bind.Height + common.RecoveryBindExpiryBlocks
	if n := PruneRecoveryBinds(end); n != 0 {
		t.Fatalf("removed %d binds at expiry", n)
	}
	if got, ok := GetRecoveryBind(key); !ok || got != bind {
		t.Fatal("bind missing at expiry")
	}
	if n := PruneRecoveryBinds(end + 1); n != 1 {
		t.Fatalf("removed %d binds after expiry", n)
	}
	if _, ok := GetRecoveryBind(key); ok {
		t.Fatal("expired bind remains")
	}
}

func TestCommitMaturityBoundaryPinned(t *testing.T) {
	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	const start = 10
	end := int64(start) + common.RecoveryCommitMaturityBlocks
	a := Account{Address: [common.AddressLength]byte{1}, RecoveryCommit: [common.AddressLength]byte{2}, SpareCommit: [common.AddressLength]byte{3}}
	newRecovery, newSpare := [common.AddressLength]byte{4}, [common.AddressLength]byte{5}
	a.SetCommitments(newSpare, newRecovery, start, false)
	if a.EffectiveRecoveryCommit(end-1) != a.RecoveryCommit || a.EffectiveSpareCommit(end-1) != a.SpareCommit || a.EffectiveRecoveryCommit(end) != newRecovery || a.EffectiveSpareCommit(end) != newSpare {
		t.Fatal("commitment pair switched at the wrong height")
	}
	for _, h := range []int64{end - 1, end} {
		SetAccountForTest(a)
		VoidPendingRecoveryCommits(h)
		got := GetAccount(a.Address, end)
		if h == end-1 && (got.RecoveryCommit != a.RecoveryCommit || got.SpareCommit != a.SpareCommit) || h == end && (got.RecoveryCommit != newRecovery || got.SpareCommit != newSpare) {
			t.Fatalf("wrong pair after break at %d", h)
		}
	}
}

func TestPolicyPromotionBoundaryPinned(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	const start = 10
	due := int64(start) + common.RecoveryCommitMaturityBlocks - 1
	a := Account{Address: [common.AddressLength]byte{3}, PendingTransactionDelay: 12, PolicyPendingHeight: start}
	SetAccountForTest(a)
	if PromoteDuePolicies(due-1) != 0 || PromoteDuePolicies(due) != 1 || GetAccount(a.Address, due).TransactionDelay != 12 {
		t.Fatal("policy promotion boundary changed")
	}
	for _, h := range []int64{start, due} {
		SetAccountForTest(a)
		if VoidPendingPolicies(h) != 1 || PromoteDuePolicies(due) != 0 || GetAccount(a.Address, due).PolicyInForce() {
			t.Fatalf("break at %d retained the policy", h)
		}
	}
}

func TestStakeChangedAtAndOperationalSincePinned(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	owner, payer := [common.AddressLength]byte{1}, common.Address{ByteValue: [common.AddressLength]byte{2}}
	check := func(changed, since, last int64, operates bool) {
		t.Helper()
		e := GetStakingEntry(1, owner)
		if d := GetDelegated(1); d.StakeChangedAt != changed || e.OperationalSince != since || e.LastStakeHeight != last || e.Operational != operates {
			t.Fatalf("stake changed %d, operator since %d, last stake %d, operational %v", d.StakeChangedAt, e.OperationalSince, e.LastStakeHeight, e.Operational)
		}
	}
	if err := Stake(owner, 1, common.MinStakingUser, 100, 1000, true); err != nil {
		t.Fatal(err)
	}
	check(1000, 1000, 100, true)
	const lock = 1000
	if err := StakeLockedFor(owner, payer.ByteValue, 1, lock, lock, MinLockRelease(lock), 101, 1010, 1); err != nil {
		t.Fatal(err)
	}
	check(1010, 1000, 100, true)
	if _, err := VoidLocks(1, 101, 1011); err != nil {
		t.Fatal(err)
	}
	check(1011, 1000, 100, true)
	if err := CreditReward(1, owner, 20, 102); err != nil {
		t.Fatal(err)
	}
	check(1011, 1000, 100, true)
	if err := WithdrawReward(owner, 1, -20, 103); err != nil {
		t.Fatal(err)
	}
	check(1011, 1000, 100, true)
	if err := Unstake(owner, 1, -common.MinStakingUser, 136, 1360); err != nil {
		t.Fatal(err)
	}
	check(1360, 0, 136, false)
}
