package transactionsPool

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// Stage 2C final fix wave, item 9: holds are bounded (anyone can send a
// block that is held) and expire; an expired hold makes room.
func TestHeldBodiesAreBoundedAndExpire(t *testing.T) {
	tp := NewTransactionPool(10, 0)
	now := time.Now()
	hashes := make([]common.Hash, maxHeldBodies())
	for i := range hashes {
		hashes[i][0], hashes[i][1], hashes[i][2] = byte(i>>16), byte(i>>8), byte(i)
	}
	for per := int(common.MaxTransactionsPerBlock); len(hashes) > 0; hashes = hashes[per:] {
		tp.HoldBodies(hashes[:per], now, now.Add(time.Second))
	}
	if len(tp.held) != maxHeldBodies() {
		t.Fatalf("%d held, want %d", len(tp.held), maxHeldBodies())
	}
	extra := []common.Hash{{0xFF, 0xFF, 0xFF, 0xFF}}
	tp.HoldBodies(extra, now, now.Add(time.Second))
	if _, ok := tp.held[[common.HashLength]byte(extra[0])]; ok {
		t.Fatal("a hold beyond the bound was recorded")
	}
	// Expired holds leave at the next sweep (none of them released, so no
	// body to deal with), which makes room.
	saved := SweepNow
	SweepNow = func() time.Time { return now.Add(time.Second) }
	t.Cleanup(func() { SweepNow = saved })
	tp.SweepReleasedBodies()
	tp.HoldBodies(extra, now.Add(time.Second), now.Add(2*time.Second))
	if len(tp.held) != 1 {
		t.Fatalf("%d held after the first holds expired, want 1", len(tp.held))
	}
	if escrow := NewTransactionPool(10, 1); func() bool { escrow.HoldBodies(extra, now, now.Add(time.Second)); return len(escrow.held) != 0 }() {
		t.Fatal("a pool that never releases recorded a hold")
	}
}

func heldTestHashes(n int, tag byte) []common.Hash {
	hs := make([]common.Hash, n)
	for i := range hs {
		hs[i][0], hs[i][1], hs[i][2], hs[i][3] = tag, byte(i>>16), byte(i>>8), byte(i)
	}
	return hs
}

// Carry-over fix round 1 (ruling on I-1): a re-hold may move a hold's
// deadline forward - the same hash legitimately recurs in the next honest
// block when a held block never applied - but never past its FIRST hold plus
// heldBodyMaxLifetime, expired-but-unswept records included; past that bound
// the body goes at the next sweep, whatever is re-sent.
func TestReholdCannotPassFirstHoldPlusLifetime(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	t0 := time.Now()
	now := t0
	saved := SweepNow
	SweepNow = func() time.Time { return now }
	t.Cleanup(func() { SweepNow = saved })
	h := pricedTx(0x41, 1).Hash.GetBytes()
	hs := []common.Hash{common.GetHashFromBytes(h)}
	putD0(t, h)
	PoolsTx.ReleaseForTest(h)
	bound := t0.Add(heldBodyMaxLifetime)
	// A re-sent block every 31 s, each held 45 s past its arrival; the
	// sweep runs in between, after each previous deadline.
	for at := t0; ; at = at.Add(31 * time.Second) {
		want := at.Add(45 * time.Second)
		ok := PoolsTx.HoldBodies(hs, at, want)
		if !want.After(bound) && !ok {
			t.Fatalf("hold at +%v until +%v (inside the bound) reported unprotected", at.Sub(t0), want.Sub(t0))
		}
		if want.After(bound) {
			if ok {
				t.Fatalf("hold at +%v until +%v past the bound reported protected", at.Sub(t0), want.Sub(t0))
			}
			break
		}
		now = at.Add(30 * time.Second)
		PoolsTx.SweepReleasedBodies()
		if !hasD0(h) {
			t.Fatalf("body swept at +%v inside its hold", now.Sub(t0))
		}
	}
	now = bound.Add(-time.Second)
	PoolsTx.SweepReleasedBodies()
	if !hasD0(h) {
		t.Fatal("body swept before the bound")
	}
	// Re-holds right before the bound cannot extend it.
	PoolsTx.HoldBodies(hs, now, now.Add(time.Minute))
	now = bound.Add(time.Second)
	PoolsTx.SweepReleasedBodies()
	if hasD0(h) {
		t.Fatal("re-holds kept the body past its first hold plus heldBodyMaxLifetime")
	}
	if n := PoolsTx.HeldCount(); n != 0 {
		t.Fatalf("%d hold record(s) outlived the sweep that removed the body", n)
	}
}

// Carry-over item 1 a: one block never holds more than
// MaxTransactionsPerBlock hashes.
func TestOversizedBlockCreatesNoHold(t *testing.T) {
	tp := NewTransactionPool(10, 0)
	now := time.Now()
	if tp.HoldBodies(heldTestHashes(int(common.MaxTransactionsPerBlock)+1, 2), now, now.Add(time.Second)) {
		t.Fatal("an oversized block's hold was reported as recorded")
	}
	if len(tp.held) != 0 {
		t.Fatalf("an oversized block created %d hold(s)", len(tp.held))
	}
}

// Carry-over item 1 c/d: at a full cap a new block falls back to the sweep as
// before, but a block whose hashes are already held is not refused.
func TestReseenHeldBlockAtFullCapIsNotRefused(t *testing.T) {
	tp := NewTransactionPool(10, 0)
	now := time.Now()
	until := now.Add(time.Minute)
	per := int(common.MaxTransactionsPerBlock)
	var blocksHeld [][]common.Hash
	for i := 0; len(tp.held)+per <= maxHeldBodies(); i++ {
		b := heldTestHashes(per, byte(10+i))
		if !tp.HoldBodies(b, now, until) {
			t.Fatalf("block %d refused below the cap", i)
		}
		blocksHeld = append(blocksHeld, b)
	}
	if len(tp.held) != maxHeldBodies() {
		t.Fatalf("setup: %d held, want the cap %d", len(tp.held), maxHeldBodies())
	}
	if !tp.HoldBodies(blocksHeld[0], now.Add(time.Second), until.Add(time.Second)) {
		t.Fatal("a re-seen held block was refused at the full cap")
	}
	if tp.HoldBodies(heldTestHashes(1, 0xEE), now, until) {
		t.Fatal("a new block was held beyond the cap")
	}
	if len(tp.held) != maxHeldBodies() {
		t.Fatalf("%d held, want the cap %d", len(tp.held), maxHeldBodies())
	}
}
