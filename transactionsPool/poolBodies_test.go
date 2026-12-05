package transactionsPool

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
)

// Audit 2026-12-04, new issue 1 (D0 leak): a main-pool entry that leaves the
// pool without being included - evicted, aged out, cancelled, dropped as
// unbuildable, flushed on a scheme change - left its D0 body behind for good.
// The pool now records every such hash, and SweepReleasedBodies deletes the
// D0 record unless something still needs it.

func d0Key(h []byte) []byte {
	return append(append([]byte{}, common.TransactionPoolHashesDBPrefix[:]...), h...)
}

func putD0(t *testing.T, h []byte) {
	t.Helper()
	if err := database.MainDB.Put(d0Key(h), []byte{1}); err != nil {
		t.Fatal(err)
	}
}

func hasD0(h []byte) bool {
	ok, err := database.MainDB.IsKey(d0Key(h))
	return err == nil && ok
}

func withBodiesDB(t *testing.T) {
	t.Helper()
	logger.InitLogger()
	t.Cleanup(withInMemoryDB(t))
	savedE, savedM := PoolTxEscrow, PoolTxMultiSign
	PoolTxEscrow = NewTransactionPool(common.MaxTransactionInPool, 1)
	PoolTxMultiSign = NewTransactionPool(common.MaxTransactionInPool, 2)
	t.Cleanup(func() { PoolTxEscrow, PoolTxMultiSign = savedE, savedM })
}

// addStored puts tx in p and its body in D0, as admission does.
func addStored(t *testing.T, p *TransactionPool, marker byte, price int64) []byte {
	t.Helper()
	tx := pricedTx(marker, price)
	if !p.AddTransaction(tx, common.Hash{}) {
		t.Fatalf("tx %d not added", marker)
	}
	putD0(t, tx.Hash.GetBytes())
	return tx.Hash.GetBytes()
}

func TestEvictedEntryReportsItsHashAndItsBodyIsSwept(t *testing.T) {
	withBodiesDB(t)
	p := NewTransactionPool(2, 0)
	cheap := addStored(t, p, 1, 1)
	mid := addStored(t, p, 2, 5)
	rich := pricedTx(3, 9)
	ok, evicted := p.AddTransactionEvicting(rich, common.Hash{})
	if !ok {
		t.Fatal("a better-paying transaction was refused by a full pool")
	}
	if string(evicted) != string(cheap) {
		t.Fatalf("evicted %x, want the cheapest %x", evicted, cheap)
	}
	putD0(t, rich.Hash.GetBytes())
	if n := p.SweepReleasedBodies(); n != 1 {
		t.Fatalf("swept %d bodies, want 1", n)
	}
	if hasD0(cheap) {
		t.Error("the evicted transaction's D0 body was kept")
	}
	if !hasD0(mid) || !hasD0(rich.Hash.GetBytes()) {
		t.Error("the sweep deleted the body of a pooled transaction")
	}
}

func TestSelfEvictionIsReported(t *testing.T) {
	withBodiesDB(t)
	p := NewTransactionPool(1, 0)
	addStored(t, p, 1, 5)
	poor := pricedTx(2, 1)
	ok, evicted := p.AddTransactionEvicting(poor, common.Hash{})
	if !ok || string(evicted) != string(poor.Hash.GetBytes()) {
		t.Fatalf("self-eviction reported as ok=%v evicted=%x", ok, evicted)
	}
	if p.TransactionExists(poor.Hash.GetBytes()) {
		t.Fatal("the self-evicted transaction is in the pool")
	}
}

func TestDroppedTransactionBodyIsSwept(t *testing.T) {
	withBodiesDB(t)
	p := NewTransactionPool(10, 0)
	h := addStored(t, p, 1, 5)
	kept := addStored(t, p, 2, 5)
	p.DropTransactionByHash(h)
	if p.TransactionExists(h) {
		t.Fatal("dropped transaction still pooled")
	}
	p.SweepReleasedBodies()
	if hasD0(h) {
		t.Error("the dropped transaction's D0 body was kept")
	}
	if !hasD0(kept) {
		t.Error("the sweep deleted a pooled transaction's body")
	}
}

// RemoveTransactionByHash is the inclusion path: it must not release.
func TestRemovedTransactionBodyIsNotSwept(t *testing.T) {
	withBodiesDB(t)
	p := NewTransactionPool(10, 0)
	h := addStored(t, p, 1, 5)
	p.RemoveTransactionByHash(h)
	p.SweepReleasedBodies()
	if !hasD0(h) {
		t.Error("RemoveTransactionByHash released a body")
	}
}

func TestClearedPoolBodiesAreSwept(t *testing.T) {
	withBodiesDB(t)
	p := NewTransactionPool(10, 0)
	a, b := addStored(t, p, 1, 5), addStored(t, p, 2, 6)
	p.Clear()
	p.SweepReleasedBodies()
	if hasD0(a) || hasD0(b) {
		t.Error("bodies flushed by Clear were kept")
	}
}

// Never delete a body a stored block references: the inclusion mark (IX) or
// the confirmed copy (TT) keeps it.
func TestSweepKeepsBodiesOfIncludedTransactions(t *testing.T) {
	withBodiesDB(t)
	p := NewTransactionPool(10, 0)
	inc := addStored(t, p, 1, 5)
	conf := addStored(t, p, 2, 5)
	MarkTxIncluded(inc, 7)
	if err := database.MainDB.Put(append(append([]byte{}, common.TransactionDBPrefix[:]...), conf...), []byte{1}); err != nil {
		t.Fatal(err)
	}
	p.DropTransactionByHash(inc)
	p.DropTransactionByHash(conf)
	if n := p.SweepReleasedBodies(); n != 0 {
		t.Fatalf("swept %d bodies of included transactions", n)
	}
	if !hasD0(inc) || !hasD0(conf) {
		t.Error("the sweep deleted the body of an included transaction")
	}
}

// A transaction re-admitted after its release keeps its body, and so does one
// the escrow or multisig pool holds.
func TestSweepKeepsBodiesStillPooled(t *testing.T) {
	withBodiesDB(t)
	p := NewTransactionPool(10, 0)
	h := addStored(t, p, 1, 5)
	held := addStored(t, p, 2, 5)
	p.DropTransactionByHash(h)
	p.DropTransactionByHash(held)
	p.AddTransaction(pricedTx(1, 5), common.Hash{})
	PoolTxEscrow.AddTransaction(pricedTx(2, 5), common.Hash{})
	if n := p.SweepReleasedBodies(); n != 0 {
		t.Fatalf("swept %d bodies still pooled", n)
	}
	if !hasD0(h) || !hasD0(held) {
		t.Error("the sweep deleted the body of a pooled transaction")
	}
}

// Releases are recorded by the main pool only: the escrow and multisig pools
// hold chain state (F-POOL-02) and their bodies live under TT.
func TestHeldPoolsReleaseNothing(t *testing.T) {
	withBodiesDB(t)
	e := NewTransactionPool(10, 1)
	tx := pricedTx(1, 5)
	e.AddTransaction(tx, common.Hash{})
	putD0(t, tx.Hash.GetBytes())
	e.DropTransactionByHash(tx.Hash.GetBytes())
	e.SweepReleasedBodies()
	if !hasD0(tx.Hash.GetBytes()) {
		t.Error("a held pool released a body")
	}
}

// NP-H9: the full-pool test the admission guard uses. A full pool admits a
// candidate only if it outbids the cheapest entry.
func TestAdmitsPriorityBoundary(t *testing.T) {
	p := NewTransactionPool(2, 0)
	p.AddTransaction(pricedTx(1, 3), common.Hash{})
	if p.IsFull() {
		t.Fatal("a pool below its capacity reports full")
	}
	if !p.AdmitsPriority(1) {
		t.Fatal("a pool with room refuses a cheap transaction")
	}
	p.AddTransaction(pricedTx(2, 5), common.Hash{})
	if !p.IsFull() {
		t.Fatal("a pool at its capacity does not report full")
	}
	if p.AdmitsPriority(3) {
		t.Error("a full pool admits a transaction that only ties its cheapest entry")
	}
	if !p.AdmitsPriority(4) {
		t.Error("a full pool refuses a transaction that outbids its cheapest entry")
	}
	if NewTransactionPool(0, 0).AdmitsPriority(100) {
		t.Error("a zero-capacity pool admits")
	}
}
