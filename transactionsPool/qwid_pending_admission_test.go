package transactionsPool

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// TestPendingSpendTracksAddAndRemove verifies the per-sender pending-spend
// accounting that admission uses: it grows by fee+amount on add and shrinks on
// remove (DDoS incident 2026-09-08).
func TestPendingSpendTracksAddAndRemove(t *testing.T) {
	pool := NewTransactionPool(common.MaxTransactionInPool, 0)
	sAddr := common.EmptyAddress()
	sender := sAddr.GetBytes()

	// specTx(m, 5): GasPrice 5 * GasUsage 1 = fee 5, Amount 1 => cost 6.
	const cost = int64(6)
	if got := pool.PendingSpend(sender); got != 0 {
		t.Fatalf("initial PendingSpend = %d, want 0", got)
	}
	tx1 := specTx(1, 5)
	tx2 := specTx(2, 5)
	pool.AddTransaction(tx1, tx1.Hash)
	pool.AddTransaction(tx2, tx2.Hash)
	if got := pool.PendingSpend(sender); got != 2*cost {
		t.Fatalf("after two adds PendingSpend = %d, want %d", got, 2*cost)
	}
	pool.RemoveTransactionByHash(tx1.Hash.GetBytes())
	if got := pool.PendingSpend(sender); got != cost {
		t.Fatalf("after one remove PendingSpend = %d, want %d", got, cost)
	}
	pool.RemoveTransactionByHash(tx2.Hash.GetBytes())
	if got := pool.PendingSpend(sender); got != 0 {
		t.Fatalf("after removing all PendingSpend = %d, want 0", got)
	}
}

// TestCumulativeAdmissionCapsUnderfundedSender reproduces the incident: a sender
// with a small balance floods many individually-affordable transactions. The
// cumulative gate (pending+cost <= balance) — the exact check the admission path
// applies — must admit only as many as the balance covers, not all of them.
func TestCumulativeAdmissionCapsUnderfundedSender(t *testing.T) {
	pool := NewTransactionPool(common.MaxTransactionInPool, 0)
	sAddr := common.EmptyAddress()
	sender := sAddr.GetBytes()

	const cost = int64(6)     // fee 5 + amount 1
	const balance = int64(11) // like the 11 QWD account in the incident

	admitted := 0
	for i := 0; i < 50; i++ {
		tx := specTx(byte(100+i), 5)
		if pool.PendingSpend(sender)+cost > balance {
			continue // admission would reject
		}
		if pool.AddTransaction(tx, tx.Hash) {
			admitted++
		}
	}
	// balance 11, cost 6: only the first fits (6<=11); the second would be 12>11.
	if admitted != 1 {
		t.Fatalf("admitted %d transactions from an 11-balance sender, want 1 (flood must be capped)", admitted)
	}
	if got := pool.PendingSpend(sender); got != cost {
		t.Fatalf("PendingSpend = %d, want %d", got, cost)
	}
}

// TestClearDropsAllPendingAndAccounting verifies the scheme-change pool flush:
// Clear removes every pending transaction and zeroes the per-sender accounting,
// so no transaction verified under the previous scheme can still be included
// (incident 2026-09-08).
func TestClearDropsAllPendingAndAccounting(t *testing.T) {
	pool := NewTransactionPool(common.MaxTransactionInPool, 0)
	sAddr := common.EmptyAddress()
	sender := sAddr.GetBytes()

	for i := 0; i < 5; i++ {
		tx := specTx(byte(i+1), 5)
		pool.AddTransaction(tx, tx.Hash)
	}
	if got := pool.PendingSpend(sender); got == 0 {
		t.Fatal("precondition: expected non-zero pending spend before Clear")
	}

	n := pool.Clear()
	if n != 5 {
		t.Fatalf("Clear returned %d, want 5", n)
	}
	if got := pool.PendingSpend(sender); got != 0 {
		t.Fatalf("after Clear PendingSpend = %d, want 0", got)
	}
	if got := len(pool.PeekTransactions(100, 0)); got != 0 {
		t.Fatalf("after Clear pool still returns %d transactions, want 0", got)
	}
}

// releaseTx is specTx(marker, 5) turned into an unstake of amount (negative)
// from delegated account 1.
func releaseTx(marker byte, amount int64) transactionsDefinition.Transaction {
	tx := specTx(marker, 5)
	tx.TxData.Recipient = common.GetDelegatedAccountAddress(1)
	tx.TxData.Amount = amount
	_ = tx.CalcHashAndSet()
	return tx
}

// Stage 2C (spec section 2): a pooled unstake or reward withdrawal may never
// apply (pacing, rewards spent meanwhile), so it is no credit for the
// sender's other pooled transactions. It counts as no spend once what it
// releases covers its fee, and as the uncovered rest of its fee otherwise -
// never as a negative reservation.
func TestPendingSpendCountsNoCreditForReleases(t *testing.T) {
	pool := NewTransactionPool(common.MaxTransactionInPool, 0)
	sAddr := common.EmptyAddress()
	sender := sAddr.GetBytes()

	spend := specTx(1, 5) // fee 5 + amount 1
	big := releaseTx(2, -1000)
	small := releaseTx(3, -2) // releases less than its fee 5
	// Another position: the main pool holds one own operation per staking
	// position (fix plan 01 C2).
	small.TxData.Recipient = common.GetDelegatedAccountAddress(2)
	_ = small.CalcHashAndSet()
	for _, tx := range []transactionsDefinition.Transaction{spend, big, small} {
		pool.AddTransaction(tx, tx.Hash)
	}
	if got := pool.PendingSpend(sender); got != 6+3 {
		t.Fatalf("PendingSpend = %d, want %d: a pooled release counted as a credit", got, 6+3)
	}
	if got, ok := TxSpend(big); !ok || got != 0 {
		t.Fatalf("TxSpend(unstake of 1000) = %d, %v; want 0, true", got, ok)
	}
	pool.RemoveTransactionByHash(big.Hash.GetBytes())
	pool.RemoveTransactionByHash(small.Hash.GetBytes())
	if got := pool.PendingSpend(sender); got != 6 {
		t.Fatalf("after removing the releases PendingSpend = %d, want 6", got)
	}
}
