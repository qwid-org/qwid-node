package blocks

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

const qwd = int64(100_000_000)

type policyFeeCase struct {
	owner, shop stageBKey
	h           int64
	nonce       int64
	bound       bool // the sums are in the account record, not in the history
}

// inBothModes runs f below the activation height, where the sums come from
// this node's history, and above it, where they are in the record.
func inBothModes(t *testing.T, kind string, f func(*testing.T, *policyFeeCase)) {
	for _, bound := range []bool{false, true} {
		t.Run(map[bool]string{false: "below activation", true: "from activation"}[bound], func(t *testing.T) {
			activation := int64(1) << 40
			if bound {
				activation = 1
			}
			t.Cleanup(SetPolicyFeeActivationForTest(activation))
			c := newPolicyFeeCase(t, kind)
			c.bound = bound
			f(t, c)
		})
	}
}

// newPolicyFeeCase is an account holding 1,000,000 QWD: kind "multisig" (2
// signers), "escrow" or "plain".
func newPolicyFeeCase(t *testing.T, kind string) *policyFeeCase {
	t.Helper()
	t.Cleanup(account.TakeWriterForTest())
	t.Cleanup(account.SnapshotStateForTest())
	newRecoveryFixture(t)
	c := &policyFeeCase{owner: fundedPayer(t), shop: fundedPayer(t), h: common.GetHeight() + 1, nonce: 100}
	freshPolicyPools(t)
	switch kind {
	case "multisig":
		withAccountPolicy(t, c.owner.addr, 0, c.shop.addr, fundedPayer(t).addr)
	case "escrow":
		withAccountPolicy(t, c.owner.addr, common.MaxTransactionDelay)
	}
	if err := account.AddBalance(c.owner.addr.ByteValue, 1_000_000*qwd-account.GetBalance(c.owner.addr.ByteValue)); err != nil {
		t.Fatal(err)
	}
	return c
}

func (c *policyFeeCase) tx(t *testing.T, price, gas int64, change func(*transactionsDefinition.Transaction)) transactionsDefinition.Transaction {
	t.Helper()
	c.nonce++
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: c.owner.addr, SendingTime: 1, Nonce: c.nonce},
		TxData:  transactionsDefinition.TxData{Recipient: c.shop.addr, Amount: 1},
		Height:  c.h - 1, GasPrice: price, GasUsage: gas,
	}
	if change != nil {
		change(&tx)
	}
	c.owner.sign(t, &tx)
	return tx
}

// include puts tx in this node's history as a block at height would.
func (c *policyFeeCase) include(t *testing.T, tx transactionsDefinition.Transaction, height int64) {
	t.Helper()
	if err := tx.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	account.AddTransactionsSender(c.owner.addr.ByteValue, tx.GetHash())
	transactionsPool.MarkTxIncluded(tx.Hash.GetBytes(), height)
	fee, err := tx.CalcFee()
	if err != nil {
		t.Fatal(err)
	}
	if err := chargePolicyFee(&tx, fee, height); err != nil {
		t.Fatal(err)
	}
}

func (c *policyFeeCase) kept(t *testing.T, txs ...transactionsDefinition.Transaction) int {
	t.Helper()
	freshMainPool(t, txs...)
	return len(FilterUnbuildableTransactions(append([]transactionsDefinition.Transaction{}, txs...), c.h))
}

// GHSA-9mf4-xj55-c58m, the report's attack: the least amount, the dearest fee.
func TestPolicyAccountCannotBurnCoinsAsGas(t *testing.T) {
	for _, kind := range []string{"multisig", "escrow"} {
		t.Run(kind, func(t *testing.T) {
			c := newPolicyFeeCase(t, kind)
			attack := c.tx(t, common.MaxGasPrice, common.MaxGasUsage, nil)
			if err := PolicyFeeRefusal(attack, c.h); !errors.Is(err, ErrPolicyFee) {
				t.Fatalf("the pool takes a 13,700 QWD fee: %v", err)
			}
			if n := c.kept(t, attack); n != 0 {
				t.Fatal("the producer includes it")
			}
			if transactionsPool.PoolsTx.TransactionExists(attack.Hash.GetBytes()) {
				t.Fatal("it stays pooled")
			}
			// The gas price stays free: a transfer at the highest one passes.
			dear := c.tx(t, common.MaxGasPrice, 30_000, nil)
			if err := PolicyFeeRefusal(dear, c.h); err != nil {
				t.Fatal(err)
			}
			if n := c.kept(t, dear); n != 1 {
				t.Fatal("the producer leaves out a transfer at the highest price")
			}
			for gas, want := range map[int64]bool{policyMaxGas: true, policyMaxGas + 1: false} {
				if err := PolicyFeeRefusal(c.tx(t, 2000, gas, nil), c.h); (err == nil) != want {
					t.Fatalf("%d gas: %v", gas, err)
				}
			}
		})
	}
	t.Run("plain", func(t *testing.T) {
		c := newPolicyFeeCase(t, "plain")
		if err := PolicyFeeRefusal(c.tx(t, common.MaxGasPrice, common.MaxGasUsage, nil), c.h); err != nil {
			t.Fatalf("an account without a policy is bound: %v", err)
		}
	})
}

// Many smaller fees burn as much as one: a block's worth stops at the day's
// budget, and the blocks after it count what was paid.
func TestPolicyAccountDailyFees(t *testing.T) {
	inBothModes(t, "multisig", policyAccountDailyFees)
}

func policyAccountDailyFees(t *testing.T, c *policyFeeCase) {
	var txs []transactionsDefinition.Transaction
	for i := 0; i < 8; i++ {
		txs = append(txs, c.tx(t, common.MaxGasPrice, policyMaxGas, nil)) // 100 QWD each
	}
	if n := c.kept(t, txs...); n != 5 {
		t.Fatalf("a block takes %d fees of 100 QWD, want 5", n)
	}
	if !transactionsPool.PoolsTx.TransactionExists(txs[7].Hash.GetBytes()) {
		t.Fatal("a transfer over the budget left the pool instead of waiting")
	}

	at := c.h - 1
	for _, tx := range txs[:5] {
		c.include(t, tx, at)
	}
	next := c.tx(t, 2000, 30_000, nil)
	if err := PolicyFeeRefusal(next, c.h); !errors.Is(err, ErrPolicyFee) {
		t.Fatalf("the budget is spent, the pool says %v", err)
	}
	if n := c.kept(t, next); n != 0 {
		t.Fatal("the budget is spent, the producer includes another")
	}
	// The record's window ends a block before the history's.
	last := at + policyFeeWindow
	if c.bound {
		last--
	}
	if err := PolicyFeeRefusal(next, last); err == nil {
		t.Fatal("the fees are forgotten a block early")
	}
	if err := PolicyFeeRefusal(next, last+1); err != nil {
		t.Fatalf("a day later: %v", err)
	}
	if c.bound {
		return // services' test rewinds the record with real blocks
	}
	// A rewind takes the inclusion back, and with it the fees.
	for _, tx := range txs[:5] {
		transactionsPool.UnmarkTxIncluded(tx.Hash.GetBytes())
	}
	if err := PolicyFeeRefusal(next, c.h+1); err != nil {
		t.Fatalf("fees of blocks no longer on the chain count: %v", err)
	}
}

// Whoever stole an escrow account's key may spend its day's fees. The owner
// still cancels the transfers, as today's wallets build it, and registers a key.
func TestSpentBudgetLeavesTheOwnerAWayOut(t *testing.T) {
	inBothModes(t, "escrow", spentBudgetLeavesTheOwnerAWayOut)
}

func spentBudgetLeavesTheOwnerAWayOut(t *testing.T, c *policyFeeCase) {
	held := c.tx(t, 5000, 30_000, nil)
	held.Height = c.h - 1
	if !transactionsPool.PoolTxEscrow.AddTransaction(held, held.Hash) {
		t.Fatal("setup: not held")
	}
	for i := 0; i < 5; i++ {
		c.include(t, c.tx(t, common.MaxGasPrice, policyMaxGas, nil), c.h-1)
	}
	cancel := func(price int64) transactionsDefinition.Transaction {
		return c.tx(t, price, 0, func(tx *transactionsDefinition.Transaction) {
			tx.TxData.Recipient, tx.TxData.Amount = c.owner.addr, 0
			tx.TxData.OptData = transactionsDefinition.CancellationOptData(held.Hash)
			tx.GasUsage = tx.GasUsageEstimate()
		})
	}
	usual := cancel(10)
	if usual.GasUsage <= policyMaxGas {
		t.Fatal("setup: wallets declare more than the ordinary cap for a cancellation")
	}
	if fee, _ := usual.CalcFee(); fee > policyFreeCancelFee {
		t.Fatalf("the usual cancellation pays %d", fee)
	}
	if err := PolicyFeeRefusal(usual, c.h); err != nil {
		t.Fatalf("the owner cannot cancel: %v", err)
	}
	if n := c.kept(t, usual); n != 1 {
		t.Fatal("the producer leaves the cancellation out")
	}
	if err := PolicyFeeRefusal(cancel(10_000), c.h); err != nil {
		t.Fatalf("a dearer cancellation has a budget of its own: %v", err)
	}
	reg := c.tx(t, 10, 0, func(tx *transactionsDefinition.Transaction) {
		tx.TxData.Recipient, tx.TxData.Amount = common.KeyRegisterAddress, 0
		tx.TxData.Pubkey = enclosed(t, c.owner, c.owner.addr, true)
		tx.TxData.OptData = make([]byte, 700)
		tx.GasUsage = tx.GasUsageEstimate()
	})
	if reg.GasUsage <= policyMaxGas {
		t.Fatal("setup: a key registration needs more than the ordinary cap")
	}
	if err := PolicyFeeRefusal(reg, c.h); err != nil {
		t.Fatalf("the owner cannot register a key: %v", err)
	}
	// The frozen gas of the rule covers what today's wallets declare.
	for name, tx := range map[string]transactionsDefinition.Transaction{"cancellation": usual, "registration": reg} {
		if want := min(tx.GasUsageEstimate(), common.MaxGasUsage); policyDeclaredGas(&tx) < want {
			t.Fatalf("%s: wallets declare %d gas, the rule allows %d", name, want, policyDeclaredGas(&tx))
		}
	}
	if usual.GasUsage != usual.MinGasUsage()*10 {
		t.Fatalf("a cancellation declares %d at a minimum of %d", usual.GasUsage, usual.MinGasUsage())
	}
}

func TestPolicyAccountSendsNoDexOrder(t *testing.T) {
	order := func(tx *transactionsDefinition.Transaction) {
		tx.TxData.Recipient = common.GetDelegatedAccountAddress(512 + 3)
	}
	c := newPolicyFeeCase(t, "escrow")
	if err := PolicyFeeRefusal(c.tx(t, 1, 50_000, order), c.h); !errors.Is(err, ErrPolicyFee) {
		t.Fatalf("a DEX order: %v", err)
	}
	stake := func(tx *transactionsDefinition.Transaction) {
		tx.TxData.Recipient = common.GetDelegatedAccountAddress(1)
	}
	if err := PolicyFeeRefusal(c.tx(t, 10, 30_000, stake), c.h); err != nil {
		t.Fatalf("a stake: %v", err)
	}
}

// The hold fee of an account with very many signers does not fit the ordinary
// cap; what ApplyHoldFee declares for it must.
func TestPolicyGasCapLeavesRoomForTheHoldFee(t *testing.T) {
	c := newPolicyFeeCase(t, "plain")
	acc := account.GetAccount(c.owner.addr.ByteValue, 0)
	for _, signers := range []int{2, 3, 150, 255} {
		acc.MultiSignNumber = 2
		acc.MultiSignAddresses = make([][common.AddressLength]byte, signers)
		account.SetAccountForTest(acc)
		tx := c.tx(t, 10, 30_000, func(tx *transactionsDefinition.Transaction) {
			if err := transactionsDefinition.ApplyHoldFee(tx, transactionsDefinition.RequiredHoldFee(*tx, acc)); err != nil {
				t.Fatal(err)
			}
		})
		if err := PolicyFeeRefusal(tx, c.h); err != nil {
			t.Fatalf("%d signers, %d gas at %d: %v", signers, tx.GasUsage, tx.GasPrice, err)
		}
	}
}
