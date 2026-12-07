package common

import "testing"

// TestRetentionCoversRewindsWithPersistGap (stage 2D fix round 1, item 4): a
// rewind to depth d lands on the persist point at or below tip-d, which may
// lie MaxBlocksBetweenPersistPoints lower; the window must cover that too.
func TestRetentionCoversRewindsWithPersistGap(t *testing.T) {
	savedR, savedF := SnapshotRetentionBlocks, MaxForkRewindDepth
	t.Cleanup(func() { SnapshotRetentionBlocks, MaxForkRewindDepth = savedR, savedF })
	if MaxBlocksBetweenPersistPoints() != NumberOfHashesInBucket+1 {
		t.Fatalf("persist gap %d, want NumberOfHashesInBucket+1 = %d", MaxBlocksBetweenPersistPoints(), NumberOfHashesInBucket+1)
	}
	if err := CheckRetentionCoversRewinds(); err != nil {
		t.Fatalf("the shipped values: %v", err)
	}
	need := max(MaxForkRewindDepth, MaxStartupRewind) + MaxBlocksBetweenPersistPoints()
	SnapshotRetentionBlocks = need
	if err := CheckRetentionCoversRewinds(); err != nil {
		t.Fatalf("a window of exactly depth + gap (%d): %v", need, err)
	}
	SnapshotRetentionBlocks = need - 1
	if CheckRetentionCoversRewinds() == nil {
		t.Fatalf("a window of depth + gap - 1 (%d) was accepted", need-1)
	}
	SnapshotRetentionBlocks = max(MaxForkRewindDepth, MaxStartupRewind)
	if CheckRetentionCoversRewinds() == nil {
		t.Fatal("a window of the bare rewind depth, without the persist gap, was accepted")
	}
}
