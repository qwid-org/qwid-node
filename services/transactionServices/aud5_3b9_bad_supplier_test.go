package transactionServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/transactionsPool"
)

// AUD5-3B-9 (design section 5 item 10): once block application dropped a
// provisional body for its signature, a further copy of the hash from the
// same source IP that does not verify is not stored; the handler puts the
// expectation back, so another source's copy is still taken, and charges
// nobody.
func TestBxRefusalOfBadSupplierRearms(t *testing.T) {
	c, charges := wiredPool(t)
	t.Cleanup(ClearExpectedTxBodies)
	genuine := transfer(t, c, 61)
	h := genuine.Hash.GetBytes()
	deliverExpected(t, badCopy(genuine))
	if !storedInD0(genuine) || !transactionsPool.PoolsTx.IsProvisional(h) {
		t.Fatal("setup: the bad copy was not stored provisional")
	}
	transactionsPool.DropProvisionalBody(h) // its block failed on the signature

	// The same source again: refused, the expectation put back.
	deliverExpected(t, badCopy(genuine))
	if storedInD0(genuine) {
		t.Fatal("a repeated bad supplier's copy was stored")
	}
	if !RunBodyExpected(h) {
		t.Fatal("the refusal used up the expectation")
	}
	if *charges != 0 {
		t.Fatalf("the refusal charged the source %d time(s)", *charges)
	}

	// Another source's copy, unverifiable too, is taken.
	other := [4]byte{198, 51, 100, 48}
	OnMessage(other, bxMessage(badCopy(genuine)))
	if !storedInD0(genuine) || !transactionsPool.PoolsTx.IsProvisional(h) {
		t.Fatal("another source's copy was not stored provisional")
	}
	if *charges != 0 {
		t.Fatalf("charged %d time(s)", *charges)
	}
	// A copy that verifies is taken from the bad source as from anyone.
	transactionsPool.DropProvisionalBody(h)
	ExpectTxBodies([][]byte{h})
	OnMessage(provisionalPeer, bxMessage(genuine))
	if !storedInD0(genuine) || transactionsPool.PoolsTx.IsProvisional(h) {
		t.Fatal("the genuine copy from the once-bad source was not taken")
	}
}
