package transactionsPool

import (
	"sync"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// AUD5-3A-7 (design section 6, CRYPTOIMPL-03): a requested sync body that
// failed Verify when it arrived is PROVISIONAL. The marks are bounded by the
// caller's limit and leave with the body's solicited record - at inclusion
// (ForgetSolicitedBodies) or at the sweep of an expired record - or when a
// verifying copy replaces the body (StoreVerifiedBody).

func provisionalHash(marker byte) []byte { return pricedTx(marker, 1).Hash.GetBytes() }

var (
	runOrigin  = ProvisionalOrigin{Supplier: [4]byte{198, 51, 100, 1}}
	slotOrigin = ProvisionalOrigin{FromSlot: true, Supplier: [4]byte{198, 51, 100, 2}}
)

// withRunShare sets the run's share of the provisional marks for one test.
func withRunShare(t *testing.T, n int) {
	t.Helper()
	saved := ProvisionalRunShare
	ProvisionalRunShare = func() int { return n }
	t.Cleanup(func() { ProvisionalRunShare = saved })
}

// TestProvisionalBound (fix round 1, review Important 1): the run and the
// fallback slots have separate shares; a full slot share never refuses a run
// mark, a full run share never refuses a slot mark.
func TestProvisionalBound(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	withRunShare(t, 2)
	if got := ProvisionalRunShare(); got != 2 {
		t.Fatal("run share override")
	}
	a, b, c, d, e, f := provisionalHash(0x71), provisionalHash(0x72), provisionalHash(0x73), provisionalHash(0x74), provisionalHash(0x77), provisionalHash(0x78)
	// The slot share full.
	for _, h := range [][]byte{c, d} {
		if !PoolsTx.MarkProvisional(h, slotOrigin, 2) {
			t.Fatalf("slot mark %x refused below the slot limit", h[:2])
		}
	}
	if PoolsTx.MarkProvisional(e, slotOrigin, 2) {
		t.Fatal("a third slot mark was taken past the slot limit 2")
	}
	// ... the run still marks up to its own share.
	for _, h := range [][]byte{a, b} {
		if !PoolsTx.MarkProvisional(h, runOrigin, 2) {
			t.Fatalf("a run mark was refused while only the slot share was full")
		}
	}
	if PoolsTx.MarkProvisional(f, runOrigin, 2) {
		t.Fatal("a third run mark was taken past the run share 2")
	}
	if !PoolsTx.MarkProvisional(a, runOrigin, 2) {
		t.Fatal("a hash already marked was refused at the limit")
	}
	if run, slot := PoolsTx.ProvisionalShares(); run != 2 || slot != 2 {
		t.Fatalf("shares run %d slot %d, want 2 and 2", run, slot)
	}
	if sup, ok := PoolsTx.ProvisionalSupplier(c); !ok || sup != slotOrigin.Supplier {
		t.Fatalf("supplier %v %v, want the slot frame's source", sup, ok)
	}

	// A slot body the run takes over stays in the slot share while the run's
	// is full - no refusal, no drop - and moves once it has room.
	now := time.Now()
	PoolsTx.KeepSlotSolicitedBody(c, now, [4]byte{1})
	PoolsTx.KeepSolicitedBody(c, now)
	if run, slot := PoolsTx.ProvisionalShares(); run != 2 || slot != 2 || !PoolsTx.IsProvisional(c) {
		t.Fatalf("a takeover with the run share full moved or dropped the mark: run %d slot %d", run, slot)
	}
	if err := PoolsTx.StoreVerifiedBody(pricedTx(0x71, 1)); err != nil { // a: a verifying copy
		t.Fatal(err)
	}
	if PoolsTx.IsProvisional(a) {
		t.Fatal("StoreVerifiedBody did not end the provisional state")
	}
	PoolsTx.RenewSolicitedBodies([]common.Hash{common.GetHashFromBytes(c)}, now, true)
	if run, slot := PoolsTx.ProvisionalShares(); run != 2 || slot != 1 {
		t.Fatalf("a run takeover with room left the mark in the slot share: run %d slot %d", run, slot)
	}
	wantRunMarksCounted(t)
	if !PoolsTx.MarkProvisional(e, slotOrigin, 2) {
		t.Fatal("the slot place freed by the takeover was not usable")
	}

	// Inclusion: the mark goes, also one no solicited record was seeded for
	// (fix round 1, review test 6a).
	PoolsTx.ForgetSolicitedBodies([]common.Hash{common.GetHashFromBytes(d)})
	if PoolsTx.IsProvisional(d) {
		t.Fatal("ForgetSolicitedBodies left a mark that had no solicited record")
	}
	saved := SweepNow
	SweepNow = func() time.Time { return now }
	t.Cleanup(func() { SweepNow = saved })
	PoolsTx.KeepSolicitedBody(b, now)
	PoolsTx.ForgetSolicitedBodies([]common.Hash{common.GetHashFromBytes(b)})
	if PoolsTx.IsProvisional(b) {
		t.Fatal("ForgetSolicitedBodies left the provisional mark")
	}

	// The sweep of an expired solicited record: mark and body go.
	putD0(t, c)
	now = now.Add(common.SolicitedBodyWindow - time.Second)
	PoolsTx.SweepReleasedBodies()
	if !PoolsTx.IsProvisional(c) || !hasD0(c) {
		t.Fatal("the sweep took a provisional body inside its window")
	}
	now = now.Add(2 * time.Second)
	PoolsTx.SweepReleasedBodies()
	if PoolsTx.IsProvisional(c) || hasD0(c) {
		t.Fatalf("after the window: mark %v, body %v", PoolsTx.IsProvisional(c), hasD0(c))
	}
	if run, slot := PoolsTx.ProvisionalShares(); run != 0 || slot != 1 { // e, never solicited here
		t.Fatalf("shares run %d slot %d left, want 0 and 1", run, slot)
	}
	wantRunMarksCounted(t)
	// The other pools keep none.
	if PoolTxEscrow.MarkProvisional(a, runOrigin, 3) {
		t.Fatal("the escrow pool took a provisional mark")
	}
}

// storableCopy is a decodable transaction of hash marker; copies with
// another tag differ only in their signature bytes, outside the hash.
func storableCopy(marker, tag byte) transactionsDefinition.Transaction {
	tx := buildEscrowTx(marker)
	b := make([]byte, common.SignatureLength()+1)
	b[1] = tag
	tx.Signature, _ = common.GetSignatureFromBytes(b, common.EmptyAddress())
	return tx
}

func copyTag(tx transactionsDefinition.Transaction) byte { return tx.GetSignature().GetBytes()[1] }

// Fix round 1 item 4: the first stored copy stands - a provisional body is
// never overwritten by another unverified copy; a verifying copy replaces it.
func TestFirstProvisionalCopyStands(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	first := storableCopy(0x79, 1)
	second := storableCopy(0x79, 7) // other bytes, same hash
	if stored, full, err := PoolsTx.StoreProvisionalBody(first, runOrigin, 10); !stored || full || err != nil {
		t.Fatalf("first copy: stored %v full %v err %v", stored, full, err)
	}
	if stored, full, err := PoolsTx.StoreProvisionalBody(second, slotOrigin, 10); stored || full || err != nil {
		t.Fatalf("second copy over a provisional body: stored %v full %v err %v", stored, full, err)
	}
	got, prov, err := PoolsTx.LoadBody(first.Hash.GetBytes())
	if err != nil || !prov || copyTag(got) != 1 {
		t.Fatalf("D0 holds copy %v (provisional %v, %v), want the first copy", got.GetSignature().GetBytes()[:2], prov, err)
	}
	if sup, _ := PoolsTx.ProvisionalSupplier(first.Hash.GetBytes()); sup != runOrigin.Supplier {
		t.Fatal("a refused copy changed the supplier")
	}
	verified := storableCopy(0x79, 9)
	if err := PoolsTx.StoreVerifiedBody(verified); err != nil {
		t.Fatal(err)
	}
	got, prov, err = PoolsTx.LoadBody(first.Hash.GetBytes())
	if err != nil || prov || copyTag(got) != 9 {
		t.Fatalf("after a verifying copy: provisional %v err %v", prov, err)
	}
	// After block application dropped the body the mark is reused, with the
	// new supplier.
	h2 := storableCopy(0x7A, 1)
	if stored, _, _ := PoolsTx.StoreProvisionalBody(h2, runOrigin, 10); !stored {
		t.Fatal("store")
	}
	DropProvisionalBody(h2.Hash.GetBytes())
	if stored, _, _ := PoolsTx.StoreProvisionalBody(h2, slotOrigin, 10); !stored {
		t.Fatal("a re-requested copy after the drop was not stored")
	}
	if sup, _ := PoolsTx.ProvisionalSupplier(h2.Hash.GetBytes()); sup != slotOrigin.Supplier {
		t.Fatal("the re-supplied body kept the old supplier")
	}
	if run, slot := PoolsTx.ProvisionalShares(); run != 1 || slot != 0 {
		t.Fatalf("shares run %d slot %d: a reused run mark changed share", run, slot)
	}
}

// Fix round 1 item 3: with stores, drops and loads racing, LoadBody's
// provisional answer is always the loaded bytes' own: never a verified
// body reported provisional... and, what matters, never a provisional body
// reported verified (it would be served and its failure ban-counted). Run
// with -race.
func TestLoadBodyAgreesWithItsMark(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	good := storableCopy(0x7B, 1)
	bad := storableCopy(0x7B, 5)
	h := good.Hash.GetBytes()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	run := func(f func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					f()
				}
			}
		}()
	}
	run(func() { _, _, _ = PoolsTx.StoreProvisionalBody(bad, runOrigin, 10) })
	run(func() { DropProvisionalBody(h) })
	run(func() { _ = PoolsTx.StoreVerifiedBody(good) })
	run(func() { // a body leaving D0 another way (sweep of a released entry)
		_ = transactionsDefinition.RemoveTransactionFromDBbyHash(common.TransactionPoolHashesDBPrefix[:], h)
	})
	loads, provisional, verified := 0, 0, 0
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && (provisional < 300 || verified < 300) {
		got, prov, err := PoolsTx.LoadBody(h)
		if err != nil {
			continue
		}
		loads++
		if prov {
			provisional++
			if copyTag(got) != 5 {
				close(stop)
				wg.Wait()
				t.Fatal("a verified body was reported provisional")
			}
		} else {
			verified++
			if copyTag(got) != 1 {
				close(stop)
				wg.Wait()
				t.Fatal("a provisional body was reported verified")
			}
		}
	}
	close(stop)
	wg.Wait()
	t.Logf("%d loads: %d provisional, %d verified", loads, provisional, verified)
	if provisional == 0 || verified == 0 {
		t.Fatalf("the race never showed both states (%d provisional, %d verified)", provisional, verified)
	}
}

func TestDropProvisionalBodyNoBanNoBT(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	h := provisionalHash(0x75)
	putD0(t, h)
	PoolsTx.KeepSolicitedBody(h, time.Now())
	if !PoolsTx.MarkProvisional(h, runOrigin, 10) {
		t.Fatal("mark refused")
	}
	DropProvisionalBody(h)
	if hasD0(h) {
		t.Fatal("the provisional body is still in D0")
	}
	if transactionsDefinition.CheckFromDBPoolTx(common.BadTransactionDBPrefix[:], h) {
		t.Fatal("the dropped provisional body was copied to the bad-transaction DB")
	}
	for name, p := range map[string]*TransactionPool{"main": PoolsTx, "escrow": PoolTxEscrow, "multisig": PoolTxMultiSign} {
		if n := p.BanCount(h); n != 0 {
			t.Fatalf("the %s pool ban-counted the hash %d time(s)", name, n)
		}
	}
	// The mark stays until its solicited record goes: the bad-DB fallback
	// and the sync re-request still know the hash.
	if !PoolsTx.IsProvisional(h) {
		t.Fatal("dropping the body ended the provisional mark")
	}

	// A body that is not (or no longer) provisional is not the drop's.
	g := provisionalHash(0x76)
	putD0(t, g)
	DropProvisionalBody(g)
	if !hasD0(g) {
		t.Fatal("DropProvisionalBody deleted a body that is not provisional")
	}
}

// A provisional copy is never stored for a confirmed transaction: commit
// moves the body D0 -> TT and only then forgets the mark, so a bx frame that
// checked TT just before the commit must not leave an unverified body in D0
// once the mark is gone.
func TestProvisionalBodyRefusedOnceConfirmed(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	tx := storableCopy(0x7C, 3)
	if err := tx.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	if stored, full, err := PoolsTx.StoreProvisionalBody(tx, runOrigin, 10); stored || full || err != nil {
		t.Fatalf("a confirmed transaction's copy: stored %v full %v err %v", stored, full, err)
	}
	if hasD0(tx.Hash.GetBytes()) || PoolsTx.IsProvisional(tx.Hash.GetBytes()) {
		t.Fatal("a provisional body was stored for a confirmed transaction")
	}
}
