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

func TestStateRootUnchangedByAPI(t *testing.T) {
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
	c := wiredchain.NewSeeded(t)
	for i := 0; i < 30; i++ {
		c.Next(t)
	}
	root := wiredchain.StateRootAt(t, c.Tip.GetHeader().Height)
	if got := common.Bytes2Hex(root.GetBytes()); got != "a21fe3b4700e55926e46e463434fd189cdc62da5a950cb2bfcd7378690a21dec" {
		t.Fatalf("root %s", got)
	}
}
