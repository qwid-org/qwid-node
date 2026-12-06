package account

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// Stage 2C, spec section 5: a block that marks slot s as broken voids every
// lock made by a signature of slot s less than RecoveryCommitMaturityBlocks
// before it. A third-party lock's still-locked remainder returns to its
// sender; an own lock is unlocked in place.

const voidW = common.RecoveryCommitMaturityBlocks

// lockVoidFixture: delegated account 9, owner o staking 2*big of its own,
// payer p holding 1 coin, and the accounts map reset.
func lockVoidFixture(t *testing.T) (o, p common.Address) {
	t.Helper()
	logger.InitLogger()
	initTestStakingAccounts()
	ResetOperatorTriggers()
	o, p = opAddr(0x41), opAddr(0x42)
	AccountsRWMutex.Lock()
	Accounts = AccountsType{AllAccounts: map[[common.AddressLength]byte]Account{
		p.ByteValue: {Address: p.ByteValue, Balance: 1},
	}}
	AccountsRWMutex.Unlock()
	if err := Stake(o.GetBytes(), 2*big, 40, 1040, 9, true); err != nil {
		t.Fatal(err)
	}
	return o, p
}

func stakingOf(a common.Address, n int) StakingAccount {
	return GetStakingAccountByAddressBytes(a.GetBytes(), n)
}

func TestVoidLocksReturnsThirdPartyRemainderToSender(t *testing.T) {
	o, p := lockVoidFixture(t)
	const L = int64(1000)
	locked, release := int64(1_000_000), int64(1_000)
	if err := StakeLockedFor(o.GetBytes(), locked, L, 2000, 9, locked, release, p, 1); err != nil {
		t.Fatal(err)
	}
	h := L + 300 // 300_000 released, 700_000 still locked
	ResetOperatorTriggers()
	touched, err := VoidLocks(1, h, 5555)
	if err != nil {
		t.Fatal(err)
	}
	if len(touched) != 1 || touched[0] != 9 {
		t.Fatalf("touched %v, want [9]", touched)
	}
	sa := stakingOf(o, 9)
	if sa.StakedBalance != 2*big+300_000 {
		t.Fatalf("staked %d, want own stake plus the released part %d", sa.StakedBalance, 2*big+300_000)
	}
	if len(sa.LockedAmount) != 0 || len(sa.ReleasePerBlock) != 0 || len(sa.LockedInitBlock) != 0 ||
		len(sa.LockSender) != 0 || len(sa.LockSlots) != 0 {
		t.Fatalf("the voided lock's record stays: %+v", sa)
	}
	if got := GetBalance(p.ByteValue); got != 1+700_000 {
		t.Fatalf("sender balance %d, want 1 + the remainder 700000", got)
	}
	StakingRWMutex.RLock()
	changedAt := StakingAccounts[9].StakeChangedAt
	marked := operatorTouched[9]
	StakingRWMutex.RUnlock()
	if changedAt != 5555 {
		t.Fatalf("StakeChangedAt %d, want the break block's time", changedAt)
	}
	if !marked {
		t.Fatal("the void does not trigger the operator recording")
	}
	if d := sa.StakingDetails[h]; len(d) != 0 {
		t.Fatalf("the void wrote staking details at the break: %+v", d)
	}
	// (c) the lock's deposit D = 1e6 at L becomes D - r = 300000.
	if d := sa.StakingDetails[L]; len(d) != 1 || d[0].Amount != 300_000 {
		t.Fatalf("the lock's deposit %+v, want 300000 (D - r)", d)
	}
	if sa.LastStakeHeight != 40 {
		t.Fatalf("the void moved the owner's pacing to %d", sa.LastStakeHeight)
	}
}

func TestVoidLocksUnlocksOwnLockInPlace(t *testing.T) {
	o, p := lockVoidFixture(t)
	const L = int64(1000)
	if err := StakeLocked(o.GetBytes(), big, L, 2000, 9, false, big, MinLockRelease(big), 2); err != nil {
		t.Fatal(err)
	}
	StakingRWMutex.Lock()
	StakingAccounts[9].StakeChangedAt = 7
	StakingRWMutex.Unlock()
	if _, err := VoidLocks(2, L+10, 5555); err != nil {
		t.Fatal(err)
	}
	sa := stakingOf(o, 9)
	if sa.StakedBalance != 3*big || len(sa.LockedAmount) != 0 || len(sa.LockSlots) != 0 {
		t.Fatalf("own lock: staked %d with %d locks, want %d and none", sa.StakedBalance, len(sa.LockedAmount), 3*big)
	}
	if got := GetBalance(p.ByteValue); got != 1 {
		t.Fatalf("an own lock's void paid %d to another address", got-1)
	}
	if got := GetBalance(o.ByteValue); got != 0 {
		t.Fatalf("an own lock's void paid %d out of the stake", got)
	}
	StakingRWMutex.RLock()
	changedAt := StakingAccounts[9].StakeChangedAt
	StakingRWMutex.RUnlock()
	if changedAt != 7 {
		t.Fatalf("an own lock's void changed no total but moved StakeChangedAt to %d", changedAt)
	}
}

// The window is the one keys and commitments use (pubkeys.voidedBy): a lock
// made at L is void at a break at h when L <= h < L + window.
func TestVoidLocksWindowBoundary(t *testing.T) {
	for _, c := range []struct {
		age  int64
		void bool
	}{{voidW - 1, true}, {voidW, false}, {voidW + 1, false}, {0, true}} {
		o, p := lockVoidFixture(t)
		const L = int64(1000)
		if err := StakeLockedFor(o.GetBytes(), big, L, 2000, 9, big, MinLockRelease(big), p, 1); err != nil {
			t.Fatal(err)
		}
		if _, err := VoidLocks(1, L+c.age, 5555); err != nil {
			t.Fatal(err)
		}
		if got := len(stakingOf(o, 9).LockedAmount) == 0; got != c.void {
			t.Fatalf("lock aged %d at the break: voided %v, want %v", c.age, got, c.void)
		}
	}
}

func TestVoidLocksByMask(t *testing.T) {
	for _, c := range []struct {
		mask, broken byte
		void         bool
	}{
		{1, 2, false}, {2, 1, false}, {1, 1, true}, {2, 2, true},
		{3, 1, true}, {3, 2, true}, {1, 3, true},
		{0, 3, false}, // a genesis lock is never voided
	} {
		o, p := lockVoidFixture(t)
		if err := StakeLockedFor(o.GetBytes(), big, 1000, 2000, 9, big, MinLockRelease(big), p, c.mask); err != nil {
			t.Fatal(err)
		}
		touched, err := VoidLocks(c.broken, 1001, 5555)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(stakingOf(o, 9).LockedAmount) == 0; got != c.void {
			t.Fatalf("mask %d, break %d: voided %v, want %v", c.mask, c.broken, got, c.void)
		}
		if (len(touched) != 0) != c.void {
			t.Fatalf("mask %d, break %d: touched %v", c.mask, c.broken, touched)
		}
	}
}

// A voided lock that empties the staker's entry ends it as an unstake to
// zero does: no longer operational.
func TestVoidLocksEmptyingAnEntryClearsOperational(t *testing.T) {
	o, p := lockVoidFixture(t)
	h := 40 + common.MinNumberOfBlocksInStake
	if err := StakeLockedFor(o.GetBytes(), big, h, 2000, 9, big, MinLockRelease(big), p, 1); err != nil {
		t.Fatal(err)
	}
	if err := Unstake(o.GetBytes(), -2*big, h, 3000, 9); err != nil {
		t.Fatal(err)
	}
	if !stakingOf(o, 9).OperationalAccount {
		t.Fatal("setup: the owner stopped operating while staked")
	}
	if _, err := VoidLocks(1, h, 5555); err != nil {
		t.Fatal(err)
	}
	sa := stakingOf(o, 9)
	if sa.StakedBalance != 0 || sa.OperationalAccount || sa.OperationalSince != 0 {
		t.Fatalf("emptied entry: staked %d operational %v since %d", sa.StakedBalance, sa.OperationalAccount, sa.OperationalSince)
	}
}

// The sender may have no account any more (or never had one): it is created.
func TestVoidLocksCreatesTheSendersAccount(t *testing.T) {
	o, _ := lockVoidFixture(t)
	gone := opAddr(0x43)
	if err := StakeLockedFor(o.GetBytes(), big, 1000, 2000, 9, big, MinLockRelease(big), gone, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := VoidLocks(1, 1000, 5555); err != nil {
		t.Fatal(err)
	}
	if got := GetBalance(gone.ByteValue); got != big {
		t.Fatalf("absent sender got %d, want %d", got, big)
	}
}

// Total supply - balances plus stake plus rewards - is unchanged by a void
// of several locks in several accounts, two of them paid by one sender.
func TestVoidLocksConservesSupply(t *testing.T) {
	o, p := lockVoidFixture(t)
	q, r := opAddr(0x44), opAddr(0x45)
	if err := Stake(r.GetBytes(), big, 40, 1040, 7, true); err != nil {
		t.Fatal(err)
	}
	locks := []struct {
		owner, sender common.Address
		n             int
		amount, rel   int64
		slots         byte
	}{
		{o, p, 9, 5_000_000, 1_000, 1},
		{o, q, 9, 7_000_000, 70_000, 3},
		{r, p, 7, 3_000_000, 3_000_000, 1}, // fully released by the break
		{r, q, 7, 2_000_000, 1, 2},         // other slot: stays
		{o, o, 9, big, MinLockRelease(big), 1},
	}
	for i, l := range locks {
		var err error
		if l.owner == l.sender {
			err = StakeLocked(l.owner.GetBytes(), l.amount, 1000+int64(i), 2000, l.n, false, l.amount, l.rel, l.slots)
		} else {
			err = StakeLockedFor(l.owner.GetBytes(), l.amount, 1000+int64(i), 2000, l.n, l.amount, l.rel, l.sender, l.slots)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	before := supplyHeld()
	touched, err := VoidLocks(1, 1050, 5555)
	if err != nil {
		t.Fatal(err)
	}
	if len(touched) != 2 || touched[0] != 7 || touched[1] != 9 {
		t.Fatalf("touched %v, want [7 9]", touched)
	}
	if after := supplyHeld(); after != before {
		t.Fatalf("supply %d after the void, %d before", after, before)
	}
	// p: 5_000_000 - 50*1_000 back; r's lock from p had released in full.
	if got := GetBalance(p.ByteValue); got != 1+4_950_000 {
		t.Fatalf("p got %d back", got-1)
	}
	// q: 7_000_000 - 49*70_000 back; its slot-2 lock in r stays.
	if got := GetBalance(q.ByteValue); got != 7_000_000-49*70_000 {
		t.Fatalf("q got %d back", got)
	}
	if n := len(stakingOf(r, 7).LockedAmount); n != 1 {
		t.Fatalf("r keeps %d locks, want the slot-2 one", n)
	}
	StakingRWMutex.RLock()
	sum := int64(0)
	for _, sa := range StakingAccounts[9].AllStakingAccounts {
		sum += sa.StakedBalance
	}
	StakingRWMutex.RUnlock()
	if got := StakedInDelegatedAccount(9); got != sum {
		t.Fatalf("account total %d, entries %d", got, sum)
	}
}

func supplyHeld() int64 {
	total := int64(0)
	AccountsRWMutex.RLock()
	for _, a := range Accounts.AllAccounts {
		total += a.Balance
	}
	AccountsRWMutex.RUnlock()
	StakingRWMutex.RLock()
	for n := range StakingAccounts {
		for _, sa := range StakingAccounts[n].AllStakingAccounts {
			total += sa.StakedBalance + sa.StakingRewards
		}
	}
	StakingRWMutex.RUnlock()
	return total
}

// The void is a trigger for the operator recording (spec section 1): a
// candidate who overtook the operator through a third-party lock releasing
// - which records nothing by itself - is recorded at the break, pending
// from it, and not promoted in it.
func TestVoidLocksRecordsTheCandidateAtTheBreak(t *testing.T) {
	c := newOpChain(t)
	a, b, payer := opAddr(1), opAddr(2), opAddr(3)
	c.block(40, c.stake(a, 2*big, true))
	c.block(50, c.stake(b, big, true))
	// b receives 5*big locked by payer and released over 10 blocks; the
	// unlocked part is b's own stake (OwnStake).
	c.block(60, func(h int64) error {
		return StakeLockedFor(b.GetBytes(), 5*big, h, 1000+h, c.n, 5*big, big/2, payer, 1)
	})
	c.wantStored(a, noOp, 0)
	brk := int64(68) // 4*big released: b's own stake 5*big > a's 2*big
	promoted := c.block(brk, func(h int64) error {
		_, err := VoidLocks(1, h, 1000+h)
		return err
	})
	if len(promoted) != 0 {
		t.Fatalf("the break promoted %v", promoted)
	}
	c.wantStored(a, b, brk)
}

// Task 4's parent-judged rule: the stakers before the block include one
// whose entry the void empties, so an account without operator does not get
// its pending candidate at once.
func TestVoidLocksMarksBeforeItChangesTheEntries(t *testing.T) {
	c := newOpChain(t)
	x, cand, payer := opAddr(1), opAddr(2), opAddr(3)
	brk := int64(60)
	// White-box: the lock is dated at the break (age 0, nothing released),
	// so the void alone empties x's entry and its mark is the block's first.
	// On a chain an entry of a staker from before the block is emptied when
	// the staker unstakes the released part in the breaking block
	// (TestVoidLocksAfterUnstakingTheReleasedPart); there the unstake marks
	// first.
	c.block(40, func(int64) error {
		return StakeLockedFor(x.GetBytes(), 5*big, brk, 1040, c.n, 5*big, MinLockRelease(5*big), payer, 1)
	})
	c.block(50, c.stake(cand, big, true))
	c.wantStored(noOp, cand, 50)
	RestartPendingOperatorChanges(brk)
	c.block(brk, func(h int64) error {
		_, err := VoidLocks(1, h, 1000+h)
		return err
	})
	if stakingOf(x, c.n).StakedBalance != 0 {
		t.Fatal("setup: the void left stake in x's entry")
	}
	c.wantStored(noOp, cand, brk)
}

func TestVoidLocksNothingBroken(t *testing.T) {
	o, p := lockVoidFixture(t)
	if err := StakeLockedFor(o.GetBytes(), big, 1000, 2000, 9, big, MinLockRelease(big), p, 3); err != nil {
		t.Fatal(err)
	}
	if touched, err := VoidLocks(0, 1000, 5555); err != nil || len(touched) != 0 {
		t.Fatalf("no break: touched %v, %v", touched, err)
	}
	if len(stakingOf(o, 9).LockedAmount) != 1 {
		t.Fatal("a block breaking nothing voided a lock")
	}
}

// M1: the staker unstakes the released part in the breaking block, then the
// void empties its entry (moved = StakedBalance exactly). It held stake
// before the block, so the account without operator keeps waiting.
func TestVoidLocksAfterUnstakingTheReleasedPart(t *testing.T) {
	c := newOpChain(t)
	x, cand, payer := opAddr(1), opAddr(2), opAddr(3)
	c.block(40, func(h int64) error {
		return StakeLockedFor(x.GetBytes(), 5*big, h, 1000+h, c.n, 5*big, big/100, payer, 1)
	})
	c.block(45, c.stake(cand, big, true))
	c.wantStored(noOp, cand, 45)
	brk := int64(50)
	RestartPendingOperatorChanges(brk)
	c.block(brk, c.unstake(x, big/10), func(h int64) error {
		_, err := VoidLocks(1, h, 1000+h)
		return err
	})
	sa := stakingOf(x, c.n)
	if sa.StakedBalance != 0 || len(sa.LockedAmount) != 0 {
		t.Fatalf("x keeps %d staked, %d locks", sa.StakedBalance, len(sa.LockedAmount))
	}
	if got := GetBalance(payer.ByteValue); got != 5*big-big/10 {
		t.Fatalf("payer got %d back, want %d", got, 5*big-big/10)
	}
	c.wantStored(noOp, cand, brk)
}

// Fix round 1 (a): a lock voided 10 blocks after it was made leaves the
// account's matured stake as it was before the lock - as if the returned
// part had never been deposited.
func TestVoidLocksLeaveMaturedStakeAsBeforeTheLock(t *testing.T) {
	o, p := lockVoidFixture(t)
	const L = int64(1000)
	h := L + 10
	window := common.MinNumberOfBlocksInStake
	before := MaturedStakeInDelegatedAccount(9, h, window)
	if err := StakeLockedFor(o.GetBytes(), 1_000_000, L, 2000, 9, 1_000_000, 1_000, p, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := VoidLocks(1, h, 5555); err != nil {
		t.Fatal(err)
	}
	if got := MaturedStakeInDelegatedAccount(9, h, window); got != before {
		t.Fatalf("matured stake %d after the void, %d before the lock", got, before)
	}
	if got := MaturedStakeInDelegatedAccount(9, L+window, window); got != before+10_000 {
		t.Fatalf("matured once the deposit leaves the window: %d, want %d (the released part)", got, before+10_000)
	}
}

// Fix round 1 (d): a lock older than the maturity window but younger than a
// week: its deposit no longer counts against maturity; the account is left
// matured by exactly what the staker keeps.
func TestVoidLocksOfALockOutsideTheMaturityWindow(t *testing.T) {
	o, p := lockVoidFixture(t)
	const L = int64(1000)
	h := L + 100
	window := common.MinNumberOfBlocksInStake
	before := MaturedStakeInDelegatedAccount(9, L-1, window)
	if err := StakeLockedFor(o.GetBytes(), 1_000_000, L, 2000, 9, 1_000_000, 1_000, p, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := VoidLocks(1, h, 5555); err != nil {
		t.Fatal(err)
	}
	if got, want := MaturedStakeInDelegatedAccount(9, h, window), before+100_000; got != want {
		t.Fatalf("matured stake %d, want %d (before the lock plus the released part)", got, want)
	}
}

// The deposit of a lock folded into the key-0 aggregate (older than the
// detail retention) is reduced there: the details keep summing to the stake.
func TestVoidLocksReducesAFoldedDeposit(t *testing.T) {
	o, p := lockVoidFixture(t)
	const L = int64(1000)
	if err := StakeLockedFor(o.GetBytes(), 100_000_000, L, 2000, 9, 100_000_000, 1_000, p, 1); err != nil {
		t.Fatal(err)
	}
	h := L + common.StakingDetailsRetentionBlocks + 10
	if err := Reward(o.GetBytes(), 1, h, 9); err != nil { // folds the deposit at L
		t.Fatal(err)
	}
	if _, ok := stakingOf(o, 9).StakingDetails[L]; ok {
		t.Fatal("setup: the deposit was not folded")
	}
	if _, err := VoidLocks(1, h, 5555); err != nil {
		t.Fatal(err)
	}
	sa := stakingOf(o, 9)
	sum := int64(0)
	for _, ds := range sa.StakingDetails {
		for _, d := range ds {
			sum += d.Amount
		}
	}
	if sum != sa.StakedBalance {
		t.Fatalf("details sum to %d, staked %d", sum, sa.StakedBalance)
	}
}
