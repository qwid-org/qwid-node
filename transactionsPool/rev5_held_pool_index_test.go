package transactionsPool

import (
	"math/rand"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/stretchr/testify/require"
)

// REV5-11: the multisig key index answers what a scan of the queue answers,
// through adds, removals, the refusal of a full pool, Clear and a reload.

// scanByKey is PeekTransactions' multisig branch before the index: the
// entries under key among the first n places of the queue, in queue order.
func scanByKey(tp *TransactionPool, n int, key int64) []transactionsDefinition.Transaction {
	txs := []transactionsDefinition.Transaction{}
	for _, e := range tp.PeekEntries(n) {
		if e.Priority == key {
			txs = append(txs, e.Transaction)
		}
	}
	return txs
}

func heldIndexTx(rng *rand.Rand, nonce int64) transactionsDefinition.Transaction {
	sig, _ := common.GetSignatureFromBytes(make([]byte, common.SignatureLength()+1), common.EmptyAddress())
	tx := transactionsDefinition.Transaction{
		TxParam:  transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: common.EmptyAddress(), SendingTime: nonce, Nonce: nonce},
		TxData:   transactionsDefinition.TxData{Recipient: common.EmptyAddress(), Amount: 1, EscrowTransactionsDelay: rng.Int63n(3)},
		Height:   100 + rng.Int63n(20),
		GasPrice: 1, GasUsage: 1, Signature: sig,
	}
	if err := tx.CalcHashAndSet(); err != nil {
		panic(err)
	}
	return tx
}

func TestHeldPoolIndexMatchesQueueScan(t *testing.T) {
	const capacity = 24
	refused := 0
	for seed := int64(1); seed <= 40; seed++ {
		rng := rand.New(rand.NewSource(seed))
		pool := NewTransactionPool(capacity, 2)
		// Multisig keys collide on purpose: a few keys, many entries.
		keys := []common.Hash{{1}, {2}, {3}, {4, 9}}
		keyOf := map[common.Hash]common.Hash{}
		pooled := func() []transactionsDefinition.Transaction {
			var txs []transactionsDefinition.Transaction
			for _, e := range pool.PeekEntries(capacity) {
				txs = append(txs, e.Transaction)
			}
			return txs
		}
		for op := 0; op < 400; op++ {
			all := pooled()
			switch r := rng.Intn(10); {
			case r < 5:
				tx := heldIndexTx(rng, seed*10_000+int64(op))
				keyOf[tx.Hash] = keys[rng.Intn(len(keys))]
				full := pool.NumberOfTransactions() == capacity
				require.Equal(t, !full, pool.AddTransaction(tx, keyOf[tx.Hash]))
				if full {
					refused++
				}
			case r < 8 && len(all) > 0:
				tx := all[rng.Intn(len(all))]
				pool.RemoveTransactionByHash(tx.Hash.GetBytes())
			case r == 8:
				// A reload: a fresh pool takes every entry again.
				fresh := NewTransactionPool(capacity, 2)
				rng.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
				for _, tx := range all {
					require.True(t, fresh.AddTransaction(tx, keyOf[tx.Hash]))
				}
				pool = fresh
			case r == 9 && rng.Intn(3) == 0:
				pool.Clear()
			}
			for _, k := range append(keys, common.Hash{5}) {
				key := common.GetInt64FromByte(k.GetBytes())
				for _, n := range []int{common.MaxTransactionInPool, pool.NumberOfTransactions(), 7, 0} {
					require.Equal(t, scanByKey(pool, n, key), pool.PeekTransactions(n, key), "seed %d op %d: key %x, n %d", seed, op, k[:2], n)
				}
			}
		}
	}
	require.NotZero(t, refused, "the cases never filled the multisig pool")
}
