package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2B final review I1: a key registration that can never verify again
// must leave the pool, on the producer and on every other node. Held back
// instead, it stayed pooled after the block that made it unverifiable, the
// next candidate carried it and was refused - one wasted block per pair of
// registrations, paid for by one fee.

func poolIt(t *testing.T, txs ...transactionsDefinition.Transaction) {
	t.Helper()
	for _, tx := range txs {
		if !transactionsPool.PoolsTx.AddTransaction(tx, tx.Hash) {
			t.Fatalf("setup: %x not pooled", tx.Hash.GetBytes()[:8])
		}
		h := tx.Hash
		t.Cleanup(func() { transactionsPool.PoolsTx.DropTransactionByHash(h.GetBytes()) })
	}
}

func pooledNow(tx transactionsDefinition.Transaction) bool {
	return transactionsPool.PoolsTx.HasTransaction(tx.Hash.GetBytes())
}

// The pair attack: two vouched registrations of one key X from two
// identities, both admitted against the tip.
func TestPairOfRegistrationsOfOneKeyWastesNoBlock(t *testing.T) {
	a := registeredStageBKey(t)
	b := anotherRegisteredKey(t)
	fund(a.addr, b.addr)
	x := secondaryKey(t)
	first := vouch(t, a, x, false)
	second := vouch(t, b, x, false)
	if !verifyNow(first) || !verifyNow(second) {
		t.Fatal("setup: each registration alone must verify against the parent")
	}
	poolIt(t, first, second)
	h := common.GetHeight()

	// The candidate for block n takes the first and drops the second: once
	// the first applies, the second can never verify.
	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{first, second}, h+1)
	if len(kept) != 1 || kept[0].Hash != first.Hash {
		t.Fatalf("the producer filter kept %d registrations of one key, want the first only", len(kept))
	}
	if pooledNow(second) {
		t.Fatal("the second registration of the key stayed pooled, ready to break the next candidate")
	}

	// Block n applies the first. A node that saw the second only now (not the
	// producer) drops it after the block, and the next candidate never has it.
	applyAt(t, first, h+1)
	transactionsPool.PoolsTx.RemoveTransactionByHash(first.Hash.GetBytes())
	poolIt(t, second)
	if verifyNow(second) {
		t.Fatal("setup: the second registration still verifies after the first applied")
	}
	afterBlockPoolCleanup(h + 1)
	if pooledNow(second) {
		t.Fatal("the post-block cleanup left a registration of a key bound elsewhere in the pool")
	}
	poolIt(t, second)
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{second}, h+2); len(kept) != 0 {
		t.Fatal("the candidate for block n+1 carries a registration that can no longer verify")
	}
	if pooledNow(second) {
		t.Fatal("the producer filter held back, instead of dropping, a registration of a key bound elsewhere")
	}
}

// The same identity's vouched registration of a key already in force for it
// can never verify either: dropped.
func TestVouchedRegistrationOfAKeyInForceIsDropped(t *testing.T) {
	a := registeredStageBKey(t)
	fund(a.addr)
	x := secondaryKey(t)
	first := vouch(t, a, x, false)
	again := vouchedBy(t, a.addr, x, false, a, true)
	again.TxParam.Nonce = 99
	signIn(t, &again, a, true)
	h := common.GetHeight()
	applyAt(t, first, h+1)
	poolIt(t, again)
	if verifyNow(again) {
		t.Fatal("setup: a second vouched registration of a key in force verifies")
	}
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{again}, h+2); len(kept) != 0 || pooledNow(again) {
		t.Fatal("a vouched registration of a key already in force for its sender was not dropped")
	}
}

// Two openings of one identity with one key: once the first applies the
// second is a commitment change, which verifies - it waits, pooled, and is
// not dropped.
func TestSecondOpeningWithTheSameKeyWaits(t *testing.T) {
	o := newOpeningIdentity(t)
	first := o.opening(t, o.k1, true, o.k2.addr, nil, 1)
	second := o.opening(t, o.k1, true, o.k2.addr, nil, 2)
	poolIt(t, first, second)
	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{first, second}, common.GetHeight()+1)
	if len(kept) != 1 || kept[0].Hash != first.Hash {
		t.Fatalf("the producer filter kept %d openings with one key, want the first only", len(kept))
	}
	if !pooledNow(second) {
		t.Fatal("the identity's second opening with its key was dropped, though it applies as a commitment change later")
	}
}
