package syncServices

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
)

// runBatch applies blocks at heights 1..n through batchTiming.applyBlock as
// the sh handler does, stopping at the first failure; apply fails at
// failApply and store at failStore (0: never). It returns the batch and the
// height the node is left at (a failed block's reset cannot move it here).
func runBatch(n, failApply, failStore int64) (*batchTiming, int64) {
	timing := &batchTiming{}
	height := int64(0)
	for h := int64(1); h <= n; h++ {
		block := blocks.Block{BaseBlock: blocks.BaseBlock{BaseHeader: blocks.BaseHeader{Height: h}}}
		parent := blocks.Block{BaseBlock: blocks.BaseBlock{BaseHeader: blocks.BaseHeader{Height: h - 1}}}
		applyErr, storeErr := timing.applyBlock(&block, parent, func() error {
			if h == failApply {
				return errors.New("apply failed (a recovered panic)")
			}
			return nil
		}, func() error {
			if h == failStore {
				return errors.New("store failed")
			}
			return nil
		})
		if applyErr != nil || storeErr != nil {
			return timing, height
		}
		height = h
	}
	return timing, height
}

// Audit 2026-12-05 EVM-05: a sync batch stores no snapshot after a block that
// failed to apply or to store, even when the height was left at the last
// applied block; a batch whose blocks all applied stores it.
func TestBatchSnapshotNotStoredAfterAFailedBlock(t *testing.T) {
	timing, height := runBatch(5, 0, 0)
	if height != 5 || !timing.storeSnapshot(height) {
		t.Fatalf("a batch that applied all its blocks does not store its snapshot (height %d)", height)
	}
	timing, height = runBatch(5, 3, 0)
	if height != 2 || timing.applied != 2 {
		t.Fatalf("the batch did not stop at the failed block: height %d, applied %d", height, timing.applied)
	}
	if timing.storeSnapshot(height) {
		t.Fatal("a batch whose block failed to apply stores its snapshot at the unmoved height")
	}
	timing, height = runBatch(5, 0, 4)
	if timing.storeSnapshot(height) {
		t.Fatal("a batch whose block failed to store stores its snapshot at the unmoved height")
	}
	if (&batchTiming{}).storeSnapshot(0) {
		t.Fatal("a batch that applied nothing stores a snapshot")
	}
}
