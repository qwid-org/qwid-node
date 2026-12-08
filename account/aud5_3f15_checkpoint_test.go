package account

import (
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/common"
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
	savedStaking := stakingState
	database.MainDB = pdb
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB = savedDB
		stakingState = savedStaking
	})
	stakingState = [256]StakingAccountsType{}
}

func TestStakingCheckpointUsesCanonicalFamilyKey(t *testing.T) {
	withStakingTestDB(t)
	addr := [20]byte{0x31}
	if err := SetGenesisStake(addr, 7, 1000, 0, 0, 10, true); err != nil {
		t.Fatal(err)
	}
	if err := StoreStakingAccounts(12); err != nil {
		t.Fatal(err)
	}
	key := append(common.StakingAccountsDBPrefix[:], common.GetByteInt64(12)...)
	b, ok, err := database.MainDB.GetOptional(key)
	if err != nil || !ok {
		t.Fatalf("missing staking family at SA+12: %v", err)
	}
	f, err := decodeStakingFamily(b)
	if err != nil || f.entry(7, addr).Stake != 1000 || f.delegated[7].Total != 1000 {
		t.Fatalf("wrong staking snapshot: %v", err)
	}
	if err := database.MainDB.Put(key, b[:len(b)-1]); err != nil {
		t.Fatal(err)
	}
	if err := LoadStakingAccounts(12); err == nil {
		t.Fatal("corrupt staking snapshot loaded")
	}
	if GetStakingEntry(7, addr).Stake != 1000 {
		t.Fatal("failed load changed live stake")
	}
	if err := RemoveStakingAccountsFromDB(12); err != nil || StakingAccountsStoredAtHeight(12) {
		t.Fatalf("staking snapshot survived removal: %v", err)
	}
}
