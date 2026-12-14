package blocks_test

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"path/filepath"
	"testing"
)

func newAccountParityChain(t *testing.T) *wiredchain.Chain {
	t.Helper()
	logger.InitLogger()
	db := new(database.BlockchainDB)
	backend, err := db.InitPermanent(filepath.Join(t.TempDir(), "chain"))
	if err != nil {
		t.Fatal(err)
	}
	prev, h := database.MainDB, common.GetHeight()
	t.Cleanup(account.SnapshotStateForTest())
	t.Cleanup(func() { backend.Close(); database.MainDB = prev; common.SetHeight(h); blocks.InitStateDB() })
	database.MainDB = backend
	withAttestations3EWired(t)
	return wiredchain.NewSeeded(t)
}

func TestAccountHistoryLeavesStateRootUnchanged(t *testing.T) {
	c := newAccountParityChain(t)
	for i := 0; i < 30; i++ {
		c.Next(t)
	}
	root := wiredchain.StateRootAt(t, c.Tip.GetHeader().Height)
	defer account.TakeWriterForTest()()
	account.AddTransactionsRecipient([common.AddressLength]byte{91}, common.Hash{1})
	after, err := blocks.ComputeStateRoot()
	if err != nil || after != root {
		t.Fatalf("history changed state root: got %x want %x, err %v", after, root, err)
	}
}
