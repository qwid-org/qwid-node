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
	tp.HoldBodies(hashes, now, now.Add(time.Second))
	if len(tp.held) != maxHeldBodies() {
		t.Fatalf("%d held, want %d", len(tp.held), maxHeldBodies())
	}
	extra := []common.Hash{{0xFF, 0xFF, 0xFF, 0xFF}}
	tp.HoldBodies(extra, now, now.Add(time.Second))
	if _, ok := tp.held[[common.HashLength]byte(extra[0])]; ok {
		t.Fatal("a hold beyond the bound was recorded")
	}
	tp.HoldBodies(extra, now.Add(time.Second), now.Add(2*time.Second))
	if len(tp.held) != 1 {
		t.Fatalf("%d held after the first holds expired, want 1", len(tp.held))
	}
	if escrow := NewTransactionPool(10, 1); func() bool { escrow.HoldBodies(extra, now, now.Add(time.Second)); return len(escrow.held) != 0 }() {
		t.Fatal("a pool that never releases recorded a hold")
	}
}
