package transactionServices

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2C task 9: every solicited bx body - verified, failed, or not
// verifiable here (sender's key unknown) - is released to the D0 sweep for
// the expectation window. Only the failed ones used to be: a verified or a
// keyless body for a block that never applied stayed in D0 for good.

// withBodyClocks pins the expectation clock and the sweep clock to one
// movable time.
func withBodyClocks(t *testing.T) *time.Time {
	t.Helper()
	now := time.Now()
	restore := SetBodyClockForTest(func() time.Time { return now })
	savedSweep := transactionsPool.SweepNow
	transactionsPool.SweepNow = func() time.Time { return now }
	t.Cleanup(func() {
		restore()
		transactionsPool.SweepNow = savedSweep
		ClearExpectedTxBodies()
	})
	return &now
}

func deliverSolicited(t *testing.T, tx transactionsDefinition.Transaction) {
	t.Helper()
	ExpectTxBodies([][]byte{tx.Hash.GetBytes()})
	OnMessage([4]byte{198, 51, 100, 21}, bxMessage(tx))
	if !inD0(tx.Hash.GetBytes()) {
		t.Fatal("the requested body was not stored")
	}
}

func TestSolicitedBodiesAreSweptAfterTheWindow(t *testing.T) {
	k := admitSender(t, 1_000_000_000_000)
	common.IsSyncing.Store(false)
	now := withBodyClocks(t)
	keyless := keylessTx(t, 0x91)                                      // sender key unknown: not verified
	verified := k.signed(t, pricedTransfer(k, 1, 91))                  // verifies on the current state
	failed := corrupted(k.signed(t, pricedTransfer(k, 1, 92)), k.addr) // fails on the current state
	for _, tx := range []transactionsDefinition.Transaction{keyless, verified, failed} {
		deliverSolicited(t, tx)
	}
	*now = now.Add(expectedBodyForget - time.Second)
	transactionsPool.PoolsTx.SweepReleasedBodies()
	for _, tx := range []transactionsDefinition.Transaction{keyless, verified, failed} {
		if !inD0(tx.Hash.GetBytes()) {
			t.Fatalf("body %x swept inside its window", tx.Hash.GetBytes()[:4])
		}
	}
	*now = now.Add(2 * time.Second)
	transactionsPool.PoolsTx.SweepReleasedBodies()
	for name, tx := range map[string]transactionsDefinition.Transaction{"keyless": keyless, "verified": verified, "failed": failed} {
		if inD0(tx.Hash.GetBytes()) {
			t.Errorf("the %s solicited body of a block that never applied outlived the window", name)
		}
	}
}

// A body whose hash is asked for again keeps its place for a new window; one
// that is not is swept when its first window ends.
func TestRenewedSolicitedBodySurvivesItsFirstWindow(t *testing.T) {
	k := admitSender(t, 1_000_000_000_000)
	common.IsSyncing.Store(false)
	now := withBodyClocks(t)
	renewed := corrupted(k.signed(t, pricedTransfer(k, 1, 93)), k.addr)
	lapsed := corrupted(k.signed(t, pricedTransfer(k, 1, 94)), k.addr)
	deliverSolicited(t, renewed)
	deliverSolicited(t, lapsed)
	*now = now.Add(8 * time.Minute)
	RenewSolicitedBodies([]common.Hash{renewed.Hash})
	*now = now.Add(3 * time.Minute)
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if inD0(lapsed.Hash.GetBytes()) {
		t.Error("a solicited body nobody asked for again outlived its window")
	}
	if !inD0(renewed.Hash.GetBytes()) {
		t.Fatal("a renewed solicited body was swept inside its renewed window")
	}
	*now = now.Add(expectedBodyForget)
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if inD0(renewed.Hash.GetBytes()) {
		t.Error("a renewed solicited body outlived its renewed window")
	}
}

// A solicited body that gossip then offers to a full pool, which evicts it
// at once, is still swept: the self-eviction no longer withdraws its release.
func TestSelfEvictedSolicitedBodyIsStillSwept(t *testing.T) {
	k := admitSender(t, 1_000_000_000_000)
	common.IsSyncing.Store(false)
	now := withBodyClocks(t)
	fillPool(t, 2, 2, 5)
	saved := poolAdmitsPriority
	poolAdmitsPriority = func(int64) bool { return true }
	t.Cleanup(func() { poolAdmitsPriority = saved })
	tx := k.signed(t, pricedTransfer(k, 1, 95))
	deliverSolicited(t, tx)
	if got := admitToPool(tx); got != refusedPoolFull {
		t.Fatalf("a self-evicted candidate was answered %v", got)
	}
	*now = now.Add(expectedBodyForget + time.Second)
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if inD0(tx.Hash.GetBytes()) {
		t.Fatal("a solicited body the pool evicted at once was never swept")
	}
}

// The expected set holds at most one batch of full blocks; further hashes
// are refused, never by evicting the ones in flight.
func TestExpectedBodiesAreCapped(t *testing.T) {
	ClearExpectedTxBodies()
	t.Cleanup(ClearExpectedTxBodies)
	limit := common.MaxBatchBodies()
	hashes := make([][]byte, 0, limit+1)
	for i := 0; i <= limit; i++ {
		b := make([]byte, common.HashLength)
		b[0], b[1], b[2], b[3] = 0xCA, byte(i>>16), byte(i>>8), byte(i)
		hashes = append(hashes, b)
	}
	if got := len(ExpectTxBodies(hashes[:limit])); got != limit {
		t.Fatalf("accepted %d expectations of %d below the cap", got, limit)
	}
	if got := ExpectTxBodies(hashes[limit:]); len(got) != 0 {
		t.Fatal("the expected set took a hash past its cap")
	}
	if takeExpected(hashes[limit]) {
		t.Fatal("a refused expectation is expected")
	}
	if !takeExpected(hashes[0]) {
		t.Fatal("an expectation in flight was evicted")
	}
	// Room again: a new hash is taken; one already expected is renewed.
	if got := ExpectTxBodies(hashes[limit:]); len(got) != 1 {
		t.Fatal("a freed place was not reused")
	}
	if got := ExpectTxBodies(hashes[1:2]); len(got) != 1 {
		t.Fatal("re-expecting a hash in a full set was refused")
	}
}

// st answers serve pooled and confirmed bodies only, never BadTransactionDB.
func TestStDoesNotServeBadTransactions(t *testing.T) {
	withBxTestDB(t)
	tx := keylessTx(t, 0x92)
	if err := tx.StoreToDBPoolTx(common.BadTransactionDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadForSt(tx.Hash.GetBytes()); ok {
		t.Fatal("st served a body from the bad-transaction DB")
	}
	if err := tx.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadForSt(tx.Hash.GetBytes()); !ok {
		t.Fatal("st did not serve a confirmed body")
	}
}
