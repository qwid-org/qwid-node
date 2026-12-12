package syncServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
)

// forkTooDeep refuses a competing block whose common ancestor is within
// MaxForkRewindDepth of our tip but more than that far below the old tip of
// a live kept-suffix record. Without the record the same block is allowed.
func TestForkTooDeepUsesKeptSuffixOldTip(t *testing.T) {
	logger.InitLogger()
	withTempDB(t)

	const tip = int64(5000)
	// ancestor = tip - MaxForkRewindDepth, so the block is not too deep
	// against our tip alone.
	index := tip - common.MaxForkRewindDepth + 1
	if forkTooDeep(index, tip) {
		t.Fatalf("fork block %d is within %d of tip %d and was refused", index, common.MaxForkRewindDepth, tip)
	}

	old := tip + common.MaxForkRewindDepth
	writeKeptOldTip(t, old)
	if !forkTooDeep(index, tip) {
		t.Fatalf("fork block %d is within %d of tip %d but more than %d below kept old tip %d, and was not refused",
			index, common.MaxForkRewindDepth, tip, common.MaxForkRewindDepth, old)
	}

	// A record that cannot be read does not tighten the bound.
	key := append(common.KeptSuffixDBPrefix[:], []byte("META")...)
	if err := database.MainDB.Put(key, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if forkTooDeep(index, tip) {
		t.Fatal("an unreadable kept record tightened the fork bound")
	}
}

// writeKeptOldTip stores a kept-suffix record whose old tip is oldTip.
// The layout matches services.keptSuffixMeta.
func writeKeptOldTip(t *testing.T, oldTip int64) {
	t.Helper()
	var b []byte
	put := func(v int64) { b = append(b, common.GetByteInt64(v)...) }
	put(0) // ForkParent
	b = append(b, make([]byte, common.HashLength)...)
	put(oldTip) // OldTip
	put(oldTip) // Required
	b = append(b, make([]byte, common.HashLength)...)
	put(1) // ForkHeight
	put(0) // Progress
	put(0) // ProgressAt
	b = append(b, 0)
	key := append(common.KeptSuffixDBPrefix[:], []byte("META")...)
	if err := database.MainDB.Put(key, b); err != nil {
		t.Fatal(err)
	}
}
