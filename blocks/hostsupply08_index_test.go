package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// indexTestBlock gives height h a block index entry when it has none: a
// persist point names the block stored at its height (HOSTSUPPLY-08), and a
// node stores the block first. For tests that persist a state without a
// block.
func indexTestBlock(t testing.TB, h int64) {
	t.Helper()
	key := append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(h)...)
	if _, found, err := database.MainDB.GetOptional(key); err != nil || found {
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	hash := common.EmptyHash()
	copy(hash[:], common.GetByteInt64(h))
	hash[31] = 0xB0
	if err := database.MainDB.Put(key, hash.GetBytes()); err != nil {
		t.Fatal(err)
	}
}
