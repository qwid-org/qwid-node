package transactionsPool

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// Stage 2C task 9: D0 at start-up. The release and solicited sets live in
// memory, so a body released before a restart (or stored for a batch that
// never applied) was never deleted. The start-up sweep, after the escrow and
// multisig pools are reloaded, deletes every D0 body nothing needs: not
// confirmed (TT - the kept fork suffix's blocks were applied, so their
// bodies are there), not marked included, and in no pool.

func putPrefixed(t *testing.T, prefix [2]byte, h []byte) {
	t.Helper()
	if err := database.MainDB.Put(append(append([]byte{}, prefix[:]...), h...), []byte{1}); err != nil {
		t.Fatal(err)
	}
}

func withMainPool(t *testing.T) {
	t.Helper()
	saved := PoolsTx
	PoolsTx = NewTransactionPool(common.MaxTransactionInPool, 0)
	t.Cleanup(func() { PoolsTx = saved })
}

func TestStartupSweepKeepsNeededBodiesAndDeletesOrphans(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	orphan := pricedTx(0x01, 1).Hash.GetBytes()
	confirmed := pricedTx(0x02, 1).Hash.GetBytes() // a kept-suffix block's body: in TT
	escrow := pricedTx(0x03, 1)
	multisig := pricedTx(0x04, 1)
	pooled := pricedTx(0x05, 1)
	included := pricedTx(0x06, 1).Hash.GetBytes()
	for _, h := range [][]byte{orphan, confirmed, escrow.Hash.GetBytes(), multisig.Hash.GetBytes(), pooled.Hash.GetBytes(), included} {
		putD0(t, h)
	}
	putPrefixed(t, common.TransactionDBPrefix, confirmed)
	MarkTxIncluded(included, 7)
	if !PoolTxEscrow.AddTransaction(escrow, common.Hash{}) || !PoolTxMultiSign.AddTransaction(multisig, common.Hash{}) ||
		!PoolsTx.AddTransaction(pooled, common.Hash{}) {
		t.Fatal("pool fixture refused")
	}

	if n := SweepOrphanBodies(); n != 1 {
		t.Fatalf("start-up sweep deleted %d bodies, want the one orphan", n)
	}
	if hasD0(orphan) {
		t.Error("an orphan body survived the start-up sweep")
	}
	for name, h := range map[string][]byte{"TT (kept suffix)": confirmed, "escrow pool": escrow.Hash.GetBytes(),
		"multisig pool": multisig.Hash.GetBytes(), "main pool": pooled.Hash.GetBytes(), "included": included} {
		if !hasD0(h) {
			t.Errorf("the start-up sweep deleted a body still needed (%s)", name)
		}
	}
	// Safe to re-run: nothing more to delete.
	if n := SweepOrphanBodies(); n != 0 {
		t.Fatalf("a second start-up sweep deleted %d bodies", n)
	}
}

// The sweep walks D0 in pages, so more bodies than one page are all judged.
func TestStartupSweepPagesThroughD0(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	n := orphanSweepPage*2 + 3
	for i := 0; i < n; i++ {
		b := make([]byte, common.HashLength)
		b[0], b[1], b[2] = 0x7E, byte(i>>8), byte(i)
		putD0(t, b)
	}
	if got := SweepOrphanBodies(); got != n {
		t.Fatalf("deleted %d bodies, want all %d", got, n)
	}
}

// Stage 2C task 9: a solicited body's window is renewed while its hash is
// asked for again, and only for hashes already solicited.
func TestRenewSolicitedBodiesExtendsOnlyKnownEntries(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	now := time.Now()
	saved := SweepNow
	SweepNow = func() time.Time { return now }
	t.Cleanup(func() { SweepNow = saved })
	kept, lapsed, stranger := pricedTx(0x11, 1).Hash.GetBytes(), pricedTx(0x12, 1).Hash.GetBytes(), pricedTx(0x13, 1).Hash.GetBytes()
	for _, h := range [][]byte{kept, lapsed, stranger} {
		putD0(t, h)
	}
	PoolsTx.KeepSolicitedBody(kept, now.Add(10*time.Minute))
	PoolsTx.KeepSolicitedBody(lapsed, now.Add(10*time.Minute))
	PoolsTx.RenewSolicitedBodies([]common.Hash{common.GetHashFromBytes(kept), common.GetHashFromBytes(stranger)}, now.Add(18*time.Minute))
	now = now.Add(11 * time.Minute)
	PoolsTx.SweepReleasedBodies()
	if hasD0(lapsed) {
		t.Error("a solicited body outlived its window")
	}
	if !hasD0(kept) {
		t.Error("a renewed solicited body was swept inside its renewed window")
	}
	if !hasD0(stranger) {
		t.Error("renewal released a body that was never solicited")
	}
}

// A self-evicted admission (KeepBody) no longer withdraws a solicited body's
// release: such a body is swept once its window has passed.
func TestKeepBodyDoesNotWithdrawSolicitedRelease(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	now := time.Now()
	saved := SweepNow
	SweepNow = func() time.Time { return now }
	t.Cleanup(func() { SweepNow = saved })
	h := pricedTx(0x21, 1).Hash.GetBytes()
	putD0(t, h)
	PoolsTx.KeepSolicitedBody(h, now.Add(10*time.Minute))
	PoolsTx.KeepBody(h)
	now = now.Add(11 * time.Minute)
	PoolsTx.SweepReleasedBodies()
	if hasD0(h) {
		t.Fatal("KeepBody withdrew a solicited body's release: it was never swept")
	}
}
