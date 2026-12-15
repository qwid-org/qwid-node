package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Audit 2026-12-15 S7: on a node that produces nothing, a pooled transfer
// whose sender no longer holds its fee and amount used to keep its place
// until it aged out (about a day). The post-block cleanup now evicts it by
// the producer filter's own rule, and keeps what the sender still covers.
func TestPostBlockCleanupEvictsTransfersThatLostCover(t *testing.T) {
	poor := registeredStageBKey(t)
	rich := anotherRegisteredKey(t)
	fund(poor.addr, rich.addr)
	h := common.GetHeight()

	var lost []transactionsDefinition.Transaction
	for i := int64(1); i <= 3; i++ {
		lost = append(lost, signedTx(t, poor, rich.addr, 1000, h, i))
	}
	kept := signedTx(t, rich, poor.addr, 1000, h, 9)
	poolIt(t, append(lost, kept)...)

	// Covered: nothing leaves.
	afterBlockPoolCleanup(h)
	for _, tx := range append(lost, kept) {
		if !pooledNow(tx) {
			t.Fatalf("%x left the pool while its sender covers it", tx.Hash.GetBytes()[:6])
		}
	}

	// The sender's balance moved away in a block; it no longer covers any of
	// them on its own.
	setBalance(poor.addr, 10)
	afterBlockPoolCleanup(h)
	for _, tx := range lost {
		if pooledNow(tx) {
			t.Fatalf("%x kept its place after its sender lost cover", tx.Hash.GetBytes()[:6])
		}
	}
	if !pooledNow(kept) {
		t.Fatal("a covered transfer of another sender was evicted")
	}
	if got := transactionsPool.PoolsTx.PendingSpend(poor.addr.GetBytes()); got != 0 {
		t.Fatalf("pending spend %d left behind for the evicted transfers", got)
	}
}
