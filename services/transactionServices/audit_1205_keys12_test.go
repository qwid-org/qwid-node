package transactionServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Audit 2026-12-05 KEYS-12: the full-pool guard lets a recovery reveal in
// while a priced entry is left to evict; a transfer at the same price stays
// out.
func TestFullPoolGuardAdmitsReveal(t *testing.T) {
	saved := transactionsPool.PoolsTx
	t.Cleanup(func() { transactionsPool.PoolsTx = saved })
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(1, 0)
	mk := func(marker byte, recipient common.Address) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{GasPrice: 1, TxData: transactionsDefinition.TxData{Recipient: recipient}}
		b := make([]byte, common.HashLength)
		b[0] = marker
		tx.Hash.Set(b)
		return tx
	}
	rich := mk(1, common.Address{})
	rich.GasPrice = 100
	transactionsPool.PoolsTx.AddTransaction(rich, common.Hash{})

	if poolAdmits(mk(2, common.Address{})) {
		t.Fatal("a full pool admitted a transfer that does not outbid its cheapest entry")
	}
	if !poolAdmits(mk(3, common.RecoveryRevealAddress)) {
		t.Fatal("a full pool of priced transfers kept a recovery reveal out")
	}
}
