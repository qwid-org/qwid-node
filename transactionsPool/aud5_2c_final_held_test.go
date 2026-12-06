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
		tp.HoldBodies(hashes[:per], now.Add(time.Second))
	}
	if len(tp.held) != maxHeldBodies() {
		t.Fatalf("%d held, want %d", len(tp.held), maxHeldBodies())
	}
	extra := []common.Hash{{0xFF, 0xFF, 0xFF, 0xFF}}
	tp.HoldBodies(extra, now.Add(time.Second))
	if _, ok := tp.held[[common.HashLength]byte(extra[0])]; ok {
		t.Fatal("a hold beyond the bound was recorded")
	}
	// Expired holds leave at the next sweep (none of them released, so no
	// body to deal with), which makes room.
	saved := SweepNow
	SweepNow = func() time.Time { return now.Add(time.Second) }
	t.Cleanup(func() { SweepNow = saved })
	tp.SweepReleasedBodies()
	tp.HoldBodies(extra, now.Add(2*time.Second))
	if len(tp.held) != 1 {
		t.Fatalf("%d held after the first holds expired, want 1", len(tp.held))
	}
	if escrow := NewTransactionPool(10, 1); func() bool { escrow.HoldBodies(extra, now.Add(time.Second)); return len(escrow.held) != 0 }() {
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

// Carry-over item 1 b: a re-sent block does not renew its hold - the hold
// ends at its FIRST deadline, and an expired hold is not replaced before a
// sweep has dealt with its body.
func TestRenewedHoldExpiresAtItsFirstDeadline(t *testing.T) {
	tp := NewTransactionPool(10, 0)
	now := time.Now()
	hs := heldTestHashes(3, 1)
	first := now.Add(time.Second)
	if !tp.HoldBodies(hs, first) {
		t.Fatal("the first hold was refused")
	}
	tp.HoldBodies(hs, now.Add(time.Hour))
	for _, h := range hs {
		if u := tp.held[[common.HashLength]byte(h)]; !u.Equal(first) {
			t.Fatalf("a re-sent block moved its hold to %v, want the first deadline %v", u, first)
		}
	}
	// Past the first deadline, before any sweep: still not renewable.
	tp.HoldBodies(hs, first.Add(time.Hour))
	if u := tp.held[[common.HashLength]byte(hs[0])]; !u.Equal(first) {
		t.Fatalf("an expired hold was renewed before a sweep: %v", u)
	}
	saved := SweepNow
	SweepNow = func() time.Time { return first.Add(time.Millisecond) }
	t.Cleanup(func() { SweepNow = saved })
	tp.SweepReleasedBodies()
	if len(tp.held) != 0 {
		t.Fatalf("%d expired hold(s) outlived the sweep", len(tp.held))
	}
}

// Carry-over item 1 a: one block never holds more than
// MaxTransactionsPerBlock hashes.
func TestOversizedBlockCreatesNoHold(t *testing.T) {
	tp := NewTransactionPool(10, 0)
	now := time.Now()
	if tp.HoldBodies(heldTestHashes(int(common.MaxTransactionsPerBlock)+1, 2), now.Add(time.Second)) {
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
	until := time.Now().Add(time.Minute)
	per := int(common.MaxTransactionsPerBlock)
	var blocksHeld [][]common.Hash
	for i := 0; len(tp.held)+per <= maxHeldBodies(); i++ {
		b := heldTestHashes(per, byte(10+i))
		if !tp.HoldBodies(b, until) {
			t.Fatalf("block %d refused below the cap", i)
		}
		blocksHeld = append(blocksHeld, b)
	}
	if len(tp.held) != maxHeldBodies() {
		t.Fatalf("setup: %d held, want the cap %d", len(tp.held), maxHeldBodies())
	}
	if !tp.HoldBodies(blocksHeld[0], until.Add(time.Hour)) {
		t.Fatal("a re-seen held block was refused at the full cap")
	}
	if tp.HoldBodies(heldTestHashes(1, 0xEE), until) {
		t.Fatal("a new block was held beyond the cap")
	}
	if len(tp.held) != maxHeldBodies() {
		t.Fatalf("%d held, want the cap %d", len(tp.held), maxHeldBodies())
	}
}
