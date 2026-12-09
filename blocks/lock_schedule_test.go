package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 2C, spec section 5: every lock releases in full within
// MaxLockBlocks, records its sender and the slot mask of the signature that
// made it.

// lockTx is a locked stake of amount (locked, release) from sender into
// recipient's stake in delegated account 1, signed by signer in the given
// slot.
func lockTx(t *testing.T, signer stageBKey, signPrimary bool, sender, recipient common.Address, amount, locked, release, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: nonce},
		TxData: transactionsDefinition.TxData{Recipient: recipient, Amount: amount, LockedAmount: locked, ReleasePerBlock: release,
			DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1)},
		Height: common.GetHeight(), GasPrice: 1, GasUsage: 100000,
	}
	signIn(t, &tx, signer, signPrimary)
	return tx
}

func TestVerifyRequiresALockSchedule(t *testing.T) {
	k := registeredStageBKey(t)
	fundWith(k.addr, 10*common.MinStakingUser)
	amount := common.MinStakingUser
	min := account.MinLockRelease(amount)
	friend := testAddress(0xA1)
	cases := []struct {
		name            string
		recipient       common.Address
		locked, release int64
		want            bool
	}{
		{"own lock that never releases", k.addr, amount, 0, false},
		{"own lock slower than MaxLockBlocks", k.addr, amount, min - 1, false},
		{"own lock released within MaxLockBlocks", k.addr, amount, min, true},
		{"third-party lock that never releases", friend, amount, 0, false},
		{"third-party lock slower than MaxLockBlocks", friend, amount, min - 1, false},
		{"third-party lock released within MaxLockBlocks", friend, amount, min, true},
		{"release without a lock", friend, 0, 5, false},
	}
	for i, c := range cases {
		tx := lockTx(t, k, true, k.addr, c.recipient, amount, c.locked, c.release, int64(i+1))
		if got := verifyNow(tx); got != c.want {
			t.Errorf("%s: Verify = %v, want %v", c.name, got, c.want)
		}
	}
}

// The block check applies the rule itself, as the apply pass does.
func TestBlockCheckRefusesALockWithoutSchedule(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	withBalanceTestDB(t)
	initTestAccounts()
	initTestStaking()
	amount := 10 * common.MinStakingUser
	payer := testAddress(0xA2)
	account.SetAccountForTest(account.Account{Address: payer.ByteValue, Balance: amount + 1_000_000})
	blk := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 100}}}
	for i, release := range []int64{0, account.MinLockRelease(amount) - 1} {
		tx := transferTx(t, payer, payer, amount, common.EmptyHash(), byte(i+2))
		tx.TxData.LockedAmount, tx.TxData.ReleasePerBlock = amount, release
		tx.TxData.DelegatedAccountForLocking = common.GetDelegatedAccountAddress(1)
		_ = tx.CalcHashAndSet()
		if CheckStakingTransaction(tx, 0, account.GetBalance(payer.ByteValue), blk) {
			t.Errorf("release %d: the block check accepted a lock outside the schedule", release)
		}
		if err := ProcessTransaction(tx, 100, 1000); err == nil {
			t.Errorf("release %d: a lock outside the schedule was applied", release)
		}
	}
}

func lockOf(t *testing.T, owner common.Address, i int) (common.Address, byte) {
	t.Helper()
	sa := account.GetStakingEntry(1, owner.ByteValue)
	if len(sa.Locks) <= i {
		t.Fatalf("%s has %d lock records, want more than %d", owner.GetHex(), len(sa.Locks), i)
	}
	return common.Address{ByteValue: sa.Locks[i].Sender}, sa.Locks[i].Slots
}

// The mask is the slot of the transaction's signature together with what its
// signing key inherits while voidable and young (as of the parent, as
// ProcessBlockPubKey reads it); a third-party lock into an address with no
// staking entry records its payer.
func TestLocksRecordSenderAndSignatureSlots(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	v := registeredStageBKey(t)
	initTestStaking()
	primary, spare := liveCfg(t)
	parent := blockWithEnc(100, primary, spare)
	amount := common.MinStakingUser
	min := account.MinLockRelease(amount)

	fundWith(v.addr, 10*amount)
	own := lockTx(t, v, true, v.addr, v.addr, amount, amount, min, 1)
	if err := processTransactionAfter(own, 101, 0, &parent); err != nil {
		t.Fatalf("own lock: %v", err)
	}
	if sender, slots := lockOf(t, v.addr, 0); sender.ByteValue != v.addr.ByteValue || slots != pubkeys.Slot1 {
		t.Fatalf("own lock recorded %s / %d, want the staker / slot 1", sender.GetHex(), slots)
	}

	fresh := testAddress(0xA3)
	bySpare := lockTx(t, *v.spare, false, v.addr, fresh, amount, amount, min, 2)
	if err := processTransactionAfter(bySpare, 101, 0, &parent); err != nil {
		t.Fatalf("third-party lock into a fresh address: %v", err)
	}
	if sender, slots := lockOf(t, fresh, 0); sender.ByteValue != v.addr.ByteValue || slots != pubkeys.Slot2 {
		t.Fatalf("third-party lock recorded %s / %d, want the payer / slot 2", sender.GetHex(), slots)
	}

	// A primary key the spare vouched in at 100: a lock it signs at 101 also
	// carries the spare's slot.
	key := rekeyed(t, v, false)
	other := testAddress(0xA4)
	byYoungKey := lockTx(t, key, true, v.addr, other, amount, amount, min, 3)
	if err := processTransactionAfter(byYoungKey, 101, 0, &parent); err != nil {
		t.Fatalf("lock by a young vouched key: %v", err)
	}
	if _, slots := lockOf(t, other, 0); slots != pubkeys.BothSlots {
		t.Fatalf("lock by a young spare-vouched primary recorded mask %d, want both slots", slots)
	}

	// Without the parent block in reach the mask errs to voiding.
	unknown := testAddress(0xA5)
	noParent := lockTx(t, v, true, v.addr, unknown, amount, amount, min, 4)
	if err := ProcessTransaction(noParent, 101, 0); err != nil {
		t.Fatal(err)
	}
	if _, slots := lockOf(t, unknown, 0); slots != pubkeys.BothSlots {
		t.Fatalf("lock applied without its parent recorded mask %d, want both slots", slots)
	}
}

// A genesis lock (height 0) belongs to the staker itself and carries mask 0.
func TestGenesisTransactionLockBelongsToTheStaker(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	v := registeredStageBKey(t)
	initTestStaking()
	amount := common.MinStakingUser
	fundWith(v.addr, 10*amount)
	staker := testAddress(0xA6)
	tx := lockTx(t, v, true, v.addr, staker, amount, amount, account.MinLockRelease(amount), 1)
	parent := Block{}
	if err := processTransactionAfter(tx, 0, 0, &parent); err != nil {
		t.Fatal(err)
	}
	if sender, slots := lockOf(t, staker, 0); sender.ByteValue != staker.ByteValue || slots != pubkeys.NotVoidable {
		t.Fatalf("genesis lock recorded %s / %d, want the staker / 0", sender.GetHex(), slots)
	}
	sa := account.GetStakingEntry(1, staker.ByteValue)
	if got := sa.OwnStake(0); got != amount {
		t.Fatalf("OwnStake of a genesis lock = %d, want %d", got, amount)
	}
}

// The state root commits to each lock's sender and mask.
func TestStateRootCoversLockRecords(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	withBalanceTestDB(t)
	InitStateDB()
	initTestAccounts()
	initTestStaking()
	owner, payer := testAddress(0xA7), testAddress(0xA8)
	if err := account.StakeLockedFor(owner.ByteValue, payer.ByteValue, 1, 1000, 1000, 1000, 5, 1, pubkeys.Slot1); err != nil {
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
	base := root()
	set := func(sender common.Address, slots byte) {
		e := account.GetStakingEntry(1, owner.ByteValue)
		e.Locks[0].Sender, e.Locks[0].Slots = sender.ByteValue, slots
		account.SetStakingEntryForTest(1, e)
	}
	set(payer, pubkeys.Slot2)
	if root() == base {
		t.Fatal("the state root does not cover a lock's slot mask")
	}
	set(owner, pubkeys.Slot1)
	if root() == base {
		t.Fatal("the state root does not cover a lock's sender")
	}
	set(payer, pubkeys.Slot1)
	if root() != base {
		t.Fatal("the state root is not a function of the lock records")
	}
}
