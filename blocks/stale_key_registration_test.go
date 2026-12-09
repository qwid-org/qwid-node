package blocks

import (
	"github.com/qwid-org/qwid-node/account"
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

	// The candidate for block n takes the first and holds the second back,
	// pooled (M-2): the first may not land (budget cut, lost candidate).
	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{first, second}, h+1)
	if len(kept) != 1 || kept[0].Hash != first.Hash {
		t.Fatalf("the producer filter kept %d registrations of one key, want the first only", len(kept))
	}
	if !pooledNow(second) {
		t.Fatal("the second registration of the key was dropped before the first was known to land")
	}
	transactionsPool.PoolsTx.DropTransactionByHash(second.Hash.GetBytes())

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

// Stage 2C task 1, I-1 variant 1 (2B final re-review): two openings of one
// identity, with its two keys. The first applies in block n on a node that
// did not produce it; the second, pooled there, can never verify again (a
// commitment registration enclosing a key not in force for an opened
// identity). It must leave that node's pool after the block, and the next
// candidate must not carry it.
func TestSecondOpeningWithTheOtherKeyLeavesThePool(t *testing.T) {
	o := newOpeningIdentity(t)
	first := o.opening(t, o.k1, true, o.k2.addr, nil, 1)
	second := o.opening(t, o.k2, false, o.k1.addr, nil, 2)
	if !verifyNow(first) || !verifyNow(second) {
		t.Fatal("setup: each opening alone must verify")
	}
	h := common.GetHeight()
	applyAt(t, first, h+1)
	poolIt(t, second)
	if verifyNow(second) {
		t.Fatal("setup: the second opening still verifies after the first applied")
	}
	if transactionsDefinition.KeyRegistrationDead(second, h+1, common.IsPaused(), common.IsPaused2()) == nil {
		t.Fatal("an opening that can never verify again is not reported dead")
	}
	afterBlockPoolCleanup(h + 1)
	if pooledNow(second) {
		t.Fatal("the post-block cleanup left the identity's dead second opening in the pool")
	}
	poolIt(t, second)
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{second}, h+2); len(kept) != 0 {
		t.Fatal("the candidate for block n+1 carries an opening that can no longer verify")
	}
	if pooledNow(second) {
		t.Fatal("the producer filter kept a dead opening pooled")
	}
}

// I-1 variant 2: two openings with the same key of the paused slot (an
// opening is pause-exempt). Once the first applies, the second is a
// commitment change signed in a paused slot: dead, on every node including
// the producer.
func TestSecondOpeningWithThePausedKeyLeavesThePool(t *testing.T) {
	o := newOpeningIdentity(t)
	if !common.IsPaused2() {
		t.Skip("setup: the test assumes the secondary slot is paused")
	}
	first := o.opening(t, o.k2, false, o.k1.addr, nil, 1)
	second := o.opening(t, o.k2, false, o.k1.addr, nil, 2)
	if !verifyNow(first) || !verifyNow(second) {
		t.Fatal("setup: each opening alone must verify")
	}
	poolIt(t, first, second)
	h := common.GetHeight()
	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{first, second}, h+1)
	if len(kept) != 1 || kept[0].Hash != first.Hash {
		t.Fatalf("the producer filter kept %d openings with one key, want the first only", len(kept))
	}
	applyAt(t, first, h+1)
	transactionsPool.PoolsTx.RemoveTransactionByHash(first.Hash.GetBytes())
	if verifyNow(second) {
		t.Fatal("setup: the second opening still verifies after the first applied")
	}
	afterBlockPoolCleanup(h + 1)
	if pooledNow(second) {
		t.Fatal("the post-block cleanup left a commitment change signed in a paused slot in the pool")
	}
	poolIt(t, second)
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{second}, h+2); len(kept) != 0 || pooledNow(second) {
		t.Fatal("the candidate for block n+1 carries (or the pool keeps) a commitment change signed in a paused slot")
	}
}

// M-1: a squatter's registration of the victim's key K1 earlier in the
// candidate holds back the victim's opening with K1; that opening must not
// mark the identity as opened, so the victim's opening with K2 still goes in.
func TestOpeningHeldBackByTheKeyRuleDoesNotBlockTheOther(t *testing.T) {
	defer account.TakeWriterForTest()()

	o := newOpeningIdentity(t)
	squatter := anotherRegisteredKey(t)
	fund(squatter.addr)
	squat := vouchedBy(t, squatter.addr, o.k1, true, squatter, true)
	withK1 := o.opening(t, o.k1, true, o.k2.addr, nil, 1)
	withK2 := o.opening(t, o.k2, false, o.k1.addr, nil, 2)
	account.SetBalance(withK1.TxParam.Sender.ByteValue, 1_000_000_000)
	for _, tx := range []transactionsDefinition.Transaction{squat, withK1, withK2} {
		if !verifyNow(tx) {
			t.Fatalf("setup: %x does not verify alone", tx.Hash.GetBytes()[:8])
		}
	}
	poolIt(t, squat, withK1, withK2)
	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{squat, withK1, withK2}, common.GetHeight()+1)
	if len(kept) != 2 || kept[0].Hash != squat.Hash || kept[1].Hash != withK2.Hash {
		t.Fatalf("the producer filter kept %d transactions, want the squat and the opening with the other key", len(kept))
	}
}

// Per-identity key limit: an identity one key short of MaxKeysPerIdentity
// sends two vouched registrations. The candidate takes one and holds the
// other back; once the first applies, the other can never verify and leaves
// the pool.
func TestRegistrationPastTheKeyLimitIsHeldThenDropped(t *testing.T) {
	a := registeredStageBKey(t)
	fund(a.addr)
	h := common.GetHeight()
	for i := 2; i < common.MaxKeysPerIdentity-1; i++ {
		if err := registerPubKey(enclosed(t, secondaryKey(t), a.addr, false), h, 1, common.SigName(), common.SigName2()); err != nil {
			t.Fatal(err)
		}
	}
	x, y := secondaryKey(t), secondaryKey(t)
	first, second := vouch(t, a, x, false), vouch(t, a, y, false)
	if !verifyNow(first) || !verifyNow(second) {
		t.Fatal("setup: each registration alone must verify")
	}
	poolIt(t, first, second)
	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{first, second}, h+1)
	if len(kept) != 1 || kept[0].Hash != first.Hash {
		t.Fatalf("the producer filter kept %d registrations for an identity one key short of the limit, want 1", len(kept))
	}
	if !pooledNow(second) {
		t.Fatal("the registration past the limit was dropped before the first was known to land")
	}
	applyAt(t, first, h+1)
	transactionsPool.PoolsTx.RemoveTransactionByHash(first.Hash.GetBytes())
	if verifyNow(second) {
		t.Fatal("setup: a registration past the limit still verifies")
	}
	afterBlockPoolCleanup(h + 1)
	if pooledNow(second) {
		t.Fatal("a registration past the key limit stayed pooled")
	}
}
