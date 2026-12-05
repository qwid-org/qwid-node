package serverrpc

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Audit 2026-12-04, new issue 1 (D0 leak): a cancelled pool transaction left
// its D0 body behind for good. CNCL now drops it, and the sweep after the
// next block deletes the body; a refused cancellation keeps both.
func TestCancelledTransactionBodyIsSwept(t *testing.T) {
	logger.InitLogger()
	withEmptyPools(t)
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB := database.MainDB
	database.MainDB = pdb
	t.Cleanup(func() { pdb.Close(); database.MainDB = savedDB })

	owner, stranger := addressEndingIn(41), addressEndingIn(42)
	tx := txFrom(owner, 41)
	transactionsPool.PoolsTx.AddTransaction(tx, tx.Hash)
	key := append(append([]byte{}, common.TransactionPoolHashesDBPrefix[:]...), tx.Hash.GetBytes()...)
	if err := database.MainDB.Put(key, []byte{1}); err != nil {
		t.Fatal(err)
	}
	stored := func() bool { ok, err := database.MainDB.IsKey(key); return err == nil && ok }

	reply := []byte{}
	handleCNCL(append(stranger.GetBytes(), tx.Hash.GetBytes()...), &reply)
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if !strings.Contains(string(reply), "not the owner") || !stored() {
		t.Fatalf("a refused cancellation (%q) lost the body", reply)
	}

	handleCNCL(append(owner.GetBytes(), tx.Hash.GetBytes()...), &reply)
	if !strings.Contains(string(reply), "cancelled") {
		t.Fatalf("the owner's cancellation was answered %q", reply)
	}
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if stored() {
		t.Error("the cancelled transaction's D0 body was kept")
	}
}
