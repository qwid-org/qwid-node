package blocks

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/wallet"
)

// Stage 2C, spec section 4 (Task 6): an account policy is recorded pending
// and takes force RecoveryCommitMaturityBlocks later, at the end of block
// PolicyPendingHeight + W - 1; a scheme break promotes none and voids every
// pending one.

const policyWeek = common.RecoveryCommitMaturityBlocks

// quietBlockAt is a block at height that changes no scheme, with its parent.
func quietBlockAt(t *testing.T, height int64) (b, parent Block) {
	t.Helper()
	primary, spare := liveCfg(t)
	parent = blockWithEnc(height-1, primary, spare)
	b = blockWithEnc(height, primary, spare)
	if brokenSlots(b, parent) != 0 {
		t.Fatal("setup: the quiet block breaks a scheme")
	}
	return b, parent
}

func endQuietBlock(t *testing.T, height int64) {
	defer account.TakeWriterForTest()()

	t.Helper()
	b, parent := quietBlockAt(t, height)
	endOfBlockMaintenance(b, parent)
}

func policyState(t *testing.T) {
	t.Helper()
	logger.InitLogger()
	withBalanceTestDB(t)
	InitStateDB()
	initTestAccounts()
	initTestStaking()
}

// policyTransfer is a policy transaction of a (unsigned: ProcessTransaction
// does not verify).
func policyTransfer(t *testing.T, a common.Address, delay int64, signers []common.Address, marker byte) transactionsDefinition.Transaction {
	t.Helper()
	tx := transferTx(t, a, a, 0, common.EmptyHash(), marker)
	tx.TxData.EscrowTransactionsDelay = delay
	if len(signers) > 0 {
		tx.TxData.MultiSignNumber = uint8(len(signers))
		for _, s := range signers {
			tx.TxData.MultiSignAddresses = append(tx.TxData.MultiSignAddresses, s.ByteValue)
		}
	}
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	return tx
}

func cancelTransfer(t *testing.T, a common.Address, marker byte) transactionsDefinition.Transaction {
	t.Helper()
	tx := transferTx(t, a, a, 0, common.EmptyHash(), marker)
	tx.TxData.OptData = append([]byte(nil), common.PolicyCancelMarker...)
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	return tx
}

func accountNow(t *testing.T, a common.Address) account.Account {
	t.Helper()
	acc := account.GetAccount(a.ByteValue, 0)
	ok := account.AccountStored(a.ByteValue)
	if !ok {
		t.Fatalf("no account %s", a.GetHex())
	}
	return acc
}

func TestPolicyTransactionIsPendingUntilItsWeekEnds(t *testing.T) {
	defer account.TakeWriterForTest()()

	policyState(t)
	a := testAddress(0x71)
	account.SetAccountForTest(account.Account{Address: a.ByteValue, Balance: 1_000_000})
	const p = int64(100)
	tx := policyTransfer(t, a, 17280, nil, 1)
	if err := ProcessTransaction(tx, p, 1); err != nil {
		t.Fatal(err)
	}
	acc := accountNow(t, a)
	if acc.TransactionDelay != 0 || acc.PendingTransactionDelay != 17280 || acc.PolicyPendingHeight != p {
		t.Fatalf("after the policy transaction: delay %d, pending %d at %d", acc.TransactionDelay, acc.PendingTransactionDelay, acc.PolicyPendingHeight)
	}
	if acc.Balance != 1_000_000-feeOf(t, tx) {
		t.Fatalf("balance %d, want the fee paid", acc.Balance)
	}
	endQuietBlock(t, p)
	endQuietBlock(t, p+policyWeek-2)
	if accountNow(t, a).TransactionDelay != 0 {
		t.Fatal("the policy took force before the end of block P+W-1")
	}
	endQuietBlock(t, p+policyWeek-1)
	if acc := accountNow(t, a); acc.TransactionDelay != 17280 || acc.HasPendingPolicy() {
		t.Fatalf("after block P+W-1: delay %d, pending %v", acc.TransactionDelay, acc.HasPendingPolicy())
	}
}

// Two policy transactions, or a policy and a cancel, of one sender in one
// block: the last one in block order wins (the check refuses neither).
func TestLastPolicyTransactionOfABlockWins(t *testing.T) {
	defer account.TakeWriterForTest()()

	policyState(t)
	a, s := testAddress(0x72), testAddress(0x73)
	account.SetAccountForTest(account.Account{Address: a.ByteValue, Balance: 1_000_000})
	for _, tx := range []transactionsDefinition.Transaction{policyTransfer(t, a, 10, nil, 1), policyTransfer(t, a, 0, []common.Address{s}, 2)} {
		if err := ProcessTransaction(tx, 100, 1); err != nil {
			t.Fatalf("a second policy change in the block failed it: %v", err)
		}
	}
	if acc := accountNow(t, a); acc.PendingTransactionDelay != 0 || acc.PendingMultiSignNumber != 1 || acc.PendingMultiSignAddresses[0] != s.ByteValue {
		t.Fatalf("pending %+v, want the later multisig", acc)
	}
	if err := ProcessTransaction(cancelTransfer(t, a, 3), 100, 1); err != nil {
		t.Fatal(err)
	}
	if accountNow(t, a).HasPendingPolicy() {
		t.Fatal("a cancel after the policy left it pending")
	}
	if err := ProcessTransaction(policyTransfer(t, a, 20, nil, 4), 100, 1); err != nil {
		t.Fatal(err)
	}
	if acc := accountNow(t, a); acc.PendingTransactionDelay != 20 || acc.PolicyPendingHeight != 100 {
		t.Fatalf("a policy after the cancel: pending %d at %d", acc.PendingTransactionDelay, acc.PolicyPendingHeight)
	}
}

func TestNewerPolicyRestartsTheWeek(t *testing.T) {
	defer account.TakeWriterForTest()()

	policyState(t)
	a := testAddress(0x74)
	account.SetAccountForTest(account.Account{Address: a.ByteValue, Balance: 1_000_000})
	if err := ProcessTransaction(policyTransfer(t, a, 10, nil, 1), 100, 1); err != nil {
		t.Fatal(err)
	}
	if err := ProcessTransaction(policyTransfer(t, a, 30, nil, 2), 200, 1); err != nil {
		t.Fatal(err)
	}
	endQuietBlock(t, 100+policyWeek-1)
	if accountNow(t, a).PolicyInForce() {
		t.Fatal("the replaced policy's week still counted")
	}
	endQuietBlock(t, 200+policyWeek-1)
	if accountNow(t, a).TransactionDelay != 30 {
		t.Fatal("the newer policy did not take force after its own week")
	}
}

func TestPolicyCancelWithNothingPendingOnlyPaysTheFee(t *testing.T) {
	defer account.TakeWriterForTest()()

	policyState(t)
	a := testAddress(0x75)
	account.SetAccountForTest(account.Account{Address: a.ByteValue, Balance: 1_000_000})
	tx := cancelTransfer(t, a, 1)
	if err := ProcessTransaction(tx, 100, 1); err != nil {
		t.Fatalf("a cancel with nothing pending failed: %v", err)
	}
	acc := accountNow(t, a)
	if acc.Balance != 1_000_000-feeOf(t, tx) || acc.HasPendingPolicy() || acc.PolicyInForce() {
		t.Fatalf("after the cancel: %+v", acc)
	}
}

// From an account with a policy in force the cancel is an ordinary self
// transfer of nothing: held like any transfer, clearing nothing.
func TestPolicyCancelFromAnEscrowAccountIsHeldAndChangesNothing(t *testing.T) {
	defer account.TakeWriterForTest()()

	policyState(t)
	freshPolicyPools(t)
	a := testAddress(0x76)
	account.SetAccountForTest(account.Account{Address: a.ByteValue, Balance: 1_000_000})
	withAccountPolicy(t, a, 10)
	tx := cancelTransfer(t, a, 1)
	if err := ProcessTransaction(tx, 100, 1); err != nil {
		t.Fatal(err)
	}
	if !transactionsPool.PoolTxEscrow.HasTransaction(tx.Hash.GetBytes()) {
		t.Fatal("the cancel from an escrow account was not held")
	}
	if acc := accountNow(t, a); acc.TransactionDelay != 10 {
		t.Fatalf("the cancel changed the policy in force: delay %d", acc.TransactionDelay)
	}
}

// A policy transaction from an account with a policy in force (it slipped
// past the check: an old pool, a rule drift) changes nothing and does not
// fail the block: held like any transfer of the account, fee paid
// (fix round 1, M5).
func TestPolicyOverOneInForceIsHeldAndDoesNotFailTheBlock(t *testing.T) {
	defer account.TakeWriterForTest()()

	policyState(t)
	freshPolicyPools(t)
	a := testAddress(0x77)
	account.SetAccountForTest(account.Account{Address: a.ByteValue, Balance: 1_000_000})
	withAccountPolicy(t, a, 10)
	tx := policyTransfer(t, a, 20, nil, 1)
	if err := ProcessTransaction(tx, 100, 1); err != nil {
		t.Fatalf("a policy over one in force failed the block: %v", err)
	}
	acc := accountNow(t, a)
	if acc.TransactionDelay != 10 || acc.HasPendingPolicy() {
		t.Fatalf("the policy in force changed: delay %d, pending %v", acc.TransactionDelay, acc.HasPendingPolicy())
	}
	if acc.Balance != 1_000_000-feeOf(t, tx) {
		t.Fatalf("balance %d, want the fee paid", acc.Balance)
	}
	if !transactionsPool.PoolTxEscrow.HasTransaction(tx.Hash.GetBytes()) {
		t.Fatal("the transaction was not held like any transfer of the escrow account")
	}
}

// A replacement or a cancel in the policy's last waiting block applies
// before that block's promotion (transfers first, maintenance last): the
// replacement restarts the week, the cancel leaves nothing (fix round 1, M5).
func TestReplacementAndCancelInTheLastWaitingBlockBeatItsPromotion(t *testing.T) {
	defer account.TakeWriterForTest()()

	const p = int64(100)
	last := p + policyWeek - 1
	for _, cancel := range []bool{false, true} {
		policyState(t)
		a := testAddress(0x78)
		account.SetAccountForTest(account.Account{Address: a.ByteValue, Balance: 1_000_000})
		if err := ProcessTransaction(policyTransfer(t, a, 10, nil, 1), p, 1); err != nil {
			t.Fatal(err)
		}
		tx := policyTransfer(t, a, 30, nil, 2)
		if cancel {
			tx = cancelTransfer(t, a, 2)
		}
		if err := ProcessTransaction(tx, last, 1); err != nil {
			t.Fatal(err)
		}
		endQuietBlock(t, last)
		acc := accountNow(t, a)
		if acc.PolicyInForce() {
			t.Fatalf("cancel %v: the policy took force despite the change in its last block (delay %d)", cancel, acc.TransactionDelay)
		}
		if cancel && acc.HasPendingPolicy() {
			t.Fatal("the cancel in the last block left the policy pending")
		}
		if !cancel && (acc.PendingTransactionDelay != 30 || acc.PolicyPendingHeight != last) {
			t.Fatalf("the replacement: pending %d at %d, want 30 at %d", acc.PendingTransactionDelay, acc.PolicyPendingHeight, last)
		}
	}
}

// signedPolicy is k's policy transaction, signed.
func signedPolicy(t *testing.T, k stageBKey, spoil func(*transactionsDefinition.Transaction), nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: k.addr, EscrowTransactionsDelay: 17280},
		Height:  99, GasPrice: 1, GasUsage: 100000,
	}
	if spoil != nil {
		spoil(&tx)
	}
	k.sign(t, &tx)
	return tx
}

// A policy rides only on its own transaction, with consistent values.
func TestPolicyVerifiesOnlyOnItsOwnTransaction(t *testing.T) {
	k := registeredStageBKey(t)
	fund(k.addr)
	if !verifyNow(signedPolicy(t, k, nil, 1)) {
		t.Fatal("an escrow policy of the sender's own account does not verify")
	}
	s1, s2 := testAddress(0x51), testAddress(0x52)
	multi := func(x *transactionsDefinition.Transaction) {
		x.TxData.EscrowTransactionsDelay = 0
		x.TxData.MultiSignNumber = 2
		x.TxData.MultiSignAddresses = [][common.AddressLength]byte{s1.ByteValue, s2.ByteValue}
	}
	if !verifyNow(signedPolicy(t, k, multi, 2)) {
		t.Fatal("a multisig policy does not verify")
	}
	min := common.MinStakingUser
	bad := map[string]func(*transactionsDefinition.Transaction){
		"a lock to self": func(x *transactionsDefinition.Transaction) {
			x.TxData.Amount, x.TxData.LockedAmount, x.TxData.ReleasePerBlock = min, min, account.MinLockRelease(min)
			x.TxData.DelegatedAccountForLocking = common.GetDelegatedAccountAddress(1)
		},
		"a stake": func(x *transactionsDefinition.Transaction) {
			x.TxData.Recipient, x.TxData.Amount = common.GetDelegatedAccountAddress(1), min
		},
		"an approval": func(x *transactionsDefinition.Transaction) {
			x.TxParam.MultiSignTx = common.BytesToHash([]byte{9})
		},
		"a repeated signer": func(x *transactionsDefinition.Transaction) {
			multi(x)
			x.TxData.MultiSignAddresses[1] = s1.ByteValue
		},
		"signers without a threshold": func(x *transactionsDefinition.Transaction) {
			x.TxData.MultiSignAddresses = [][common.AddressLength]byte{s1.ByteValue}
		},
		"escrow and multisig": func(x *transactionsDefinition.Transaction) {
			x.TxData.MultiSignNumber = 1
			x.TxData.MultiSignAddresses = [][common.AddressLength]byte{s1.ByteValue}
		},
		"another account": func(x *transactionsDefinition.Transaction) {
			x.TxData.Recipient = testAddress(0x53)
		},
		"a delay beyond the maximum": func(x *transactionsDefinition.Transaction) {
			x.TxData.EscrowTransactionsDelay = common.MaxTransactionDelay + 1
		},
	}
	for name, spoil := range bad {
		if verifyNow(signedPolicy(t, k, spoil, 3)) {
			t.Errorf("a policy on %s verifies", name)
		}
	}
	// The stake and the lock to self are refused for the policy they carry,
	// not for anything else: without it they verify (fix round 1, M4).
	noPolicy := func(x *transactionsDefinition.Transaction) { x.TxData.EscrowTransactionsDelay = 0 }
	for _, name := range []string{"a stake", "a lock to self"} {
		spoil := bad[name]
		if !verifyNow(signedPolicy(t, k, func(x *transactionsDefinition.Transaction) { spoil(x); noPolicy(x) }, 4)) {
			t.Errorf("%s without a policy does not verify: the case does not test the policy rule", name)
		}
	}
}

func TestPolicyVerifiesOverAPendingOneNotOverOneInForce(t *testing.T) {
	defer account.TakeWriterForTest()()

	k := registeredStageBKey(t)
	fund(k.addr)
	if err := account.SetPendingPolicy(k.addr.ByteValue, 10, 0, nil, 50); err != nil {
		t.Fatal(err)
	}
	if !verifyNow(signedPolicy(t, k, nil, 1)) {
		t.Fatal("a policy over a pending one does not verify")
	}
	account.PromoteDuePolicies(50 + policyWeek - 1)
	if verifyNow(signedPolicy(t, k, nil, 2)) {
		t.Fatal("a policy over one in force verifies")
	}
}

// The cancel is an ordinary transaction: valid always for an opened
// identity, nothing for one without spare cover (and wallets say so).
func TestPolicyCancelVerifiesAsAnOrdinaryTransaction(t *testing.T) {
	k := registeredStageBKey(t)
	fund(k.addr)
	cancel := func(k stageBKey) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: 7},
			TxData:  transactionsDefinition.TxData{Recipient: k.addr, OptData: append([]byte(nil), common.PolicyCancelMarker...)},
			Height:  99, GasPrice: 1, GasUsage: 100000,
		}
		k.sign(t, &tx)
		return tx
	}
	if tx := cancel(k); !verifyNow(tx) || !transactionsDefinition.IsPolicyCancel(tx) {
		t.Fatal("the cancel of an opened identity does not verify")
	}
	unopened := primaryOnlyStageBKey(t)
	fund(unopened.addr)
	tx := cancel(unopened)
	if verifyNow(tx) {
		t.Fatal("an identity without spare cover sent a cancel")
	}
	if wallet.SendRefusal(wallet.RegisteredKeys{AnyPrimary: true}, len(tx.TxData.Pubkey.GetBytes()) > 0, tx.IsPureRegistration(), false, nil, false, tx.WalletShape()) == "" {
		t.Fatal("a wallet without spare cover would send the cancel")
	}
}

// policyAccounts: due's policy has its last waiting block at brk (recorded
// at brk-W+1), young's one block later, inForce has a policy in force.
func policyAccounts(t *testing.T, brk int64) (due, young, inForce common.Address) {
	defer account.TakeWriterForTest()()

	t.Helper()
	policyState(t)
	due, young, inForce = testAddress(0x91), testAddress(0x92), testAddress(0x93)
	for _, a := range []common.Address{due, young, inForce} {
		account.SetAccountForTest(account.Account{Address: a.ByteValue, Balance: 1_000})
	}
	if err := account.SetPendingPolicy(due.ByteValue, 30, 0, nil, brk-policyWeek+1); err != nil {
		t.Fatal(err)
	}
	if err := account.SetPendingPolicy(young.ByteValue, 0, 1, [][common.AddressLength]byte{testAddress(0x99).ByteValue}, brk-policyWeek+2); err != nil {
		t.Fatal(err)
	}
	withAccountPolicy(t, inForce, 40)
	return due, young, inForce
}

// A break promotes no policy: every one still pending is voided, also one
// whose last waiting block is the break block; a policy in force (promoted at
// the end of an earlier block) is untouched. The same block without the
// break promotes the due one and voids nothing (fix round 1, I1).
func TestSchemeBreakVoidsEveryPendingPolicy(t *testing.T) {
	defer account.TakeWriterForTest()()

	const brk = int64(100_000)
	due, young, inForce := policyAccounts(t, brk)
	earlier := testAddress(0x98)
	account.SetAccountForTest(account.Account{Address: earlier.ByteValue, Balance: 1_000})
	if err := account.SetPendingPolicy(earlier.ByteValue, 50, 0, nil, brk-policyWeek); err != nil {
		t.Fatal(err)
	}
	endQuietBlock(t, brk-1)
	if accountNow(t, earlier).TransactionDelay != 50 {
		t.Fatal("setup: the earlier policy did not take force at the end of brk-1")
	}
	pause, parent := pauseOf(t, brk)
	endOfBlockMaintenance(pause, parent)
	for name, a := range map[string]common.Address{"the policy whose last waiting block is the break": due, "the young policy": young} {
		if acc := accountNow(t, a); acc.PolicyInForce() || acc.HasPendingPolicy() || acc.PolicyPendingHeight != 0 {
			t.Fatalf("%s survived the break: %+v", name, acc)
		}
	}
	if acc := accountNow(t, inForce); acc.TransactionDelay != 40 {
		t.Fatal("the break touched a policy in force")
	}
	if acc := accountNow(t, earlier); acc.TransactionDelay != 50 {
		t.Fatal("the break touched a policy that took force at the end of brk-1")
	}

	due, young, _ = policyAccounts(t, brk)
	endQuietBlock(t, brk)
	if accountNow(t, due).TransactionDelay != 30 {
		t.Fatal("the policy due at a quiet block was not promoted")
	}
	if acc := accountNow(t, young); !acc.HasPendingPolicy() || acc.PolicyInForce() {
		t.Fatal("a quiet block voided or promoted a policy one block short")
	}
	endQuietBlock(t, brk+1)
	if accountNow(t, young).MultiSignNumber != 1 {
		t.Fatal("the young policy did not take force at the end of its own last block")
	}
}

// One boundary for everything that matures (fix round 1, I1): a recovery
// commitment, an account policy and an operator change recorded so that the
// break block is their last waiting block - none takes force at the break;
// the same three recorded one block earlier, in force or matured during the
// break block, all survive it.
func TestSchemeBreakBoundaryIsTheSameForCommitmentsPoliciesAndOperators(t *testing.T) {
	defer account.TakeWriterForTest()()

	const brk = int64(100_000)
	for _, earlier := range []bool{false, true} {
		policyState(t)
		a, spare, c := testAddress(0xA1), testAddress(0xA2), testAddress(0xA3)
		oldOp, newOp := testAddress(0xA4), testAddress(0xA5)
		account.SetAccountForTest(account.Account{Address: a.ByteValue, Balance: 1_000})
		shift := int64(0)
		if earlier {
			shift = 1
		}
		p := brk - policyWeek + 1 - shift // commitment and policy
		if err := account.SetAccountCommitments(a.ByteValue, spare.ByteValue, c.ByteValue, p, false); err != nil {
			t.Fatal(err)
		}
		if err := account.SetPendingPolicy(a.ByteValue, 20, 0, nil, p); err != nil {
			t.Fatal(err)
		}
		account.SetDelegatedForTest(1, func(d *account.Delegated) {
			d.Operator = oldOp.ByteValue
			d.PendingOperator = newOp.ByteValue
			// Due at the end of block PendingSince + D - 1: brk, or brk-1.
			d.PendingSince = brk - common.OperatorChangeDelayBlocks + 1 - shift
		})

		endQuietBlock(t, brk-1)
		pause, parent := pauseOf(t, brk)
		endOfBlockMaintenance(pause, parent)

		acc := accountNow(t, a)
		commitment := acc.EffectiveRecoveryCommit(brk+1) == c.ByteValue
		policy := acc.TransactionDelay == 20
		operator := account.GetDelegated(1).Operator == newOp.ByteValue
		if commitment != earlier || policy != earlier || operator != earlier {
			t.Fatalf("recorded one block earlier %v: commitment in force %v, policy in force %v, operator changed %v; want all %v",
				earlier, commitment, policy, operator, earlier)
		}
	}
}

// A rewind across the break brings the voided policies back (accounts
// snapshot), re-applying gives the same state root, and the reloaded pending
// policies are still promoted when due (the index is rebuilt).
func TestPolicyVoidRewindsAndReapplies(t *testing.T) {
	defer account.TakeWriterForTest()()

	const brk = int64(100_000)
	_, young, _ := policyAccounts(t, brk)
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
	before := root()
	pause, parent := pauseOf(t, brk)
	endOfBlockMaintenance(pause, parent)
	broken := root()
	if broken == before {
		t.Fatal("setup: the break changed nothing")
	}
	for _, again := range []bool{false, true} {
		if err := RewindState(brk - 1); err != nil {
			t.Fatal(err)
		}
		if root() != before {
			t.Fatal("the rewind did not restore the pending policies")
		}
		if !again {
			account.ResetOperatorTriggers()
			endOfBlockMaintenance(pause, parent)
			if root() != broken {
				t.Fatal("re-applying the break gives another state root")
			}
		}
	}
	endQuietBlock(t, brk)
	endQuietBlock(t, brk+1)
	if accountNow(t, young).MultiSignNumber != 1 {
		t.Fatal("a pending policy reloaded from a snapshot was not promoted")
	}
}

func TestStateRootCoversThePendingPolicy(t *testing.T) {
	policyState(t)
	a := testAddress(0x94)
	base := account.Account{Address: a.ByteValue, Balance: 1_000}
	rootWith := func(acc account.Account) common.Hash {
		t.Helper()
		account.SetAccountForTest(acc)
		h, err := ComputeStateRoot()
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	plain := rootWith(base)
	variants := map[string]func(*account.Account){
		"pending delay":   func(x *account.Account) { x.PendingTransactionDelay = 5; x.PolicyPendingHeight = 3 },
		"pending number":  func(x *account.Account) { x.PendingMultiSignNumber = 1; x.PolicyPendingHeight = 3 },
		"pending signers": func(x *account.Account) { x.PendingMultiSignAddresses = [][common.AddressLength]byte{{1}} },
		"pending height":  func(x *account.Account) { x.PolicyPendingHeight = 3 },
	}
	seen := map[common.Hash]string{plain: "plain"}
	for name, set := range variants {
		v := base
		set(&v)
		r := rootWith(v)
		if prev, dup := seen[r]; dup {
			t.Errorf("%s gives the same state root as %s", name, prev)
		}
		seen[r] = name
	}
	// Prefix-free: one signer moved from the pending list to the next field
	// cannot give the same root.
	x, y := base, base
	x.PendingMultiSignAddresses = [][common.AddressLength]byte{{1}, {2}}
	y.PendingMultiSignAddresses = [][common.AddressLength]byte{{1}}
	y.PolicyPendingHeight = 2
	if rootWith(x) == rootWith(y) {
		t.Fatal("the pending signer list is not length-prefixed in the state root")
	}
}

// A transfer signed while the policy was pending and still pooled when it
// takes force: the last block under the plain rules takes it without a hold
// fee; from the next one it owes one, so pool admission refuses it, the
// producer filter drops it and the block check refuses a block carrying it.
func TestTransferPooledAcrossMaturityIsDropped(t *testing.T) {
	defer account.TakeWriterForTest()()

	k := registeredStageBKey(t)
	fund(k.addr)
	initTestStaking()
	freshPolicyPools(t)
	const last = int64(100_000) // the policy's last waiting block
	if err := account.SetPendingPolicy(k.addr.ByteValue, 17280, 0, nil, last-policyWeek+1); err != nil {
		t.Fatal(err)
	}
	tx := signedTx(t, k, testAddress(0x95), 5, last-1, 1)
	hashes := pooled(t, tx)

	parent := parentAt(t, last-1)
	if _, _, err := CheckBlockTransfers(childOf(parent, hashes...), parent, nil, true, NoAttestationSettlement(parent)); err != nil {
		t.Fatalf("block P+W-1 refused the transfer under the plain rules: %v", err)
	}
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{tx}, last); len(kept) != 1 {
		t.Fatal("the producer of block P+W-1 left the transfer out")
	}
	if err := HeldTxRefusal(tx, nil); err != nil {
		t.Fatalf("held refusal before maturity: %v", err)
	}

	endQuietBlock(t, last)
	if accountNow(t, k.addr).TransactionDelay != 17280 {
		t.Fatal("setup: the policy did not take force")
	}
	if err := HeldTxRefusal(tx, nil); err == nil || !strings.Contains(err.Error(), "held") {
		t.Fatalf("pool admission after maturity: %v, want the hold fee refusal", err)
	}
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{tx}, last+1); len(kept) != 0 {
		t.Fatal("the producer of block P+W kept the transfer without a hold fee")
	}
	if transactionsPool.PoolsTx.HasTransaction(tx.Hash.GetBytes()) {
		t.Fatal("the filter left the dead transfer in the pool")
	}
	parent = parentAt(t, last)
	if _, _, err := CheckBlockTransfers(childOf(parent, hashes...), parent, nil, true, NoAttestationSettlement(parent)); err == nil {
		t.Fatal("block P+W took the transfer without a hold fee")
	}
}

// A policy transaction pooled while the account had none in force can never
// apply once one is in force: the producer filter drops it.
func TestPolicyTransactionOverAMaturedPolicyIsDropped(t *testing.T) {
	k := registeredStageBKey(t)
	fund(k.addr)
	freshPolicyPools(t)
	tx := signedPolicy(t, k, nil, 1)
	pooled(t, tx)
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{tx}, 100); len(kept) != 1 {
		t.Fatal("the filter left out a policy of a plain account")
	}
	withAccountPolicy(t, k.addr, 10)
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{tx}, 100); len(kept) != 0 {
		t.Fatal("the filter kept a policy over one in force")
	}
	if transactionsPool.PoolsTx.HasTransaction(tx.Hash.GetBytes()) {
		t.Fatal("the dead policy transaction stayed pooled")
	}
}

// A genesis transaction's policy applies to its recipient, in force at once.
func TestGenesisTransactionPolicyAppliesToItsRecipientInForce(t *testing.T) {
	defer account.TakeWriterForTest()()

	policyState(t)
	op, hot := testAddress(0x96), testAddress(0x97)
	account.SetAccountForTest(account.Account{Address: op.ByteValue, Balance: 1_000_000})
	tx := transferTx(t, op, hot, 1000, common.EmptyHash(), 1)
	tx.Height, tx.GasPrice, tx.GasUsage = 0, 0, 0
	tx.TxData.EscrowTransactionsDelay = 17280
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	if err := ProcessTransaction(tx, 0, 1); err != nil {
		t.Fatal(err)
	}
	if acc := accountNow(t, hot); acc.TransactionDelay != 17280 || acc.HasPendingPolicy() || acc.Balance != 1000 {
		t.Fatalf("genesis recipient: delay %d pending %v balance %d", acc.TransactionDelay, acc.HasPendingPolicy(), acc.Balance)
	}
	if acc := accountNow(t, op); acc.PolicyInForce() || acc.HasPendingPolicy() {
		t.Fatal("the genesis policy landed on the sender")
	}
}

func TestBreakBlockPromotesNoPolicy(t *testing.T) {
	defer account.TakeWriterForTest()()

	const h = int64(200_000)
	due, young, _ := policyAccounts(t, h)
	if err := account.SetPendingPolicy(young.ByteValue, 50, 0, nil, h); err != nil {
		t.Fatal(err)
	}
	pause, parent := pauseOf(t, h)
	endOfBlockMaintenance(pause, parent)
	for _, addr := range []common.Address{due, young} {
		a := account.GetAccount(addr.ByteValue, h+1)
		if a.HasPendingPolicy() || a.PolicyInForce() {
			t.Fatalf("break retained policy for %x", addr.ByteValue)
		}
	}
	breaks := account.SchemeBreaks()
	if len(breaks) != 1 || breaks[0] != h {
		t.Fatalf("recorded breaks %v", breaks)
	}
}
