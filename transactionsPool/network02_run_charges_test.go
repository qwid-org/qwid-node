package transactionsPool

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// NETWORK-02: the verified run's bx bodies, verified or provisional, are
// charged to the delegated account whose run header lists them
// (StoreRunBody), at most RunPayerBytes() each; a hash holds one charge.

func withRunPayerBytes(t *testing.T, n int) {
	t.Helper()
	saved := RunPayerBytes
	RunPayerBytes = func() int { return n }
	t.Cleanup(func() { RunPayerBytes = saved })
}

func wantRun(t *testing.T, step string, payer, want int) {
	t.Helper()
	if got := PoolsTx.RunCharged(payer); got != want {
		t.Fatalf("%s: account %d is charged %d bytes for run bodies, want %d", step, payer, got, want)
	}
}

func storeRun(t *testing.T, tx transactionsDefinition.Transaction, payers []int, verified bool) (stored, full bool) {
	t.Helper()
	return storeRunFloor(t, tx, payers, false, verified)
}

// storeRunFloor is storeRun with the floor flag: a configured server's batch.
func storeRunFloor(t *testing.T, tx transactionsDefinition.Transaction, payers []int, floor, verified bool) (stored, full bool) {
	t.Helper()
	stored, full, err := PoolsTx.StoreRunBody(tx, payers, floor, runOrigin, verified, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return stored, full
}

func TestRunBodiesChargedPerAccount(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	a, b, c := storableCopy(0x81, 1), storableCopy(0x82, 1), storableCopy(0x83, 1)
	size := len(a.GetBytes())
	withRunPayerBytes(t, 2*size)

	// Account 3's budget holds two bodies, a verified one and a provisional
	// one alike.
	if stored, _ := storeRun(t, a, []int{3}, true); !stored {
		t.Fatal("a verified run body within its account's budget was not stored")
	}
	if stored, _ := storeRun(t, b, []int{3}, false); !stored {
		t.Fatal("a provisional run body within its account's budget was not stored")
	}
	wantRun(t, "two bodies", 3, 2*size)

	// Full: a third body listed by account 3 alone is not stored and leaves
	// no body and no mark.
	if stored, full := storeRun(t, c, []int{3}, false); stored || !full {
		t.Fatalf("a body past its account's budget: stored %v full %v, want full", stored, full)
	}
	if inD0(c.Hash.GetBytes()) || PoolsTx.IsProvisional(c.Hash.GetBytes()) {
		t.Fatal("a body refused for its account's bytes left a body or a mark")
	}
	// Account 3's full budget does not touch another account's: listed by 3
	// and 5, it is charged to 5, the first listed account with room.
	if stored, _ := storeRun(t, c, []int{3, 5}, false); !stored {
		t.Fatal("account 3's full budget refused a body account 5 also lists")
	}
	wantRun(t, "listed by 3 and 5", 5, size)
	wantRun(t, "listed by 3 and 5", 3, 2*size)
	if PoolsTx.runTotal != 3*size {
		t.Fatalf("run total %d, want %d", PoolsTx.runTotal, 3*size)
	}
}

// One charge per hash, whatever lists it: a run body is not charged again
// to a fallback payer, a fallback body the run takes over stays on its
// fallback payer, and a run body is charged to one listing account only.
func TestRunBodyChargedOnce(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	now := time.Now()
	a, f := storableCopy(0x84, 1), storableCopy(0x85, 1)
	size := len(a.GetBytes())

	if stored, _ := storeRun(t, a, []int{4, 9}, false); !stored {
		t.Fatal("store")
	}
	wantRun(t, "listed by 4 and 9", 4, size)
	wantRun(t, "listed by 4 and 9", 9, 0)
	if stored, _, _ := PoolsTx.StoreFallbackBody(a, []FallbackPayer{{Payer: 4, Slot: [4]byte{1}}}, slotOrigin, false, 10, now); stored {
		t.Fatal("a run body was stored again for a fallback slot")
	}
	if PoolsTx.fallbackByPayer[4] != 0 {
		t.Fatalf("a run body was charged to a fallback payer too (%d bytes)", PoolsTx.fallbackByPayer[4])
	}

	if stored, _, _ := PoolsTx.StoreFallbackBody(f, []FallbackPayer{{Payer: 4, Slot: [4]byte{1}}}, slotOrigin, false, 10, now); !stored {
		t.Fatal("fallback store")
	}
	PoolsTx.RenewSolicitedBodies([]common.Hash{f.Hash}, now, true) // the run takes it over
	if stored, _ := storeRun(t, f, []int{4}, false); stored {
		t.Fatal("a fallback body was stored again for the run")
	}
	wantRun(t, "fallback body taken over", 4, size)
	if want := len(f.GetBytes()); PoolsTx.fallbackByPayer[4] != want {
		t.Fatalf("the fallback body's charge is %d bytes, want %d on its fallback payer", PoolsTx.fallbackByPayer[4], want)
	}
	// Block application drops it (its charge stays until its record goes);
	// the copy the run asks for again stays on that one charge.
	DropProvisionalBody(f.Hash.GetBytes())
	if stored, _, err := PoolsTx.StoreRunBody(storableCopy(0x85, 4), []int{4}, false, fromIP(9), false, now); !stored || err != nil {
		t.Fatalf("the copy after the drop: stored %v err %v", stored, err)
	}
	wantRun(t, "copy of a dropped fallback body", 4, size)
	if want := len(f.GetBytes()); PoolsTx.fallbackByPayer[4] != want || PoolsTx.fallbackTotal != want || PoolsTx.runTotal != size {
		t.Fatalf("after the copy: fallback %d (total %d), run total %d - want %d, %d, %d", PoolsTx.fallbackByPayer[4], PoolsTx.fallbackTotal, PoolsTx.runTotal, want, want, size)
	}
	// Its inclusion returns the charge to the tally that holds it.
	PoolsTx.ForgetSolicitedBodies([]common.Hash{f.Hash})
	if PoolsTx.fallbackByPayer[4] != 0 || PoolsTx.fallbackTotal != 0 || PoolsTx.runTotal != size {
		t.Fatalf("after its inclusion: fallback %d (total %d), run total %d - want 0, 0, %d", PoolsTx.fallbackByPayer[4], PoolsTx.fallbackTotal, PoolsTx.runTotal, size)
	}
}

// Every way a run body leaves returns its charge; a verified copy replacing
// a charged provisional one is stored past the budget; a body block
// application drops keeps its charge until its record goes (as a fallback
// body's does), so the copy asked for again is not charged twice.
func TestRunChargeFollowsTheBody(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	p := storableCopy(0x86, 1)
	size := len(p.GetBytes())
	withRunPayerBytes(t, size)
	if stored, _ := storeRun(t, p, []int{6}, false); !stored {
		t.Fatal("store")
	}
	longer := storableCopy(0x86, 9)
	sig, err := common.GetSignatureFromBytes(make([]byte, 2*common.SignatureLength()+1), common.EmptyAddress())
	if err != nil {
		t.Fatal(err)
	}
	longer.Signature = sig
	if err := PoolsTx.StoreVerifiedBody(longer); err != nil {
		t.Fatal(err)
	}
	if PoolsTx.IsProvisional(p.Hash.GetBytes()) {
		t.Fatal("the verified copy did not replace the provisional body")
	}
	wantRun(t, "verified copy past the budget", 6, len(longer.GetBytes()))
	PoolsTx.ForgetSolicitedBodies([]common.Hash{p.Hash})
	wantRun(t, "included", 6, 0)

	d := storableCopy(0x87, 1)
	if stored, _ := storeRun(t, d, []int{6}, false); !stored {
		t.Fatal("store")
	}
	DropProvisionalBody(d.Hash.GetBytes())
	wantRun(t, "dropped body", 6, size)
	if stored, _, err := PoolsTx.StoreRunBody(storableCopy(0x87, 4), []int{6}, false, fromIP(9), false, time.Now()); err != nil || !stored {
		t.Fatalf("the copy asked for after the drop: stored %v err %v", stored, err)
	}
	wantRun(t, "copy after the drop", 6, size)
	// Dropped again, a verifying copy longer than the budget's room is
	// stored on that charge, never refused.
	DropProvisionalBody(d.Hash.GetBytes())
	verifiedD := storableCopy(0x87, 5)
	verifiedD.Signature = longer.Signature
	if stored, _, err := PoolsTx.StoreRunBody(verifiedD, []int{6}, false, ProvisionalOrigin{}, true, time.Now()); !stored || err != nil {
		t.Fatalf("a verifying copy of a dropped charged body: stored %v err %v", stored, err)
	}
	wantRun(t, "verifying copy after the drop", 6, len(verifiedD.GetBytes()))
	PoolsTx.ForgetSolicitedBodies([]common.Hash{d.Hash})

	// A verifying copy of a provisional body still in D0 replaces it on its
	// charge; a body confirmed under TT is not stored again nor charged.
	r := storableCopy(0x88, 1)
	if stored, _ := storeRun(t, r, []int{6}, false); !stored {
		t.Fatal("store")
	}
	rv := storableCopy(0x88, 6)
	if stored, _ := storeRun(t, rv, []int{6}, true); !stored || PoolsTx.IsProvisional(r.Hash.GetBytes()) {
		t.Fatal("a verifying run copy did not replace the provisional body in D0")
	}
	wantRun(t, "verifying copy over a provisional body", 6, len(rv.GetBytes()))
	PoolsTx.ForgetSolicitedBodies([]common.Hash{r.Hash})
	c := storableCopy(0x89, 1)
	if err := c.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	if stored, full := storeRun(t, c, []int{6}, true); stored || full {
		t.Fatalf("a body confirmed under TT: stored %v full %v, want neither", stored, full)
	}
	wantRun(t, "confirmed body", 6, 0)

	now := time.Now()
	saved := SweepNow
	SweepNow = func() time.Time { return now.Add(common.MaxSolicitedBodyLifetime + time.Second) }
	t.Cleanup(func() { SweepNow = saved })
	PoolsTx.SweepReleasedBodies()
	if inD0(d.Hash.GetBytes()) {
		t.Fatal("the sweep left the expired body")
	}
	wantRun(t, "swept", 6, 0)
}

// A lone validator produces every block of a sync batch: one account's
// budget holds NumberOfHashesInBucket+1 blocks of MaxTransactionsPerBlock
// transactions at the fallback ceiling, each at least a maximal
// transaction's encoding (TestFallbackCeilingCoversMaximalTransaction), and
// nothing more; another account is unaffected.
func TestRunBudgetHoldsOneBatchOfMaximalBlocks(t *testing.T) {
	withMainPool(t)
	if got := RunPayerBytes(); got != 743_505_000 {
		t.Fatalf("RunPayerBytes %d, want 21 x 35,405,000 = 743,505,000 at the default schemes", got)
	}
	n := int(common.MaxTransactionsPerBlock)
	body := fallbackTxOverheadBytes + 1 + max(common.SignatureLength(), common.SignatureLength2())
	priced := max(0, int(common.MaxGasUsagePerBlock)-n*30_000) / 100
	var h [common.HashLength]byte
	charge := func(i, payer, size int) bool {
		binary.BigEndian.PutUint32(h[:], uint32(i))
		h[4] = byte(payer)
		return PoolsTx.setFallbackSizeLocked(h, payer, size, false, true, false)
	}
	PoolsTx.rwmutex.Lock()
	defer PoolsTx.rwmutex.Unlock()
	blocks := int(common.NumberOfHashesInBucket) + 1
	for blk := 0; blk < blocks; blk++ {
		for i := 0; i < n; i++ {
			size := body
			if i == 0 {
				size += priced
			}
			if !charge(blk*n+i, 7, size) {
				t.Fatalf("body %d of block %d of a one-producer batch of %d maximal blocks was refused", i+1, blk+1, blocks)
			}
		}
	}
	if charge(blocks*n, 7, 1) {
		t.Fatal("the account's budget took more than one batch of maximal blocks")
	}
	if !charge(0, 8, body) {
		t.Fatal("another account's run body was refused")
	}
}

// Residual: an account's budget filled with the bodies of its own variant
// headers refuses the bodies of its real block until the sweep removes them
// - common.SolicitedBodyWindow after the last header listing them, never
// later than common.MaxSolicitedBodyLifetime after their first store (plus
// the sweep's period) - as a fallback payer's budget does. Other accounts
// are unaffected.
func TestRunBudgetFullOfVariantBodiesUntilSweep(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	variants := []transactionsDefinition.Transaction{storableCopy(0x91, 1), storableCopy(0x92, 1)}
	real := storableCopy(0x93, 1)
	size := len(real.GetBytes())
	withRunPayerBytes(t, 2*size)
	t0 := time.Now()
	now := t0
	saved := SweepNow
	SweepNow = func() time.Time { return now }
	t.Cleanup(func() { SweepNow = saved })
	hashes := make([]common.Hash, 0, len(variants))
	for _, v := range variants {
		if stored, _, err := PoolsTx.StoreRunBody(v, []int{6}, false, runOrigin, false, now); !stored || err != nil {
			t.Fatalf("variant body: stored %v err %v", stored, err)
		}
		hashes = append(hashes, v.Hash)
	}
	refused := func(step string) {
		t.Helper()
		if stored, full, err := PoolsTx.StoreRunBody(real, []int{6}, false, runOrigin, false, now); stored || !full || err != nil {
			t.Fatalf("%s: the real block's body: stored %v full %v err %v, want refused for account 6's bytes", step, stored, full, err)
		}
	}
	refused("budget full")
	if stored, _, _ := PoolsTx.StoreRunBody(storableCopy(0x94, 1), []int{7}, false, runOrigin, false, now); !stored {
		t.Fatal("account 6's full budget refused account 7's body")
	}
	// The variant headers are served again: their bodies are renewed, up to
	// their lifetime.
	for _, m := range []time.Duration{9, 18, 27} {
		now = t0.Add(m * time.Minute)
		PoolsTx.RenewSolicitedBodies(hashes, now, true)
		PoolsTx.SweepReleasedBodies()
		refused("renewed variants")
	}
	now = t0.Add(common.MaxSolicitedBodyLifetime + time.Second)
	PoolsTx.SweepReleasedBodies()
	wantRun(t, "swept", 6, 0)
	if stored, _, err := PoolsTx.StoreRunBody(real, []int{6}, false, runOrigin, false, now); !stored || err != nil {
		t.Fatalf("after the sweep the real block's body: stored %v err %v", stored, err)
	}
}
