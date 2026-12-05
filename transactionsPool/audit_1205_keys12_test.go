package transactionsPool

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Audit 2026-12-05 KEYS-12: a recovery reveal is kept out of its blocks by
// better-paying traffic only if the pool lets it go. Eviction by price never
// takes a reveal while a priced transaction is left to evict, and the producer
// finds every pooled reveal, however low it pays.

func revealTx(marker byte, gasPrice int64) transactionsDefinition.Transaction {
	tx := pricedTx(marker, gasPrice)
	tx.TxData.Recipient = common.RecoveryRevealAddress
	return tx
}

func TestPoolNeverEvictsRevealForPrice(t *testing.T) {
	p := NewTransactionPool(3, 0)
	reveal := revealTx(0x01, 1)
	p.AddTransaction(reveal, common.Hash{})
	for i, price := range []int64{5, 6, 7, 8} {
		p.AddTransaction(pricedTx(byte(0x10+i), price), common.Hash{})
	}
	if !p.TransactionExists(reveal.Hash.GetBytes()) {
		t.Fatal("a full pool evicted the recovery reveal for better-paying transfers")
	}
	if p.NumberOfTransactions() != 3 || p.TransactionExists(pricedTx(0x10, 5).Hash.GetBytes()) {
		t.Fatal("the cheapest transfer was not the one evicted")
	}
	// Full of transfers: a reveal is admitted, a transfer at its price is not.
	if !p.AdmitsReveal() {
		t.Fatal("a pool full of priced transfers refuses a reveal")
	}
	if p.AdmitsPriority(1) {
		t.Fatal("a transfer at gas price 1 is admitted to a full pool")
	}
	second := revealTx(0x02, 1)
	if _, evicted := p.AddTransactionEvicting(second, common.Hash{}); evicted == nil || evicted[0] == 0x02 || evicted[0] == 0x01 {
		t.Fatal("a reveal entering a full pool did not evict a transfer")
	}
	// A pool of reveals only: a transfer does not displace one.
	q := NewTransactionPool(1, 0)
	q.AddTransaction(revealTx(0x03, 1), common.Hash{})
	if _, evicted := q.AddTransactionEvicting(pricedTx(0x20, 100), common.Hash{}); evicted == nil || evicted[0] != 0x20 {
		t.Fatal("a transfer displaced a reveal")
	}
	if q.AdmitsReveal() {
		t.Fatal("a pool full of reveals admits another one")
	}
}

func TestPeekRecoveryRevealsBeyondTheBestPaying(t *testing.T) {
	p := NewTransactionPool(100, 0)
	for i := 0; i < 10; i++ {
		p.AddTransaction(pricedTx(byte(0x10+i), 100), common.Hash{})
	}
	reveal := revealTx(0x01, 1)
	p.AddTransaction(reveal, common.Hash{})
	for _, tx := range p.PeekTransactions(10, 0) {
		if tx.Hash == reveal.Hash {
			t.Fatal("setup: the reveal is among the best-paying")
		}
	}
	got := p.PeekRecoveryReveals()
	if len(got) != 1 || got[0].Hash != reveal.Hash {
		t.Fatalf("PeekRecoveryReveals returned %d transactions, want the pooled reveal", len(got))
	}
}
