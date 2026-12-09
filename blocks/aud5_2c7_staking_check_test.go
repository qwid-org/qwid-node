package blocks

import (
	"math"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2C, Task 7 (spec section 2): the block check's in-block staking copy
// is keyed by (staker, delegated account), the minima are judged once on that
// copy, and the fee against the sender's running in-block balance. Check,
// producer filter and application must agree (CLAUDE.md, check/apply parity).

// stakeTx is k's own (unlocked) staking transaction of amount into delegated
// account n, as of height 99.
func stakeTx(t *testing.T, k stageBKey, n int16, amount, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	return signedTx(t, k, common.GetDelegatedAccountAddress(n), amount, 99, nonce)
}

// setBalance puts addr's liquid balance at balance, keeping other accounts.
func setBalance(addr common.Address, balance int64) {
	acc := account.GetAccount(addr.ByteValue, 0)
	acc.Address, acc.Balance = addr.ByteValue, balance
	account.SetAccountForTest(acc)
}

// stakingFixture: k funded with 5 x MinStakingUser, an empty staking state,
// the main pool fresh, and a parent at height 99.
func stakingFixture(t *testing.T) (stageBKey, Block) {
	t.Helper()
	k := registeredStageBKey(t)
	fundWith(k.addr, 5*common.MinStakingUser)
	initTestStaking()
	withFreshHeldPools(t)
	saved := transactionsPool.PoolsTx
	t.Cleanup(func() { transactionsPool.PoolsTx = saved })
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
	return k, parentAt(t, 99)
}

// applyAll applies txs in order as the block at height 100 does.
func applyAll(t *testing.T, txs ...transactionsDefinition.Transaction) {
	defer account.TakeWriterForTest()()

	t.Helper()
	for _, tx := range txs {
		if err := ProcessTransaction(tx, 100, 1); err != nil {
			t.Fatalf("applying %x failed: %v", tx.Hash.GetBytes()[:8], err)
		}
	}
}

// One sender stakes into account 1 and unstakes all it has in account 2 in
// one block. The copy keyed by the sender alone judged the unstake against
// account 1's entry: the "remainder" was 2 x min - 1.5 x min, below the
// minimum and not 0, and the block was refused although both apply.
func TestStakeAndUnstakeInTwoDelegatedAccountsInOneBlock(t *testing.T) {
	defer account.TakeWriterForTest()()

	k, last := stakingFixture(t)
	if err := account.Stake(k.addr.ByteValue, 2, common.MinStakingUser*3/2, 40, 1, false); err != nil {
		t.Fatal(err)
	}
	stake := stakeTx(t, k, 1, 2*common.MinStakingUser, 1)
	unstake := stakeTx(t, k, 2, -common.MinStakingUser*3/2, 2)
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, stake, unstake)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("a stake into account 1 and a full unstake from account 2 in one block were refused: %v", err)
	}
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{stake, unstake}, 100); len(kept) != 2 {
		t.Fatalf("the producer filter kept %d of the two operations on two delegated accounts", len(kept))
	}
	applyAll(t, stake, unstake)
	if got := account.GetStakingEntry(1, k.addr.ByteValue).Stake; got != 2*common.MinStakingUser {
		t.Errorf("account 1 holds %d, want %d", got, 2*common.MinStakingUser)
	}
	if got := account.GetStakingEntry(2, k.addr.ByteValue).Stake; got != 0 {
		t.Errorf("account 2 holds %d, want 0", got)
	}
}

// Two stakes of one sender into two delegated accounts in one block: each is
// judged on its own entry.
func TestStakesIntoTwoDelegatedAccountsInOneBlock(t *testing.T) {
	k, last := stakingFixture(t)
	a := stakeTx(t, k, 1, common.MinStakingUser, 1)
	b := stakeTx(t, k, 2, common.MinStakingUser, 2)
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, a, b)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("stakes into two delegated accounts in one block were refused: %v", err)
	}
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{a, b}, 100); len(kept) != 2 {
		t.Fatalf("the producer filter kept %d of the two stakes", len(kept))
	}
	applyAll(t, a, b)
}

// A second own operation of one sender on ONE delegated account always fails
// when applied (pacing): the check refuses it, and the producer filter holds
// it back (pooled, not evicted) instead of building a block the check
// refuses.
func TestSecondOwnStakingOperationOnOneDelegatedAccount(t *testing.T) {
	defer account.TakeWriterForTest()()

	k, last := stakingFixture(t)
	a := stakeTx(t, k, 1, common.MinStakingUser, 1)
	b := stakeTx(t, k, 1, common.MinStakingUser, 2)
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, a, b)...), last, nil, true, NoAttestationSettlement(last)); err == nil {
		t.Fatal("two own stakes into one delegated account passed the check; the second fails when applied")
	}
	b2 := stakeTx(t, k, 1, common.MinStakingUser, 3)
	pooled(t, a, b2)
	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{a, b2}, 100)
	if len(kept) != 1 || kept[0].Hash != a.Hash {
		t.Fatalf("the producer filter kept %d transactions, want only the first stake", len(kept))
	}
	if transactionsPool.PoolsTx.HasTransaction(b2.Hash.GetBytes()) {
		t.Error("the main pool admitted a second operation on the same position")
	}
	applyAll(t, a)
	if err := ProcessTransaction(b2, 100, 1); err == nil {
		t.Error("a second own stake into one delegated account applied in the same block")
	}
}

// With attestations on, an operational staker may keep MinStakingForAttester
// after an unstake. The per-transaction rule allowed it, but the "sum" rule
// judged the remainder against the amount's minimum (MinStakingUser) and
// refused a transaction application accepts.
func TestOperatorUnstakeRemainderJudgedOnce(t *testing.T) {
	defer account.TakeWriterForTest()()

	k, last := stakingFixture(t)
	saved := common.AttestationSlots
	common.AttestationSlots = 127
	t.Cleanup(func() { common.AttestationSlots = saved })
	if common.MinStakingForAttester >= common.MinStakingUser {
		t.Skip("needs MinStakingForAttester below MinStakingUser")
	}
	if err := account.Stake(k.addr.ByteValue, 1, common.MinStakingUser, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	// With attestations on, a block mints the producer share (no
	// attestations embedded here).
	attestedChild := func(last Block, txs ...transactionsDefinition.Transaction) Block {
		b := childOf(last, pooled(t, txs...)...)
		b.BaseBlock.Supply = last.GetBlockSupply() + NoAttestationSettlement(last).Minted
		return b
	}
	unstake := stakeTx(t, k, 1, -(common.MinStakingUser - common.MinStakingForAttester), 1)
	if _, _, err := CheckBlockTransfers(attestedChild(last, unstake), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("an operator unstake leaving MinStakingForAttester was refused: %v", err)
	}
	applyAll(t, unstake)
	// Below the attester minimum and not zero: refused by the check.
	k2, last2 := stakingFixture(t)
	if err := account.Stake(k2.addr.ByteValue, 1, common.MinStakingUser, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	tooMuch := stakeTx(t, k2, 1, -(common.MinStakingUser - common.MinStakingForAttester + 1), 2)
	if err := PoolStateRefusal(tooMuch, 100); err == nil {
		t.Fatal("pool admitted a below-minimum remainder")
	}
	if got := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{tooMuch}, 100); len(got) != 0 {
		t.Fatal("producer kept a below-minimum remainder")
	}
	if _, _, err := CheckBlockTransfers(attestedChild(last2, tooMuch), last2, nil, true, NoAttestationSettlement(last2)); err == nil {
		t.Fatal("an unstake leaving less than the attester minimum passed the check")
	}
}

// A lock paid into Y's stake earlier in the block counts for Y's own
// unstake after it: application sees it, so the check judges the remainder
// on the same entry.
func TestThirdPartyLockEarlierInBlockCountsForTheRemainder(t *testing.T) {
	defer account.TakeWriterForTest()()

	y, last := stakingFixture(t)
	x := anotherRegisteredKey(t)
	setBalance(x.addr, 5*common.MinStakingUser)
	if err := account.Stake(y.addr.ByteValue, 1, common.MinStakingUser, 40, 1, false); err != nil {
		t.Fatal(err)
	}
	lockAmount := common.MinStakingUser
	lock := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: x.addr, SendingTime: 1, Nonce: 1},
		TxData: transactionsDefinition.TxData{Recipient: y.addr, Amount: lockAmount, LockedAmount: lockAmount,
			ReleasePerBlock: account.MinLockRelease(lockAmount), DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1)},
		Height: 99, GasPrice: 1, GasUsage: 100000,
	}
	x.sign(t, &lock)
	// Y keeps half the minimum of its own: with the lock, 1.5 x min.
	unstake := stakeTx(t, y, 1, -common.MinStakingUser/2, 2)
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, lock, unstake)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("an unstake judged without the lock paid into the same entry earlier in the block: %v", err)
	}
	applyAll(t, lock, unstake)
	if got := account.GetStakingEntry(1, y.addr.ByteValue).Stake; got != common.MinStakingUser*3/2 {
		t.Errorf("Y holds %d, want %d", got, common.MinStakingUser*3/2)
	}
}

// A staker with no liquid balance withdraws its rewards or unstakes: the
// fee comes out of what the transaction releases, in one step when applied.
// The check compared the fee (and the rewards plus fee) with the STORED
// balance and refused both.
func TestReleaseWithNoLiquidBalancePaysItsOwnFee(t *testing.T) {
	defer account.TakeWriterForTest()()

	k, last := stakingFixture(t)
	if err := account.Stake(k.addr.ByteValue, 1, common.MinStakingUser, 40, 1, false); err != nil {
		t.Fatal(err)
	}
	if err := account.CreditReward(1, k.addr.ByteValue, state02Rewards, 50); err != nil {
		t.Fatal(err)
	}
	setBalance(k.addr, 0)
	withdraw := stakeTx(t, k, 256+1, -state02Rewards, 1)
	unstake := stakeTx(t, k, 1, -common.MinStakingUser, 2)
	for _, tx := range []transactionsDefinition.Transaction{withdraw, unstake} {
		if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, tx)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
			t.Fatalf("%x: a release paying its fee from what it releases was refused: %v", tx.Hash.GetBytes()[:8], err)
		}
	}
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, withdraw, unstake)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("a withdrawal and an unstake with no liquid balance were refused together: %v", err)
	}
	applyAll(t, withdraw, unstake)
	want := state02Rewards + common.MinStakingUser - feeOf(t, withdraw) - feeOf(t, unstake)
	if got := balanceOf(t, k.addr); got != want {
		t.Errorf("balance %d, want %d", got, want)
	}
}

// A stake the sender can no longer pay after the block's earlier transfers
// is refused by the check, not at application.
func TestStakeRefusedOnTheRunningBalance(t *testing.T) {
	k, last := stakingFixture(t)
	setBalance(k.addr, common.MinStakingUser+1_000_000)
	spend := signedTx(t, k, testAddress(9), 1_000_000, 99, 1)
	stake := stakeTx(t, k, 1, common.MinStakingUser, 2)
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, stake)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("a payable stake was refused: %v", err)
	}
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, spend, stake)...), last, nil, true, NoAttestationSettlement(last)); err == nil {
		t.Fatal("a stake whose fee+amount the running balance no longer covers passed the check")
	}
}

// CheckStakingTransaction judges fee+amount against the running balance it
// is given, not the stored balance.
func TestCheckStakingTransactionJudgesTheRunningBalance(t *testing.T) {
	k, _ := stakingFixture(t)
	tx := stakeTx(t, k, 1, common.MinStakingUser, 1)
	blk := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 100}}}
	if CheckStakingTransaction(tx, 0, common.MinStakingUser-1, blk) {
		t.Error("a stake larger than the running balance passed CheckStakingTransaction")
	}
	if !CheckStakingTransaction(tx, 0, 2*common.MinStakingUser, blk) {
		t.Error("a payable stake was refused by CheckStakingTransaction")
	}
}

// thirdPartyLock is x's lock of amount into y's stake in delegated account 1.
func thirdPartyLock(t *testing.T, x stageBKey, y common.Address, amount, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	lock := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: x.addr, SendingTime: 1, Nonce: nonce},
		TxData: transactionsDefinition.TxData{Recipient: y, Amount: amount, LockedAmount: amount,
			ReleasePerBlock: account.MinLockRelease(amount), DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1)},
		Height: 99, GasPrice: 1, GasUsage: 100000,
	}
	x.sign(t, &lock)
	return lock
}

// The order matters: an unstake placed BEFORE the lock that would make its
// remainder valid is judged on the entry as the block leaves it at that
// point - without the lock - and refused by the remainder rule (check-only).
// The control: the same pair in the other order passes.
func TestUnstakeBeforeTheThirdPartyLockIsRefused(t *testing.T) {
	setup := func(t *testing.T) (stageBKey, stageBKey, Block) {
		defer account.TakeWriterForTest()()

		y, last := stakingFixture(t)
		x := anotherRegisteredKey(t)
		setBalance(x.addr, 5*common.MinStakingUser)
		if err := account.Stake(y.addr.ByteValue, 1, common.MinStakingUser, 40, 1, false); err != nil {
			t.Fatal(err)
		}
		return x, y, last
	}
	x, y, last := setup(t)
	lock := thirdPartyLock(t, x, y.addr, common.MinStakingUser, 1)
	unstake := stakeTx(t, y, 1, -common.MinStakingUser/2, 2)
	// The remainder rule is what decides: half the minimum left on the
	// entry without the lock, 1.5 x min with it.
	blk := childOf(last)
	if CheckStakingTransaction(unstake, common.MinStakingUser, 5*common.MinStakingUser, blk) {
		t.Fatal("setup: an unstake leaving half the minimum passed CheckStakingTransaction")
	}
	if !CheckStakingTransaction(unstake, 2*common.MinStakingUser, 5*common.MinStakingUser, blk) {
		t.Fatal("setup: the unstake is refused for a reason other than its remainder")
	}
	_, _, err := CheckBlockTransfers(childOf(last, pooled(t, unstake, lock)...), last, nil, true, NoAttestationSettlement(last))
	if err == nil || !strings.Contains(err.Error(), "staking transactions checking fails") {
		t.Fatalf("an unstake placed before the lock that makes its remainder valid: %v, want the staking check's refusal", err)
	}

	x2, y2, last2 := setup(t)
	lock2 := thirdPartyLock(t, x2, y2.addr, common.MinStakingUser, 3)
	unstake2 := stakeTx(t, y2, 1, -common.MinStakingUser/2, 4)
	if _, _, err := CheckBlockTransfers(childOf(last2, pooled(t, lock2, unstake2)...), last2, nil, true, NoAttestationSettlement(last2)); err != nil {
		t.Fatalf("the same pair with the lock first was refused: %v", err)
	}
}

// A third party's lock creates the owner's staking entry; the owner's own
// stake after it in the same block is not a second own operation: the check
// passes the pair and both apply.
func TestLockCreatingTheEntryThenTheOwnersStake(t *testing.T) {
	y, last := stakingFixture(t)
	x := anotherRegisteredKey(t)
	setBalance(x.addr, 5*common.MinStakingUser)
	lock := thirdPartyLock(t, x, y.addr, common.MinStakingUser, 1)
	stake := stakeTx(t, y, 1, common.MinStakingUser, 2)
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, lock, stake)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("a lock creating the entry followed by the owner's own stake was refused: %v", err)
	}
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{lock, stake}, 100); len(kept) != 2 {
		t.Fatalf("the producer filter kept %d of the lock and the owner's stake", len(kept))
	}
	applyAll(t, lock, stake)
	if got := account.GetStakingEntry(1, y.addr.ByteValue).Stake; got != 2*common.MinStakingUser {
		t.Errorf("Y holds %d, want %d", got, 2*common.MinStakingUser)
	}
}

// TxSpend reports an overflow of fee+amount instead of wrapping.
func TestTxSpendReportsOverflow(t *testing.T) {
	k, _ := stakingFixture(t)
	tx := signedTx(t, k, testAddress(9), math.MaxInt64, 99, 1)
	if fee, err := tx.CalcFee(); err != nil || fee <= 0 {
		t.Fatalf("setup: fee %d, %v", fee, err)
	}
	if got, ok := transactionsPool.TxSpend(tx); ok {
		t.Fatalf("TxSpend of fee + MaxInt64 = %d, reported no overflow", got)
	}
}
