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
	PoolsTx.KeepSolicitedBody(kept, now)
	PoolsTx.KeepSolicitedBody(lapsed, now)
	PoolsTx.RenewSolicitedBodies([]common.Hash{common.GetHashFromBytes(kept), common.GetHashFromBytes(stranger)}, now.Add(8*time.Minute), false)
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
	PoolsTx.KeepSolicitedBody(h, now)
	PoolsTx.KeepBody(h)
	now = now.Add(11 * time.Minute)
	PoolsTx.SweepReleasedBodies()
	if hasD0(h) {
		t.Fatal("KeepBody withdrew a solicited body's release: it was never swept")
	}
}

// Fix round 1, item 2: renewal cannot keep a solicited body past
// MaxSolicitedBodyLifetime from its first solicitation; after the sweep
// forgot it, a new solicitation starts a new lifetime.
func TestSolicitedBodyHardLifetime(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	t0 := time.Now()
	now := t0
	saved := SweepNow
	SweepNow = func() time.Time { return now }
	t.Cleanup(func() { SweepNow = saved })
	h := pricedTx(0x31, 1).Hash.GetBytes()
	hs := []common.Hash{common.GetHashFromBytes(h)}
	putD0(t, h)
	PoolsTx.KeepSolicitedBody(h, now)
	for _, m := range []time.Duration{9, 18, 27} {
		now = t0.Add(m * time.Minute)
		PoolsTx.RenewSolicitedBodies(hs, now, false)
		PoolsTx.SweepReleasedBodies()
		if !hasD0(h) {
			t.Fatalf("swept at %v, inside its renewed window", m*time.Minute)
		}
	}
	now = t0.Add(common.MaxSolicitedBodyLifetime + time.Second)
	PoolsTx.RenewSolicitedBodies(hs, now, false)
	PoolsTx.SweepReleasedBodies()
	if hasD0(h) {
		t.Fatal("renewal kept a solicited body past its hard lifetime")
	}
	// Fetched again: a new lifetime.
	putD0(t, h)
	PoolsTx.KeepSolicitedBody(h, now)
	now = now.Add(common.SolicitedBodyWindow - time.Second)
	PoolsTx.SweepReleasedBodies()
	if !hasD0(h) {
		t.Fatal("a re-solicited body inherited its old lifetime")
	}
}

// EndSolicitedWindows (a peer's fallback slot replaced) makes the next
// sweep delete the body; it adds no entry for a hash never solicited.
func TestEndSolicitedWindows(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	now := time.Now()
	saved := SweepNow
	SweepNow = func() time.Time { return now }
	t.Cleanup(func() { SweepNow = saved })
	h, stranger := pricedTx(0x32, 1).Hash.GetBytes(), pricedTx(0x33, 1).Hash.GetBytes()
	putD0(t, h)
	putD0(t, stranger)
	slot := [4]byte{10, 9, 9, 9}
	PoolsTx.KeepSlotSolicitedBody(h, now, slot)
	PoolsTx.EndSolicitedWindows([]common.Hash{common.GetHashFromBytes(h), common.GetHashFromBytes(stranger)}, now, slot)
	now = now.Add(time.Second)
	PoolsTx.SweepReleasedBodies()
	if hasD0(h) {
		t.Error("a body whose window was ended survived the sweep")
	}
	if !hasD0(stranger) {
		t.Error("ending windows released a body that was never solicited")
	}
}

// An included body leaves the solicited bookkeeping at once.
func TestForgetSolicitedBodiesOnInclusion(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	h := pricedTx(0x34, 1).Hash.GetBytes()
	PoolsTx.KeepSolicitedBody(h, time.Now())
	PoolsTx.ForgetSolicitedBodies([]common.Hash{common.GetHashFromBytes(h)})
	if n := PoolsTx.SolicitedCount(); n != 0 {
		t.Fatalf("%d solicited entries after inclusion", n)
	}
}

// Fix round 1, item 3: the periodic sweep runs at most once per interval,
// under common.BlockMutex, and never while a block batch is open.
func TestPeriodicSweep(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	now := time.Now()
	saved := SweepNow
	SweepNow = func() time.Time { return now }
	t.Cleanup(func() { SweepNow = saved; resetPeriodicSweepForTest() })
	resetPeriodicSweepForTest()
	h := pricedTx(0x35, 1).Hash.GetBytes()
	putD0(t, h)
	PoolsTx.KeepSolicitedBody(h, now)
	now = now.Add(common.SolicitedBodyWindow + time.Second)

	common.BlockMutex.Lock()
	end := BeginBlockBatch()
	common.BlockMutex.Unlock()
	if _, ran := PeriodicSweep(now); ran {
		t.Fatal("the periodic sweep ran inside an open block batch")
	}
	if !hasD0(h) {
		t.Fatal("a body was swept inside an open block batch")
	}
	common.BlockMutex.Lock()
	blockBatchDepth.Add(-1) // close without the end-of-batch sweep
	common.BlockMutex.Unlock()
	_ = end

	if _, ran := PeriodicSweep(now); !ran || hasD0(h) {
		t.Fatal("the periodic sweep did not delete a body past its window")
	}
	h2 := pricedTx(0x36, 1).Hash.GetBytes()
	putD0(t, h2)
	PoolsTx.KeepSolicitedBody(h2, now.Add(-time.Hour))
	if _, ran := PeriodicSweep(now.Add(PeriodicSweepInterval - time.Second)); ran {
		t.Fatal("the periodic sweep ran twice within its interval")
	}
	if _, ran := PeriodicSweep(now.Add(PeriodicSweepInterval)); !ran {
		t.Fatal("the periodic sweep did not run after its interval")
	}
}
