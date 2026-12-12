package blocks

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// Stage 2C, spec section 5 (Task 5): the block that marks a slot as broken
// voids the young locks a signature of that slot made, at the end of its
// application (applyRecoveryMaintenance, before the operator step).

// pauseOf is a block at height that pauses the live primary (breaks slot 1),
// with its parent.
func pauseOf(t *testing.T, height int64) (pause, parent Block) {
	t.Helper()
	primary, spare := liveCfg(t)
	parent = blockWithEnc(height-1, primary, spare)
	pause = blockWithEnc(height, encCfg(t, common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), true), spare)
	pause.BaseBlock.BlockTimeStamp = 77_000
	if brokenSlots(pause, parent) != 1 {
		t.Fatal("setup: the block does not break slot 1")
	}
	return pause, parent
}

// lockVoidChain: owner o operates delegated account 1 with its own stake;
// payers p and q lock into it (p twice: slot 1 and slot 2), o locks its own;
// all at heights below brk within the window.
func lockVoidChain(t *testing.T, brk int64) (o, p, q common.Address) {
	defer account.TakeWriterForTest()()

	t.Helper()
	logger.InitLogger()
	withBalanceTestDB(t)
	InitStateDB()
	initTestAccounts()
	initTestStaking()
	o, p, q = testAddress(0xD1), testAddress(0xD2), testAddress(0xD3)
	min := common.MinStakingForNode
	if err := account.Stake(o.ByteValue, 1, min, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	if err := account.StakeLockedFor(o.ByteValue, p.ByteValue, 1, 6_000_000, 6_000_000, 100_000, brk-10, 2, 1); err != nil {
		t.Fatal(err)
	}
	if err := account.StakeLockedFor(o.ByteValue, p.ByteValue, 1, 4_000_000, 4_000_000, 4_000, brk-9, 2, 2); err != nil {
		t.Fatal(err)
	}
	if err := account.StakeLockedFor(o.ByteValue, q.ByteValue, 1, 9_000_000, 9_000_000, 9_000, brk-8, 2, 3); err != nil {
		t.Fatal(err)
	}
	if err := account.StakeLocked(o.ByteValue, 1, min, min, account.MinLockRelease(min), brk-5, 2, false, 1); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(40)
	return o, p, q
}

func supplyNow() int64 {
	totals := account.Totals()
	return totals.Balances + totals.Staked + totals.Rewards
}

func TestSchemeBreakVoidsYoungLocks(t *testing.T) {
	defer account.TakeWriterForTest()()

	const brk = int64(1000)
	o, p, q := lockVoidChain(t, brk)
	before := supplyNow()
	stakedBefore := account.GetDelegated(1).Total
	pause, parent := pauseOf(t, brk)
	endOfBlockMaintenance(pause, parent)

	if got := supplyNow(); got != before {
		t.Fatalf("supply %d after the break, %d before", got, before)
	}
	// p's slot-1 lock: 6_000_000 - 10*100_000 back; its slot-2 lock stays.
	// q's mask-3 lock: 9_000_000 - 8*9_000 back. o's own lock unlocked.
	wantP, wantQ := int64(5_000_000), int64(9_000_000-8*9_000)
	if got := balanceOf(t, p); got != wantP {
		t.Fatalf("p got %d back, want %d", got, wantP)
	}
	if got := balanceOf(t, q); got != wantQ {
		t.Fatalf("q got %d back, want %d", got, wantQ)
	}
	if got := account.GetDelegated(1).Total; got != stakedBefore-wantP-wantQ {
		t.Fatalf("account total %d, want %d", got, stakedBefore-wantP-wantQ)
	}
	sa := account.GetStakingEntry(1, o.ByteValue)
	if len(sa.Locks) != 1 || sa.Locks[0].Sender != p.ByteValue || sa.Locks[0].Slots != 2 {
		t.Fatalf("locks left %+v, want only p's slot-2 lock", sa.Locks)
	}
	changedAt := account.GetDelegated(1).StakeChangedAt
	if got := changedAt; got != pause.GetBlockTimeStamp() {
		t.Fatalf("StakeChangedAt %d, want the break block's time", got)
	}
}

// A rewind across the break restores the locks, stake and balances, and
// re-applying the block gives the same state root (staking entries come back
// from the snapshot in another map order: the void does not depend on it).
func TestSchemeBreakLockVoidRewindsAndReapplies(t *testing.T) {
	defer account.TakeWriterForTest()()

	const brk = int64(1000)
	lockVoidChain(t, brk)
	indexTestBlock(t, brk-1)
	if err := PersistState(brk - 1); err != nil {
		t.Fatal(err)
	}
	root := func() common.Hash {
		t.Helper()
		h, err := ComputeStateRoot()
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	unbroken := root()
	pause, parent := pauseOf(t, brk)
	endOfBlockMaintenance(pause, parent)
	broken := root()
	if broken == unbroken {
		t.Fatal("setup: the break changed nothing")
	}
	if err := RewindState(brk - 1); err != nil {
		t.Fatal(err)
	}
	if root() != unbroken {
		t.Fatal("the rewind did not restore the state before the break")
	}
	account.ResetOperatorTriggers()
	endOfBlockMaintenance(pause, parent)
	if root() != broken {
		t.Fatal("re-applying the break gives another state root")
	}
}

// Check/apply parity: the coins a void returns are the sender's from the
// next block on. A transfer spending them is refused in the breaking block
// (its check reads the parent's state) and valid in the next.
func TestCoinsAVoidReturnsSpendableInTheNextBlock(t *testing.T) {
	defer account.TakeWriterForTest()()

	const brk = int64(1000)
	k := registeredStageBKey(t)
	initTestStaking()
	o := testAddress(0xD1)
	fundWith(k.addr, 1_000_000) // the fee, not the amount
	if err := account.Stake(o.ByteValue, 1, common.MinStakingForNode, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	const locked = int64(50_000_000_000)
	if err := account.StakeLockedFor(o.ByteValue, k.addr.ByteValue, 1, locked, locked, account.MinLockRelease(locked), brk-1, 2, 1); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(40)
	spend := signedTx(t, k, testAddress(0xD4), locked/2, brk, 1)
	hashes := pooled(t, spend)

	last := parentAt(t, brk-1)
	if _, _, err := CheckBlockTransfers(childOf(last, hashes...), last, nil, true, NoAttestationSettlement(last)); err == nil || !strings.Contains(err.Error(), "not enough funds") {
		t.Fatalf("the breaking block's check must refuse, for want of funds, coins the break only returns at its end: %v", err)
	}
	pause, parent := pauseOf(t, brk)
	endOfBlockMaintenance(pause, parent)
	if got := balanceOf(t, k.addr); got <= locked/2 {
		t.Fatalf("setup: the void returned %d", got)
	}
	// The next block's check, against the state after the break. Its parent
	// leaves the schemes in force, so k's primary signature verifies; the
	// check reads balances from the state, not the header. After a real
	// pause of the primary, the holder spends through a key of the live
	// scheme (its spare) - the coins are the same.
	next := parentAt(t, brk)
	if _, _, err := CheckBlockTransfers(childOf(next, hashes...), next, nil, true, NoAttestationSettlement(next)); err != nil {
		t.Fatalf("the block after the break refused coins the void returned: %v", err)
	}
}

// Task 4 coverage (g): a stake recorded inside the breaking block is a
// change pending from that height - recorded after the clock restart, with
// nothing promoted.
func TestChangeRecordedInTheBreakingBlockPendsFromIt(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	withBalanceTestDB(t)
	initTestAccounts()
	initTestStaking()
	min := common.MinStakingForNode
	a, b := testAddress(0xC1), testAddress(0xC2)
	if err := account.Stake(a.ByteValue, 1, min, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(40)
	const brk = int64(500)
	account.ResetOperatorTriggers()
	if err := account.Stake(b.ByteValue, 1, 2*min, brk, 2, true); err != nil {
		t.Fatal(err)
	}
	pause, parent := pauseOf(t, brk)
	if got := endOfBlockMaintenance(pause, parent); len(got) != 0 {
		t.Fatalf("the break promoted %v", got)
	}
	wantStoredOperators(t, "after the break", a, b, brk)
}

// Task 4 coverage (g): an account whose operator left and was promoted to
// "none" gives a later lone candidate the operator at once.
func TestAccountPromotedToNoneGetsItsNextOperatorAtOnce(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	initTestStaking()
	min := common.MinStakingForNode
	a, b := testAddress(0xC1), testAddress(0xC2)
	if err := account.Stake(a.ByteValue, 1, min, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(40)
	const r = int64(100)
	account.ResetOperatorTriggers()
	if err := account.Unstake(a.ByteValue, 1, -min, r, 2); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(r)
	wantStoredOperators(t, "after the operator left", a, common.Address{}, r)
	if got := applyOperatorChanges(r + common.OperatorChangeDelayBlocks - 1); len(got) != 1 {
		t.Fatalf("the change to none was not promoted: %v", got)
	}
	wantStoredOperators(t, "after the promotion", common.Address{}, common.Address{}, 0)
	h := r + common.OperatorChangeDelayBlocks + 10
	account.ResetOperatorTriggers()
	if err := account.Stake(b.ByteValue, 1, min, h, 3, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(h)
	wantStoredOperators(t, "after the next candidate", b, common.Address{}, 0)
	if !account.IsTop128StakingNode(1, b, h+1) {
		t.Fatal("the new operator does not operate the next block")
	}
}

// Fix round 1 (b): an outsider locking into an account in the blocks before
// an expected break cannot push it under the matured node minimum after the
// break - the void leaves its matured stake as if the returned part had
// never been deposited.
func TestLockVoidCannotUnmatureAnAccount(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	withBalanceTestDB(t)
	initTestAccounts()
	initTestStaking()
	const brk = int64(1000)
	o, attacker := testAddress(0xD1), testAddress(0xD5)
	if err := account.Stake(o.ByteValue, 1, common.MinStakingForNode, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	const locked = int64(50_000_000_000)
	if err := account.StakeLockedFor(o.ByteValue, attacker.ByteValue, 1, locked, locked, locked/100, brk-5, 2, 1); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(40)
	if !ProducerStakeMatured(1, brk+1) {
		t.Fatal("setup: the account is not eligible before the break")
	}
	pause, parent := pauseOf(t, brk)
	endOfBlockMaintenance(pause, parent)
	for h := brk + 1; h <= brk+common.MinNumberOfBlocksInStake+1; h++ {
		if !ProducerStakeMatured(1, h) {
			t.Fatalf("block %d: the void pushed the account under the matured minimum", h)
		}
	}
	if got := balanceOf(t, attacker); got != locked-5*(locked/100) {
		t.Fatalf("attacker got %d back", got)
	}
}
