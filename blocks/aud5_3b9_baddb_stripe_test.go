package blocks

import (
	"bytes"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// AUD5-3B-9 (design section 5 item 2): phase 1's bad-transaction-DB path
// writes D0 under the hash's body stripe and ends the hash's provisional mark
// as StoreVerifiedBody does: a concurrent provisional store cannot overwrite
// the validated copy, and a later DropProvisionalBody cannot delete it.

// badDBOnly is an honest transfer of k whose body only the bad-transaction
// DB holds, and the block at 100 listing it.
func badDBOnly(t *testing.T) (transactionsDefinition.Transaction, Block, Block) {
	t.Helper()
	k := registeredStageBKey(t)
	fund(k.addr)
	last := parentAt(t, 99)
	tx := signedTx(t, k, testAddress(0x93), 5, 99, 1)
	if err := tx.StoreToDBPoolTx(common.BadTransactionDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	h := tx.Hash.GetBytes()
	if transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], h) ||
		transactionsDefinition.CheckFromDBPoolTx(common.TransactionDBPrefix[:], h) {
		t.Fatal("setup: the body is not in the bad-transaction DB alone")
	}
	return tx, childOf(last, tx.Hash), last
}

func withRecoverHook(t *testing.T, f func(hash []byte)) {
	t.Helper()
	saved := recoverBodyHookForTest
	recoverBodyHookForTest = f
	t.Cleanup(func() { recoverBodyHookForTest = saved })
}

func d0Holds(t *testing.T, tx transactionsDefinition.Transaction) bool {
	t.Helper()
	got, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], tx.Hash.GetBytes())
	return err == nil && bytes.Equal(got.GetBytes(), tx.GetBytes())
}

// otherCopy is tx under the same hash with a signature that does not verify.
func otherCopy(tx transactionsDefinition.Transaction) transactionsDefinition.Transaction {
	b := append([]byte(nil), tx.Signature.GetBytes()...)
	b[len(b)/2] ^= 0xFF
	tx.Signature, _ = common.GetSignatureFromBytes(b, tx.TxParam.Sender)
	return tx
}

// The path holds the stripe while it writes, and a mark taken meanwhile
// (here inside the path, after the D0 write) is ended with it: a later drop
// leaves the validated copy alone.
func TestBadDBPathHoldsBodyStripe(t *testing.T) {
	tx, blk, last := badDBOnly(t)
	h := tx.Hash.GetBytes()
	called := false
	withRecoverHook(t, func(hash []byte) {
		called = true
		if !bytes.Equal(hash, h) {
			t.Errorf("hook for %x, want %x", hash[:4], h[:4])
		}
		if !transactionsPool.BodyStripeHeldForTest(hash) {
			t.Error("the bad-transaction-DB path wrote D0 without the hash's body stripe")
		}
		if !transactionsPool.PoolsTx.MarkProvisional(hash, transactionsPool.ProvisionalOrigin{SourceIP: [4]byte{198, 51, 100, 5}}, 10) {
			t.Error("setup: mark refused")
		}
	})
	if _, _, err := CheckBlockTransfers(blk, last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("a block whose body the bad-transaction DB recovers was refused: %v", err)
	}
	if !called {
		t.Fatal("the bad-transaction-DB path did not run")
	}
	if !d0Holds(t, tx) {
		t.Fatal("D0 does not hold the validated copy")
	}
	if transactionsPool.PoolsTx.IsProvisional(h) {
		t.Fatal("the validated copy is still marked provisional")
	}
	transactionsPool.DropProvisionalBody(h)
	if !d0Holds(t, tx) {
		t.Fatal("a later DropProvisionalBody deleted the validated copy")
	}
}

// A provisional store racing the path waits for it and then finds D0 holding
// the validated copy: it stores nothing.
func TestProvisionalStoreWaitsForBadDBPath(t *testing.T) {
	tx, blk, last := badDBOnly(t)
	h := tx.Hash.GetBytes()
	type result struct {
		stored bool
		err    error
	}
	done := make(chan result, 1)
	withRecoverHook(t, func(hash []byte) {
		go func() {
			stored, _, err := transactionsPool.PoolsTx.StoreProvisionalBody(otherCopy(tx),
				transactionsPool.ProvisionalOrigin{SourceIP: [4]byte{198, 51, 100, 6}}, 10)
			done <- result{stored, err}
		}()
		select {
		case <-done:
			t.Error("a provisional store completed while the bad-transaction-DB path held the stripe")
		case <-time.After(100 * time.Millisecond):
		}
	})
	if _, _, err := CheckBlockTransfers(blk, last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("a block whose body the bad-transaction DB recovers was refused: %v", err)
	}
	select {
	case r := <-done:
		if r.stored || r.err != nil {
			t.Fatalf("the racing provisional store: stored %v err %v, want nothing stored", r.stored, r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the racing provisional store never completed")
	}
	if !d0Holds(t, tx) || transactionsPool.PoolsTx.IsProvisional(h) {
		t.Fatalf("D0 holds the validated copy %v, provisional %v", d0Holds(t, tx), transactionsPool.PoolsTx.IsProvisional(h))
	}
}

// Final review m4: LoadBody read D0 outside the stripe and found nothing;
// a provisional body stored before the recovery took the stripe is used as
// the normal path would use it - provisional - and not deleted by the
// recovery's first step.
func TestRecoveryReReadsD0UnderTheStripe(t *testing.T) {
	tx, _, last := badDBOnly(t)
	h := tx.Hash.GetBytes()
	copyStored := otherCopy(tx)
	stored, _, err := transactionsPool.PoolsTx.StoreProvisionalBody(copyStored,
		transactionsPool.ProvisionalOrigin{SourceIP: [4]byte{198, 51, 100, 7}}, 10)
	if !stored || err != nil {
		t.Fatalf("setup: provisional store: stored %v err %v", stored, err)
	}
	t.Cleanup(func() { transactionsPool.DropProvisionalBody(h) })

	got, provisional, err := recoverBodyUnderStripe(h, 0, last, nil)
	if err != nil {
		t.Fatalf("the body stored meanwhile was not used: %v", err)
	}
	if !bytes.Equal(got.GetBytes(), copyStored.GetBytes()) || !provisional {
		t.Fatalf("recovered the D0 body %v, provisional %v; want the stored provisional copy", bytes.Equal(got.GetBytes(), copyStored.GetBytes()), provisional)
	}
	if !d0Holds(t, copyStored) || !transactionsPool.PoolsTx.IsProvisional(h) {
		t.Fatal("the recovery deleted or unmarked the provisional body stored meanwhile")
	}
}
