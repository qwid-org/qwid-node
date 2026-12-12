package transactionsPool

import (
	"math"
	"math/rand"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/stretchr/testify/require"
)

// REV5-10, REV5-11: Due and the multisig key index answer what a scan of
// the whole queue answers, through adds, removals, the refusal of a full
// pool, Clear and a reload into a fresh pool.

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

// scanDue is what Due must answer: in queue order, every entry whose look
// was not deferred and whose first look (escrow: its key, multisig: at
// once) is at or below height, and every deferred one due by its deferral.
func scanDue(tp *TransactionPool, deferred map[common.Hash]int64, height int64) []transactionsDefinition.Transaction {
	txs := []transactionsDefinition.Transaction{}
	for _, e := range tp.PeekEntries(math.MaxInt32) {
		at, ok := deferred[e.Transaction.Hash]
		switch {
		case ok:
		case tp.typePool == 1:
			at = e.Priority
		default:
			at = math.MinInt64
		}
		if at <= height {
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
	for _, typePool := range []uint8{1, 2} {
		refused := 0
		for seed := int64(1); seed <= 40; seed++ {
			rng := rand.New(rand.NewSource(seed))
			pool := NewTransactionPool(capacity, typePool)
			// Multisig keys collide on purpose: a few keys, many entries.
			keys := []common.Hash{{1}, {2}, {3}, {4, 9}}
			deferred := map[common.Hash]int64{}
			keyOf := map[common.Hash]common.Hash{}
			pooled := func() []transactionsDefinition.Transaction { return scanDue(pool, nil, math.MaxInt64) }
			add := func(p *TransactionPool, tx transactionsDefinition.Transaction) bool {
				if typePool == 1 {
					return p.AddTransaction(tx, tx.Hash)
				}
				return p.AddTransaction(tx, keyOf[tx.Hash])
			}
			for op := 0; op < 400; op++ {
				all := pooled()
				switch r := rng.Intn(20); {
				case r < 8:
					tx := heldIndexTx(rng, seed*10_000+int64(op))
					keyOf[tx.Hash] = keys[rng.Intn(len(keys))]
					full := pool.NumberOfTransactions() == capacity
					require.Equal(t, !full, add(pool, tx))
					if full {
						refused++
					}
				case r < 12 && len(all) > 0:
					tx := all[rng.Intn(len(all))]
					pool.RemoveTransactionByHash(tx.Hash.GetBytes())
					delete(deferred, tx.Hash)
				case r < 17 && len(all) > 0:
					tx := all[rng.Intn(len(all))]
					at := 95 + rng.Int63n(40)
					if rng.Intn(4) == 0 {
						at = math.MaxInt64
					}
					pool.Defer(tx.Hash.GetBytes(), at)
					if old, ok := deferred[tx.Hash]; !ok || old != math.MaxInt64 {
						deferred[tx.Hash] = at // never stays never
					}
				case r == 17:
					// A reload: a fresh pool takes every entry again, its
					// looks reset.
					fresh := NewTransactionPool(capacity, typePool)
					rng.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
					for _, tx := range all {
						require.True(t, add(fresh, tx))
					}
					pool, deferred = fresh, map[common.Hash]int64{}
				case r == 18 && rng.Intn(4) == 0:
					pool.Clear()
					deferred = map[common.Hash]int64{}
				}
				for _, h := range []int64{math.MinInt64, 99, 100, 105, 110, 119, 125, math.MaxInt64 - 1} {
					require.Equal(t, scanDue(pool, deferred, h), pool.Due(h), "seed %d op %d: due at %d", seed, op, h)
				}
				if typePool == 2 {
					for _, k := range append(keys, common.Hash{5}) {
						key := common.GetInt64FromByte(k.GetBytes())
						for _, n := range []int{common.MaxTransactionInPool, pool.NumberOfTransactions(), 7, 0} {
							require.Equal(t, scanByKey(pool, n, key), pool.PeekTransactions(n, key), "seed %d op %d: key %x, n %d", seed, op, k[:2], n)
						}
					}
				}
			}
		}
		require.NotZero(t, refused, "the cases never filled pool type %d", typePool)
	}
}
