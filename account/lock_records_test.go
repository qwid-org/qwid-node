package account

import (
	"bytes"
	"math"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

func lockAddr(b byte) [common.AddressLength]byte {
	var a [common.AddressLength]byte
	a[0] = b
	a[19] = 0x5A
	return a
}

func addrOf(a [common.AddressLength]byte) common.Address {
	return common.Address{ByteValue: a}
}

// Stage 2C (spec section 5): the remaining locked amount saturates at 0 once
// the lock's age reaches ceil(locked/release). LockedAmount - age*release
// overflowed int64 for a large fast lock and read as locked again.
func TestLockedRemainderSaturates(t *testing.T) {
	logger.InitLogger()
	initTestStakingAccounts()
	owner := lockAddr(0x61)
	sa := StakingAccount{
		StakedBalance:   1e15,
		LockedAmount:    []int64{1e15},
		ReleasePerBlock: []int64{1e15},
		LockedInitBlock: []int64{0},
		StakingDetails:  map[int64][]StakingDetail{},
		Address:         owner,
	}
	if got := sa.LockedRemainder(0, 1e4); got != 0 {
		t.Fatalf("LockedRemainder(age 1e4) = %d, want 0", got)
	}
	StakingRWMutex.Lock()
	StakingAccounts[3].AllStakingAccounts[owner] = sa
	StakingRWMutex.Unlock()
	locked, err := GetLockedAmount(owner[:], 1e4, 3)
	if err != nil || locked != 0 {
		t.Fatalf("GetLockedAmount at age 1e4 = %d, %v; want 0", locked, err)
	}
	if err := StakeChangeRefusal(owner[:], -1e15, 1e4, 3); err != nil {
		t.Fatalf("a fully released lock still refuses the unstake: %v", err)
	}
}

func TestLockedRemainderSchedule(t *testing.T) {
	sa := StakingAccount{
		LockedAmount:    []int64{1000, 10, common.MaxTotalSupply, common.MaxTotalSupply, 7},
		ReleasePerBlock: []int64{300, 10, 1, common.MaxTotalSupply, 0},
		LockedInitBlock: []int64{100, 0, 0, 5, 0},
	}
	cases := []struct {
		i      int
		height int64
		want   int64
	}{
		{0, 50, 1000},  // made after the height asked about: all locked
		{0, 100, 1000}, // age 0
		{0, 101, 700},
		{0, 103, 100},
		{0, 104, 0}, // ceil(1000/300) = 4
		{0, math.MaxInt64, 0},
		{1, 1, 0},
		{2, 1, common.MaxTotalSupply - 1},
		{2, math.MaxInt64, 0},
		{2, common.MaxTotalSupply, 0},
		{2, common.MaxTotalSupply - 1, 1},
		{3, 6, 0},
		{3, math.MaxInt64, 0},
		{4, math.MaxInt64, 7}, // release 0 (a state the schedule rule never admits): stays locked
	}
	for _, c := range cases {
		if got := sa.LockedRemainder(c.i, c.height); got != c.want {
			t.Errorf("LockedRemainder(%d, %d) = %d, want %d", c.i, c.height, got, c.want)
		}
	}
}

// OwnStake is the staked balance less what other addresses locked into it
// and has not released yet.
func TestOwnStakeLeavesOutThirdPartyLocks(t *testing.T) {
	owner, other := lockAddr(0x62), lockAddr(0x63)
	sa := StakingAccount{
		StakedBalance:   10_000,
		LockedAmount:    []int64{1000, 3000},
		ReleasePerBlock: []int64{100, 1000},
		LockedInitBlock: []int64{10, 10},
		LockSender:      []common.Address{addrOf(owner), addrOf(other)},
		LockSlots:       []byte{1, 2},
		Address:         owner,
	}
	if got := sa.OwnStake(10); got != 7000 {
		t.Fatalf("OwnStake(10) = %d, want 7000", got)
	}
	if got := sa.OwnStake(12); got != 9000 {
		t.Fatalf("OwnStake(12) = %d, want 9000", got)
	}
	if got := sa.OwnStake(13); got != 10_000 {
		t.Fatalf("OwnStake(13) = %d, want 10000", got)
	}
	// Remainders beyond int64 together: the sum saturates and OwnStake is 0,
	// never a wrapped value.
	big := StakingAccount{
		StakedBalance:   common.MaxTotalSupply,
		LockedAmount:    []int64{math.MaxInt64, math.MaxInt64},
		ReleasePerBlock: []int64{1, 1},
		LockedInitBlock: []int64{0, 0},
		LockSender:      []common.Address{addrOf(other), addrOf(other)},
		LockSlots:       []byte{0, 0},
		Address:         owner,
	}
	if got := big.OwnStake(1); got != 0 {
		t.Fatalf("OwnStake with saturating remainders = %d, want 0", got)
	}
}

// Every lock records its sender and slot mask; a third-party lock into an
// address with no staking entry yet works.
func TestLocksRecordSenderAndSlots(t *testing.T) {
	logger.InitLogger()
	initTestStakingAccounts()
	owner, payer := lockAddr(0x64), lockAddr(0x65)
	amount := common.MinStakingUser
	if err := StakeLockedFor(owner[:], amount, 120, 2, 4, amount, amount, addrOf(payer), 2); err != nil {
		t.Fatalf("third-party lock into a fresh address: %v", err)
	}
	if err := StakeLocked(owner[:], amount, 130, 3, 4, false, amount, amount, 1); err != nil {
		t.Fatalf("own lock: %v", err)
	}
	acc := GetStakingAccountByAddressBytes(owner[:], 4)
	if len(acc.LockSender) != 2 || len(acc.LockSlots) != 2 {
		t.Fatalf("lock records %d senders, %d masks; want 2, 2", len(acc.LockSender), len(acc.LockSlots))
	}
	if acc.LockSender[0].ByteValue != payer || acc.LockSlots[0] != 2 {
		t.Fatalf("third-party lock recorded %x / %d", acc.LockSender[0].ByteValue, acc.LockSlots[0])
	}
	if acc.LockSender[1].ByteValue != owner || acc.LockSlots[1] != 1 {
		t.Fatalf("own lock recorded %x / %d", acc.LockSender[1].ByteValue, acc.LockSlots[1])
	}
	if got := acc.OwnStake(120); got != amount {
		t.Fatalf("OwnStake(120) = %d, want only the own lock's %d", got, amount)
	}
	if got := acc.OwnStake(121); got != 2*amount {
		t.Fatalf("OwnStake(121) = %d, want %d once the third-party lock released", got, 2*amount)
	}
}

// The apply pass refuses a lock without a schedule, as Verify does.
func TestStakeRefusesLockWithoutSchedule(t *testing.T) {
	logger.InitLogger()
	initTestStakingAccounts()
	owner, payer := lockAddr(0x66), lockAddr(0x67)
	if err := StakeLockedFor(owner[:], 1000, 120, 2, 4, 1000, 0, addrOf(payer), 1); err == nil {
		t.Fatal("a lock that never releases applied")
	}
	if err := StakeLocked(owner[:], common.MaxLockBlocks*10, 120, 2, 4, false, common.MaxLockBlocks*10, 9, 1); err == nil {
		t.Fatal("a lock longer than MaxLockBlocks applied")
	}
}

// Unstaking removes released locks from all five parallel slices together.
func TestUnstakeKeepsLockRecordsParallel(t *testing.T) {
	logger.InitLogger()
	initTestStakingAccounts()
	owner, other := lockAddr(0x68), lockAddr(0x69)
	sa := StakingAccount{
		StakedBalance:   1000,
		LockedAmount:    []int64{10, 900, 10},
		ReleasePerBlock: []int64{10, 1, 10},
		LockedInitBlock: []int64{0, 0, 0},
		LockSender:      []common.Address{addrOf(owner), addrOf(other), addrOf(owner)},
		LockSlots:       []byte{1, 2, 3},
		StakingDetails:  map[int64][]StakingDetail{},
		Address:         owner,
	}
	StakingRWMutex.Lock()
	StakingAccounts[22].AllStakingAccounts[owner] = sa
	StakingRWMutex.Unlock()
	h := common.MinNumberOfBlocksInStake + 5
	if err := Unstake(owner[:], -10, h, h, 22); err != nil {
		t.Fatal(err)
	}
	res := GetStakingAccountByAddressBytes(owner[:], 22)
	if len(res.LockedAmount) != 1 || len(res.LockSender) != 1 || len(res.LockSlots) != 1 {
		t.Fatalf("slices after unstake: %d amounts, %d senders, %d masks", len(res.LockedAmount), len(res.LockSender), len(res.LockSlots))
	}
	if res.LockSender[0].ByteValue != other || res.LockSlots[0] != 2 {
		t.Fatalf("the surviving lock lost its record: %x / %d", res.LockSender[0].ByteValue, res.LockSlots[0])
	}
}

func TestLockRecordsMarshalRoundTrip(t *testing.T) {
	owner, other := lockAddr(0x6A), lockAddr(0x6B)
	sa := StakingAccount{
		StakedBalance:    5000,
		LockedAmount:     []int64{100, 200},
		ReleasePerBlock:  []int64{1, 2},
		LockedInitBlock:  []int64{7, 8},
		LockSender:       []common.Address{addrOf(owner), addrOf(other)},
		LockSlots:        []byte{0, 3},
		Address:          owner,
		DelegatedAccount: owner,
		StakingDetails:   map[int64][]StakingDetail{},
	}
	b := sa.Marshal()
	var got StakingAccount
	if err := got.Unmarshal(b); err != nil {
		t.Fatal(err)
	}
	if len(got.LockSender) != 2 || got.LockSender[1].ByteValue != other || got.LockSender[0].ByteValue != owner ||
		!bytes.Equal(got.LockSlots, []byte{0, 3}) {
		t.Fatalf("round trip: senders %v, masks %v", got.LockSender, got.LockSlots)
	}
	if !bytes.Equal(got.Marshal(), b) {
		t.Fatal("re-marshal differs")
	}
	// The previous format (no lock-record section) still decodes: each lock
	// belongs to the staker, mask 0.
	legacy := b[:len(b)-(8+2*(common.AddressLength+1))]
	var old StakingAccount
	if err := old.Unmarshal(legacy); err != nil {
		t.Fatalf("previous format: %v", err)
	}
	if len(old.LockSender) != 2 || old.LockSender[1].ByteValue != owner || !bytes.Equal(old.LockSlots, []byte{0, 0}) {
		t.Fatalf("previous format decoded senders %v, masks %v", old.LockSender, old.LockSlots)
	}
	// A section whose count disagrees with the locks is refused.
	bad := append([]byte(nil), b...)
	copy(bad[len(legacy):len(legacy)+8], common.GetByteInt64(1))
	if err := new(StakingAccount).Unmarshal(bad); err == nil {
		t.Fatal("a lock-record count unlike the lock count decoded")
	}
}
