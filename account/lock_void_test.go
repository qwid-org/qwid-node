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
	defer TakeWriterForTest()()

	t.Helper()
	logger.InitLogger()
	initTestStakingAccounts()
	ResetOperatorTriggers()
	o, p = opAddr(0x41), opAddr(0x42)
	SetAccountForTest(Account{Address: p.ByteValue, Balance: 1})
	if err := Stake(o.ByteValue, 9, 2*big, 40, 1040, true); err != nil {
		t.Fatal(err)
	}
	return o, p
}

func stakingOf(a common.Address, n int) StakingAccount {
	return getStakingAccountByAddressBytes(a.GetBytes(), n)
}

func TestVoidLocksReturnsThirdPartyRemainderToSender(t *testing.T) {
	defer TakeWriterForTest()()

	o, p := lockVoidFixture(t)
	const L = int64(1000)
	locked, release := int64(1_000_000), int64(1_000)
	if err := StakeLockedFor(o.ByteValue, p.ByteValue, 9, locked, locked, release, L, 2000, 1); err != nil {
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
	changedAt := GetDelegated(9).StakeChangedAt
	stakingRWMutex.RLock()
	marked := operatorTouched[9]
	stakingRWMutex.RUnlock()
	if changedAt != 5555 {
		t.Fatalf("StakeChangedAt %d, want the break block's time", changedAt)
	}
	if !marked {
		t.Fatal("the void does not trigger the operator recording")
	}
	if len(GetStakingEntry(9, o.ByteValue).Deposits) != 0 {
		t.Fatal("the void retained deposits outside the maturity window")
	}
	if sa.LastStakeHeight != 40 {
		t.Fatalf("the void moved the owner's pacing to %d", sa.LastStakeHeight)
	}
}

func TestVoidLocksUnlocksOwnLockInPlace(t *testing.T) {
	defer TakeWriterForTest()()

	o, p := lockVoidFixture(t)
	const L = int64(1000)
	if err := StakeLocked(o.ByteValue, 9, big, big, MinLockRelease(big), L, 2000, false, 2); err != nil {
		t.Fatal(err)
	}
	SetDelegatedForTest(9, func(d *Delegated) { d.StakeChangedAt = 7 })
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
	changedAt := GetDelegated(9).StakeChangedAt
	if changedAt != 7 {
		t.Fatalf("an own lock's void changed no total but moved StakeChangedAt to %d", changedAt)
	}
}

// The window is the one keys and commitments use (pubkeys.voidedBy): a lock
// made at L is void at a break at h when L <= h < L + window.
func TestVoidLocksWindowBoundary(t *testing.T) {
	defer TakeWriterForTest()()

	for _, c := range []struct {
		age  int64
		void bool
	}{{voidW - 1, true}, {voidW, false}, {voidW + 1, false}, {0, true}} {
		o, p := lockVoidFixture(t)
		const L = int64(1000)
		if err := StakeLockedFor(o.ByteValue, p.ByteValue, 9, big, big, MinLockRelease(big), L, 2000, 1); err != nil {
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
	defer TakeWriterForTest()()

	for _, c := range []struct {
		mask, broken byte
		void         bool
	}{
		{1, 2, false}, {2, 1, false}, {1, 1, true}, {2, 2, true},
		{3, 1, true}, {3, 2, true}, {1, 3, true},
		{0, 3, false}, // a genesis lock is never voided
	} {
		o, p := lockVoidFixture(t)
		if err := StakeLockedFor(o.ByteValue, p.ByteValue, 9, big, big, MinLockRelease(big), 1000, 2000, c.mask); err != nil {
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
	defer TakeWriterForTest()()

	o, p := lockVoidFixture(t)
	h := 40 + common.MinNumberOfBlocksInStake
	if err := StakeLockedFor(o.ByteValue, p.ByteValue, 9, big, big, MinLockRelease(big), h, 2000, 1); err != nil {
		t.Fatal(err)
	}
	if err := Unstake(o.ByteValue, 9, -2*big, h, 3000); err != nil {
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
	defer TakeWriterForTest()()

	o, _ := lockVoidFixture(t)
	gone := opAddr(0x43)
	if err := StakeLockedFor(o.ByteValue, gone.ByteValue, 9, big, big, MinLockRelease(big), 1000, 2000, 1); err != nil {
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
	defer TakeWriterForTest()()

	o, p := lockVoidFixture(t)
	q, r := opAddr(0x44), opAddr(0x45)
	if err := Stake(r.ByteValue, 7, big, 40, 1040, true); err != nil {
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
			err = StakeLocked(l.owner.ByteValue, l.n, l.amount, l.amount, l.rel, 1000+int64(i), 2000, false, l.slots)
		} else {
			err = StakeLockedFor(l.owner.ByteValue, l.sender.ByteValue, l.n, l.amount, l.amount, l.rel, 1000+int64(i), 2000, l.slots)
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
	if len(touched) != 1 || touched[0] != 9 {
		t.Fatalf("touched %v, want [9] after the released lock on 7 was pruned", touched)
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
	sum := int64(0)
	for _, e := range AllStakingEntriesForTest(9) {
		sum += e.Stake
	}
	if got := stakedInDelegatedAccount(9); got != sum {
		t.Fatalf("account total %d, entries %d", got, sum)
	}
}

func supplyHeld() int64 {
	t := Totals()
	return t.Balances + t.Staked + t.Rewards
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
		defer TakeWriterForTest()()

		return StakeLockedFor(b.ByteValue, payer.ByteValue, c.n, 5*big, 5*big, big/2, h, 1000+h, 1)
	})
	c.wantStored(a, noOp, 0)
	brk := int64(68) // 4*big released: b's own stake 5*big > a's 2*big
	promoted := c.block(brk, func(h int64) error {
		defer TakeWriterForTest()()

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
	defer TakeWriterForTest()()

	c := newOpChain(t)
	x, cand, payer := opAddr(1), opAddr(2), opAddr(3)
	brk := int64(60)
	// White-box: the lock is dated at the break (age 0, nothing released),
	// so the void alone empties x's entry and its mark is the block's first.
	// On a chain an entry of a staker from before the block is emptied when
	// the staker unstakes the released part in the breaking block
	// (TestVoidLocksAfterUnstakingTheReleasedPart); there the unstake marks
	// first.
	c.block(40, func(h int64) error {
		defer TakeWriterForTest()()

		return StakeLockedFor(x.ByteValue, payer.ByteValue, c.n, 5*big, 5*big, MinLockRelease(5*big), h, 1040, 1)
	})
	c.block(50, c.stake(cand, big, true))
	c.wantStored(noOp, cand, 50)
	// Install the age-zero lock used by this white-box ordering fixture
	// after the earlier blocks have advanced normally.
	e := GetStakingEntry(c.n, x.ByteValue)
	e.Locks[0].InitBlock = brk
	e.Deposits = []HeightAmount{{Height: brk, Amount: 5 * big}}
	SetStakingEntryForTest(c.n, e)
	RestartPendingOperatorChanges(brk)
	c.block(brk, func(h int64) error {
		defer TakeWriterForTest()()

		_, err := VoidLocks(1, h, 1000+h)
		return err
	})
	if stakingOf(x, c.n).StakedBalance != 0 {
		t.Fatal("setup: the void left stake in x's entry")
	}
	c.wantStored(noOp, cand, brk)
}

func TestVoidLocksNothingBroken(t *testing.T) {
	defer TakeWriterForTest()()

	o, p := lockVoidFixture(t)
	if err := StakeLockedFor(o.ByteValue, p.ByteValue, 9, big, big, MinLockRelease(big), 1000, 2000, 3); err != nil {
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
	defer TakeWriterForTest()()

	c := newOpChain(t)
	x, cand, payer := opAddr(1), opAddr(2), opAddr(3)
	c.block(40, func(h int64) error {
		defer TakeWriterForTest()()

		return StakeLockedFor(x.ByteValue, payer.ByteValue, c.n, 5*big, 5*big, big/100, h, 1000+h, 1)
	})
	c.block(45, c.stake(cand, big, true))
	c.wantStored(noOp, cand, 45)
	brk := int64(50)
	RestartPendingOperatorChanges(brk)
	c.block(brk, c.unstake(x, big/10), func(h int64) error {
		defer TakeWriterForTest()()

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
	defer TakeWriterForTest()()

	o, p := lockVoidFixture(t)
	const L = int64(1000)
	h := L + 10
	window := common.MinNumberOfBlocksInStake
	before := MaturedStakeInDelegatedAccount(9, h)
	if err := StakeLockedFor(o.ByteValue, p.ByteValue, 9, 1_000_000, 1_000_000, 1_000, L, 2000, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := VoidLocks(1, h, 5555); err != nil {
		t.Fatal(err)
	}
	if got := MaturedStakeInDelegatedAccount(9, h); got != before {
		t.Fatalf("matured stake %d after the void, %d before the lock", got, before)
	}
	if got := MaturedStakeInDelegatedAccount(9, L+window); got != before+10_000 {
		t.Fatalf("matured once the deposit leaves the window: %d, want %d (the released part)", got, before+10_000)
	}
}

// Fix round 1 (d): a lock older than the maturity window but younger than a
// week: its deposit no longer counts against maturity; the account is left
// matured by exactly what the staker keeps.
func TestVoidLocksOfALockOutsideTheMaturityWindow(t *testing.T) {
	defer TakeWriterForTest()()

	o, p := lockVoidFixture(t)
	const L = int64(1000)
	h := L + 100
	before := MaturedStakeInDelegatedAccount(9, L-1)
	if err := StakeLockedFor(o.ByteValue, p.ByteValue, 9, 1_000_000, 1_000_000, 1_000, L, 2000, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := VoidLocks(1, h, 5555); err != nil {
		t.Fatal(err)
	}
	if got, want := MaturedStakeInDelegatedAccount(9, h), before+100_000; got != want {
		t.Fatalf("matured stake %d, want %d (before the lock plus the released part)", got, want)
	}
}

// A reward preserves the lock's deposit. A later void cuts expired deposits.
func TestVoidLocksCutsAnExpiredDeposit(t *testing.T) {
	defer TakeWriterForTest()()

	o, p := lockVoidFixture(t)
	const L = int64(1000)
	if err := StakeLockedFor(o.ByteValue, p.ByteValue, 9, 100_000_000, 100_000_000, 1_000, L, 2000, 1); err != nil {
		t.Fatal(err)
	}
	h := L + common.MinNumberOfBlocksInStake + 10
	if err := CreditReward(9, o.ByteValue, 1, h); err != nil {
		t.Fatal(err)
	}
	if ds := GetStakingEntry(9, o.ByteValue).Deposits; len(ds) != 1 || ds[0].Height != L {
		t.Fatalf("reward changed deposit: %+v", ds)
	}
	if _, err := VoidLocks(1, h, 5555); err != nil {
		t.Fatal(err)
	}
	e := GetStakingEntry(9, o.ByteValue)
	if len(e.Deposits) != 0 || e.Stake != 2*big+(h-L)*1000 {
		t.Fatalf("after lock void: %+v", e)
	}
}
