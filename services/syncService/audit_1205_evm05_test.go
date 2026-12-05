package syncServices

import "testing"

// Audit 2026-12-05 EVM-05: a sync batch stores no snapshot after a block that
// failed to apply, even when the reset left the height at the last applied
// block (no restorable snapshot to rewind to).
func TestBatchSnapshotNotStoredAfterAFailedBlock(t *testing.T) {
	if storeBatchSnapshot(3, true, 10, 10) {
		t.Fatal("a batch with a failed block stores its snapshot at the unmoved height")
	}
	if !storeBatchSnapshot(3, false, 10, 10) {
		t.Fatal("a batch that applied its blocks does not store its snapshot")
	}
	if storeBatchSnapshot(0, false, 10, 10) {
		t.Fatal("a batch that applied nothing stores a snapshot")
	}
	if storeBatchSnapshot(3, false, 8, 10) {
		t.Fatal("a batch stores a snapshot at a height that is not its last block's")
	}
}
