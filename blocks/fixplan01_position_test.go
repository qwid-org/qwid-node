package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Fix plan 01 C2 (review F3): the main pool holds one transaction per
// staking position, and every way out of the pool frees the position -
// inclusion, a drop, and the flush of a scheme change, which resets the
// pool's maps without the per-entry bookkeeping.
func TestStakePositionSlotFreedOnEveryExit(t *testing.T) {
	logger.InitLogger()
	saved := transactionsPool.PoolsTx
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
	t.Cleanup(func() { transactionsPool.PoolsTx = saved })
	pool := transactionsPool.PoolsTx

	sender := common.Address{ByteValue: [common.AddressLength]byte{0x5A, 0x01}}
	op := func(recipient common.Address, amount, nonce int64) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: nonce},
			TxData:  transactionsDefinition.TxData{Recipient: recipient, Amount: amount},
			Height:  common.GetHeight(), GasPrice: 1,
		}
		tx.GasUsage = tx.MinGasUsage()
		if err := tx.CalcHashAndSet(); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	position, reward := common.GetDelegatedAccountAddress(3), common.GetDelegatedAccountAddress(259)
	first, second := op(position, -1, 1), op(position, -2, 2)
	withdrawal, withdrawal2 := op(reward, -1, 3), op(reward, -2, 4)

	take := func(what string, tx transactionsDefinition.Transaction, want bool) {
		t.Helper()
		if got := pool.AddTransaction(tx, tx.Hash); got != want {
			t.Fatalf("%s: pool took it %v, want %v", what, got, want)
		}
	}
	take("first own unstake", first, true)
	take("second own unstake on the position", second, false)
	take("first withdrawal", withdrawal, true)
	take("second withdrawal from the reward account", withdrawal2, false)
	take("an unstake on another position", op(common.GetDelegatedAccountAddress(4), -1, 5), true)

	pool.RemoveTransactionByHash(first.Hash.GetBytes()) // included
	take("the next unstake after inclusion", second, true)
	pool.DropTransactionByHash(withdrawal.Hash.GetBytes()) // evicted by the filter
	take("the next withdrawal after a drop", withdrawal2, true)

	// A spare replacement flushes the pool (ProcessBlockEncryption ->
	// PoolsTx.Clear).
	const next = "ML-DSA-44"
	if common.SigName2() == next {
		t.Skipf("the test network already runs %s", next)
	}
	encryptionHistory(t)
	primary, spare := liveCfg(t)
	_ = ProcessBlockEncryption(blockWithEnc(11, primary, schemeCfg(t, next, true)), blockWithEnc(10, primary, spare)) // no active wallet: its adoption may fail
	if pool.HasTransaction(second.Hash.GetBytes()) {
		t.Fatal("setup: the scheme change did not flush the pool")
	}
	if pool.HasStakePosition(sender, 3) || pool.HasStakePosition(sender, 259) {
		t.Fatal("review F3: the flushed pool still holds the staking positions")
	}
	take("an unstake after the flush", op(position, -3, 6), true)
	take("a withdrawal after the flush", op(reward, -3, 7), true)
}

// POOL-1/POOL-2 (final review): every node, not only a producer, drops after
// a block the pooled entries no later block can include for their age
// (afterBlockPoolCleanup, the producer filter's rule), releasing their D0
// bodies. A staking position held by such an entry is freed and the next
// operation is taken; an entry inside the window, or stamped above the next
// height, stays.
func TestAgedPoolEntryLeavesOnEveryNode(t *testing.T) {
	logger.InitLogger()
	withBalanceTestDB(t)
	saved, savedHeight := transactionsPool.PoolsTx, common.GetHeight()
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
	t.Cleanup(func() { transactionsPool.PoolsTx = saved; common.SetHeight(savedHeight) })
	pool := transactionsPool.PoolsTx
	applied := int64(20_000)
	common.SetHeight(applied)
	next := applied + 1

	sender := common.Address{ByteValue: [common.AddressLength]byte{0x5A, 0x02}}
	op := func(recipient common.Address, amount, nonce, height int64) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: nonce},
			TxData:  transactionsDefinition.TxData{Recipient: recipient, Amount: amount},
			Height:  height, GasPrice: 1,
		}
		tx.GasUsage = tx.MinGasUsage()
		if err := tx.CalcHashAndSet(); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	position := common.GetDelegatedAccountAddress(3)
	other := common.Address{ByteValue: [common.AddressLength]byte{0x42}}
	aged := op(position, -1, 1, next-common.MaxTransactionAgeBlocks-1)
	nextOp := op(position, -2, 2, applied)
	edge := op(other, 5, 3, next-common.MaxTransactionAgeBlocks)
	ahead := op(other, 5, 4, next+1)
	for _, tx := range []transactionsDefinition.Transaction{aged, edge, ahead} {
		if !pool.AddTransaction(tx, tx.Hash) {
			t.Fatalf("setup: the pool did not take %s", tx.Hash.GetHex())
		}
	}
	if err := aged.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	if pool.AddTransaction(nextOp, nextOp.Hash) {
		t.Fatal("setup: the position held by the aged unstake took a second operation")
	}

	afterBlockPoolCleanup(applied)

	if pool.HasTransaction(aged.Hash.GetBytes()) || pool.HasStakePosition(sender, 3) {
		t.Fatal("POOL-2: an entry no block can include any more still holds its staking position after the block")
	}
	if transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], aged.Hash.GetBytes()) {
		t.Error("POOL-1: the aged entry's D0 body was not released")
	}
	if !pool.AddTransaction(nextOp, nextOp.Hash) {
		t.Error("POOL-2: the next operation on the freed position was not taken")
	}
	if !pool.HasTransaction(edge.Hash.GetBytes()) || !pool.HasTransaction(ahead.Hash.GetBytes()) {
		t.Error("an entry inside the window, or stamped above the next height, left the pool")
	}
}
