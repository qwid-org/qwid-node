package transactionServices

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// failedCopyClock empties the failed-copy windows and gives them a clock the
// test moves.
func failedCopyClock(t *testing.T) *time.Time {
	t.Helper()
	now := time.Now()
	failedCopies.Lock()
	windows, clock := failedCopies.windows, failedCopies.now
	failedCopies.windows = [failedCopyClasses]map[[4]byte]*verifyWindow{{}, {}}
	failedCopies.now = func() time.Time { return now }
	failedCopies.Unlock()
	t.Cleanup(func() {
		failedCopies.Lock()
		failedCopies.windows, failedCopies.now = windows, clock
		failedCopies.Unlock()
	})
	return &now
}

func failedCount(src [4]byte, class failedCopyClass) int {
	failedCopies.Lock()
	defer failedCopies.Unlock()
	if w := failedCopies.windows[class][src]; w != nil {
		return w.used
	}
	return 0
}

func copiesOf(tx transactionsDefinition.Transaction, n int) []transactionsDefinition.Transaction {
	out := make([]transactionsDefinition.Transaction, n)
	for i := range out {
		out[i] = tx
	}
	return out
}

// Copies of a provisional body with a corrupted signature were verified every
// time, without a limit. A source now fails failedCopyLimit of them per
// window; past it nothing of a provisional hash is verified for it, nobody is
// charged, and another source is not affected.
func TestFailingCopiesOfAProvisionalBodyAreBounded(t *testing.T) {
	c, charges := wiredPool(t)
	t.Cleanup(ClearExpectedTxBodies)
	now := failedCopyClock(t)
	other := [4]byte{198, 51, 100, 48}

	genuine, second, third := transfer(t, c, 71), transfer(t, c, 72), transfer(t, c, 73)
	deliverExpected(t, badCopy(genuine), badCopy(second), badCopy(third))
	if n := failedCount(provisionalPeer, overProvisional); n != 0 {
		t.Fatalf("first copies counted as repeats: %d", n)
	}
	provisional := func(tx transactionsDefinition.Transaction) bool {
		return transactionsPool.PoolsTx.IsProvisional(tx.Hash.GetBytes())
	}

	// The compressed form, which made the attack cheap to send.
	bx, err := GenerateTransactionMsg(copiesOf(badCopy(genuine), failedCopyLimit), []byte("bx"), tcpip.TransactionTopic)
	if err != nil {
		t.Fatal(err)
	}
	bz, err := compressToBz(bx.GetBytes(), tcpip.TransactionTopic)
	if err != nil {
		t.Fatal(err)
	}
	resetBodyAsksForTest()
	t.Cleanup(resetBodyAsksForTest)
	noteBodyAsk(provisionalPeer)
	for i := 0; i < 3; i++ {
		OnMessage(provisionalPeer, bz)
		if n := failedCount(provisionalPeer, overProvisional); n != failedCopyLimit {
			t.Fatalf("after frame %d: %d copies verified, want %d", i+1, n, failedCopyLimit)
		}
	}

	// Over the limit not even a good copy is looked at; another source's is.
	OnMessage(provisionalPeer, bxMessage(genuine))
	if !provisional(genuine) {
		t.Fatal("a source over its limit had a copy verified")
	}
	OnMessage(other, bxMessage(genuine))
	if provisional(genuine) {
		t.Fatal("another source's good copy was refused")
	}

	// A copy asked for again stays expected.
	h := second.Hash.GetBytes()
	ExpectTxBodies([][]byte{h})
	if err := transactionsDefinition.RemoveTransactionFromDBbyHash(common.TransactionPoolHashesDBPrefix[:], h); err != nil {
		t.Fatal(err)
	}
	OnMessage(provisionalPeer, bxMessage(second))
	if !BodyExpected(h) || !provisional(second) {
		t.Fatal("a dropped copy used up its expectation")
	}
	OnMessage(other, bxMessage(second))
	if provisional(second) || !storedInD0(second) {
		t.Fatal("the answer of another source was not stored")
	}

	// First copies of other requested bodies are still taken.
	fresh := transfer(t, c, 74)
	deliverExpected(t, fresh)
	if !storedInD0(fresh) || provisional(fresh) {
		t.Fatal("a source over its limit had a first copy refused")
	}

	*now = now.Add(failedCopyWindow)
	OnMessage(provisionalPeer, bxMessage(third))
	if provisional(third) {
		t.Fatal("the limit outlived its window")
	}
	if *charges != 0 {
		t.Fatalf("%d charge(s)", *charges)
	}
}

// A requested body that finds its share full goes back to expected, so its
// copies are bounded too, apart from the late duplicates above.
func TestFailingCopiesWithAFullShareAreBounded(t *testing.T) {
	c, _ := wiredPool(t)
	t.Cleanup(ClearExpectedTxBodies)
	failedCopyClock(t)
	withRunShare(t, 0)
	tx := transfer(t, c, 75)
	ExpectTxBodies([][]byte{tx.Hash.GetBytes()})
	for i := 0; i < 2; i++ {
		OnMessage(provisionalPeer, bxMessage(copiesOf(badCopy(tx), failedCopyLimit)...))
	}
	if n := failedCount(provisionalPeer, shareFull); n != failedCopyLimit {
		t.Fatalf("%d copies verified, want %d", n, failedCopyLimit)
	}
	if n := failedCount(provisionalPeer, overProvisional); n != 0 {
		t.Fatalf("a full share counted %d late duplicates", n)
	}
	if !BodyExpected(tx.Hash.GetBytes()) {
		t.Fatal("the expectation is gone")
	}
}

// The answer to an st request is verified until one verifies.
func TestFailingAnswersToALiveRequestAreBounded(t *testing.T) {
	c, _ := wiredPool(t)
	t.Cleanup(ClearExpectedTxBodies)
	failedCopyClock(t)
	tx := transfer(t, c, 76)
	h := tx.Hash.GetBytes()
	expectLiveBodies([][]byte{h})
	frame := func(txs ...transactionsDefinition.Transaction) []byte {
		m, err := GenerateTransactionMsg(txs, []byte("tx"), tcpip.TransactionTopic)
		if err != nil {
			t.Fatal(err)
		}
		return m.GetBytes()
	}
	bad := frame(copiesOf(badCopy(tx), failedCopyLimit)...)
	OnMessage(provisionalPeer, bad)
	OnMessage(provisionalPeer, bad)
	if n := failedCount(provisionalPeer, overProvisional); n != failedCopyLimit {
		t.Fatalf("%d answers verified, want %d", n, failedCopyLimit)
	}
	if !liveExpected(h) {
		t.Fatal("failed answers used up the request")
	}
	OnMessage([4]byte{198, 51, 100, 48}, frame(tx))
	if liveExpected(h) || !storedInD0(tx) {
		t.Fatal("the honest answer of another source was not taken")
	}
}

func TestFailedCopyTableIsBounded(t *testing.T) {
	failedCopyClock(t)
	for i := 0; i < maxVerifyBudgetSources+50; i++ {
		noteFailedCopy([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}, overProvisional)
	}
	if n := len(failedCopies.windows[overProvisional]); n > maxVerifyBudgetSources {
		t.Fatalf("%d windows, want at most %d", n, maxVerifyBudgetSources)
	}
}
