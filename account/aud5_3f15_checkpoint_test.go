package account

import (
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/database"
)

// withStakingTestDB installs a fresh RocksDB as database.MainDB and resets the
// in-memory staking shards, restoring both on cleanup.
func withStakingTestDB(t *testing.T) {
	t.Helper()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB := database.MainDB
	restore := SnapshotStateForTest()
	database.MainDB = pdb
	t.Cleanup(func() { pdb.Close(); database.MainDB = savedDB; restore() })
	ResetStakingForTest()
}
