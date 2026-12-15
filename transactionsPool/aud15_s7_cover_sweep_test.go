package transactionsPool

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// S7: the cover sweep judges at most limit entries a call and goes round
// the pool - every entry pooled when a round starts is judged within
// ceil(n/limit) calls, whatever the map's order.
func TestCoverSweepIsBoundedAndGoesRound(t *testing.T) {
	tp := NewTransactionPool(100, 0)
	const n, limit = 25, 10
	for i := 0; i < n; i++ {
		tx := transactionsDefinition.Transaction{Height: 1, GasPrice: 1, GasUsage: 1}
		tx.TxParam.Nonce = int64(i + 1)
		tx.TxParam.Sender.ByteValue[0] = byte(i + 1)
		tx.Hash = common.Hash{byte(i + 1), 0xaa}
		if !tp.AddTransaction(tx, tx.Hash) {
			t.Fatalf("setup: transaction %d not pooled", i)
		}
	}
	seen := map[common.Hash]int{}
	for call := 1; call <= 3; call++ {
		judged := 0
		tp.PruneUncovered(func(tx transactionsDefinition.Transaction) bool {
			judged++
			seen[tx.Hash]++
			return false
		}, limit)
		if judged > limit {
			t.Fatalf("call %d judged %d entries, limit %d", call, judged, limit)
		}
	}
	if len(seen) != n {
		t.Fatalf("three calls of %d judged %d of %d entries", limit, len(seen), n)
	}
	for h, c := range seen {
		if c != 1 {
			t.Fatalf("%x judged %d times in one round", h[:2], c)
		}
	}
	// The next round starts over, and what it names leaves the pool.
	dropped := tp.PruneUncovered(func(tx transactionsDefinition.Transaction) bool { return tx.Hash[0]%2 == 0 }, 100)
	if dropped != n/2 || tp.NumberOfTransactions() != n-n/2 {
		t.Fatalf("dropped %d, %d left; want %d and %d", dropped, tp.NumberOfTransactions(), n/2, n-n/2)
	}
}
