package nonceServices

import (
	"encoding/binary"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Audit 2026-12-05 KEYS-12: the producer reads the pool's best-paying
// MaxTransactionsPerBlock transactions; a recovery reveal at gas price 1 under
// a full block of better-paying ones must still reach the candidate, where it
// is placed first (blocks.AssembleCandidate).
func TestPoolCandidatesIncludeRevealsBeyondThePeek(t *testing.T) {
	saved := transactionsPool.RevealBindHeightOf
	t.Cleanup(func() { transactionsPool.RevealBindHeightOf = saved })
	transactionsPool.RevealBindHeightOf = func(transactionsDefinition.Transaction, int64) (int64, error) { return 1, nil }
	p := transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
	mk := func(i int, price int64, recipient common.Address) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{GasPrice: price, TxData: transactionsDefinition.TxData{Recipient: recipient}}
		b := make([]byte, common.HashLength)
		binary.BigEndian.PutUint32(b, uint32(i))
		tx.Hash.Set(b)
		return tx
	}
	for i := 1; i <= int(common.MaxTransactionsPerBlock); i++ {
		p.AddTransaction(mk(i, 100, common.Address{}), common.Hash{})
	}
	reveal := mk(0, 1, common.RecoveryRevealAddress)
	p.AddTransaction(reveal, common.Hash{})

	got := poolCandidates(p, int(common.MaxTransactionsPerBlock))
	found := 0
	for _, tx := range got {
		if tx.Hash == reveal.Hash {
			found++
		}
	}
	if found != 1 {
		t.Fatalf("the pooled reveal appears %d times among the producer's candidates, want once", found)
	}
	if len(got) != int(common.MaxTransactionsPerBlock)+1 {
		t.Fatalf("got %d candidates, want the best-paying %d and the reveal", len(got), common.MaxTransactionsPerBlock)
	}
}

func TestProducerRefillsAfterConfirmedEntriesLeavePool(t *testing.T) {
	chain := withOwnNonceChain(t)
	defer account.TakeWriterForTest()()
	account.SetAccountForTest(account.Account{Address: chain.operator.ByteValue, Balance: 1_000_000_000})
	old := transactionsPool.PoolsTx
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(4, 0)
	t.Cleanup(func() { transactionsPool.PoolsTx = old })
	h := common.GetHeight()
	transfer := transactionsDefinition.Transaction{TxParam: transactionsDefinition.TxParam{Sender: chain.operator}, TxData: transactionsDefinition.TxData{Recipient: chain.operator, Amount: 1}, Height: h, GasUsage: 100000, GasPrice: 1}
	transfer.Hash[0] = 1
	confirmed := transfer
	confirmed.Hash[0] = 2
	confirmed.GasPrice = 2
	for _, tx := range []transactionsDefinition.Transaction{confirmed, transfer} {
		if !transactionsPool.PoolsTx.AddTransaction(tx, tx.Hash) {
			t.Fatal("could not pool transfer")
		}
	}
	transactionsPool.MarkTxIncluded(confirmed.Hash.GetBytes(), h)
	selected, err := producerTransactions(h+1, 1)
	if err != nil || len(selected) != 1 || selected[0].Hash != transfer.Hash {
		t.Fatalf("expected remaining transfer after refill, got %d: %v", len(selected), err)
	}
}
