package transactionsPool

import "testing"

// Task 5 fix round 1, minor 1: inside a batch of block applications (a sync
// batch, a kept-suffix re-application) the per-block sweep waits, so a later
// block of the batch still finds a body an earlier pool exit released; the
// batch's end sweeps.
func TestSweepWaitsForTheEndOfABlockBatch(t *testing.T) {
	withBodiesDB(t)
	saved := PoolsTx
	PoolsTx = NewTransactionPool(10, 0)
	t.Cleanup(func() { PoolsTx = saved })
	h := addStored(t, PoolsTx, 1, 5)
	PoolsTx.DropTransactionByHash(h)

	end := BeginBlockBatch()
	if n := SweepAfterBlock(); n != 0 || !hasD0(h) {
		t.Fatalf("a sweep inside a batch deleted %d body(ies)", n)
	}
	inner := BeginBlockBatch() // nested: only the outermost end sweeps
	inner()
	if !hasD0(h) {
		t.Fatal("a nested batch end swept")
	}
	end()
	if hasD0(h) {
		t.Fatal("the end of the batch did not sweep")
	}
	PoolsTx.DropTransactionByHash(addStored(t, PoolsTx, 2, 5))
	if n := SweepAfterBlock(); n != 1 {
		t.Fatalf("a sweep outside a batch deleted %d body(ies), want 1", n)
	}
}
