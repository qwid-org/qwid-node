package transactionsPool

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// AUD5-3B-9 (design section 5 item 10, m-2): after a provisional body was
// dropped because its block failed on its signature, a further copy of that
// hash that does not verify is not stored again from the same source IP; the
// mark remembers up to MaxBadProvisionalSources such sources, oldest out. A
// copy that verifies is always taken.

func fromIP(last byte) ProvisionalOrigin {
	return ProvisionalOrigin{Supplier: [4]byte{198, 51, 100, last}, SourceIP: [4]byte{198, 51, 100, last}}
}

func inD0(hash []byte) bool {
	return transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], hash)
}

// storeAndDrop stores tx provisional from origin and drops it as block
// application does after a signature failure.
func storeAndDrop(t *testing.T, tx transactionsDefinition.Transaction, origin ProvisionalOrigin) {
	t.Helper()
	stored, full, err := PoolsTx.StoreProvisionalBody(tx, origin, 10)
	if !stored || full || err != nil {
		t.Fatalf("provisional store from %v: stored %v full %v err %v", origin.SourceIP, stored, full, err)
	}
	PoolsTx.dropProvisionalBody(tx.Hash.GetBytes())
	if inD0(tx.Hash.GetBytes()) {
		t.Fatal("the dropped provisional body is still in D0")
	}
}

func refusedFrom(t *testing.T, tx transactionsDefinition.Transaction, origin ProvisionalOrigin) {
	t.Helper()
	stored, full, err := PoolsTx.StoreProvisionalBody(tx, origin, 10)
	if stored || full || !errors.Is(err, ErrRepeatedBadSupplier) {
		t.Fatalf("a repeated bad supplier %v: stored %v full %v err %v, want ErrRepeatedBadSupplier", origin.SourceIP, stored, full, err)
	}
	if inD0(tx.Hash.GetBytes()) {
		t.Fatal("a repeated bad supplier's copy was stored")
	}
	if !PoolsTx.IsProvisional(tx.Hash.GetBytes()) {
		t.Fatal("the refusal changed the mark")
	}
}

func TestRepeatedBadSupplierRefused(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	tx := pricedTx(0x91, 1)
	h := tx.Hash.GetBytes()

	storeAndDrop(t, tx, fromIP(7))
	refusedFrom(t, tx, fromIP(7))
	// Another source's copy is taken.
	storeAndDrop(t, tx, fromIP(8))
	refusedFrom(t, tx, fromIP(7))
	refusedFrom(t, tx, fromIP(8))

	// The list is bounded: a fifth bad source pushes the first out.
	storeAndDrop(t, tx, fromIP(9))
	storeAndDrop(t, tx, fromIP(10))
	refusedFrom(t, tx, fromIP(7))
	storeAndDrop(t, tx, fromIP(11))
	if got := PoolsTx.badSourceCountForTest(h); got != MaxBadProvisionalSources {
		t.Fatalf("the mark remembers %d bad sources, want the bound %d", got, MaxBadProvisionalSources)
	}
	refusedFrom(t, tx, fromIP(8))
	if stored, _, err := PoolsTx.StoreProvisionalBody(tx, fromIP(7), 10); !stored || err != nil {
		t.Fatalf("the oldest bad source past the bound of %d was refused: stored %v err %v", MaxBadProvisionalSources, stored, err)
	}
	PoolsTx.dropProvisionalBody(h)

	// A copy that verifies is taken from anyone and ends the mark, its list
	// with it.
	if err := PoolsTx.StoreVerifiedBody(tx); err != nil {
		t.Fatal(err)
	}
	if !inD0(h) || PoolsTx.IsProvisional(h) {
		t.Fatalf("a verifying copy: in D0 %v, provisional %v", inD0(h), PoolsTx.IsProvisional(h))
	}
	if got := PoolsTx.badSourceCountForTest(h); got != 0 {
		t.Fatalf("the bad-source list outlived its mark: %d", got)
	}
}

// A body whose source is unknown (no transport IP) records no bad source and
// is never refused as one.
func TestUnknownSourceNeverListed(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	tx := pricedTx(0x92, 1)
	none := ProvisionalOrigin{Supplier: [4]byte{198, 51, 100, 3}}
	storeAndDrop(t, tx, none)
	if got := PoolsTx.badSourceCountForTest(tx.Hash.GetBytes()); got != 0 {
		t.Fatalf("an unknown source was listed: %d", got)
	}
	storeAndDrop(t, tx, none)
}
