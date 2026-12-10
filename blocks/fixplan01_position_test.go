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
