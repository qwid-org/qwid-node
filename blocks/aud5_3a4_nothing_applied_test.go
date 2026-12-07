package blocks_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// AUD5-3A-4 (design section 2, X-4): CheckBlockAndTransferFunds reports
// whether a failure came before its first state change - the header
// signature and the state root - or after it. Only the latter may stop the
// node when the reset to the parent is then refused.
func TestNothingAppliedBoundary(t *testing.T) {
	logger.InitLogger()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	saved, savedHeight := database.MainDB, common.GetHeight()
	database.MainDB = pdb
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB = saved
		common.SetHeight(savedHeight)
		blocks.InitStateDB()
	})
	c := wiredchain.New(t)
	parent := c.Tip

	if blocks.StateChanged(nil) {
		t.Fatal("StateChanged(nil) is true")
	}
	if !blocks.StateChanged(fmt.Errorf("any other error")) {
		t.Fatal("an error with no mark counts as nothing applied")
	}

	apply := func(bl blocks.Block) error {
		tree, err := transactionsPool.BuildMerkleTree(bl.GetHeader().Height, [][]byte{}, transactionsPool.GlobalMerkleTree.DB)
		if err != nil {
			t.Fatal(err)
		}
		defer tree.Destroy()
		return blocks.CheckBlockAndTransferFunds(&bl, parent, tree, true)
	}

	// Sealed first: Seal moves the fixture's RANDAO commitment, and only
	// this block gets past the checks that read it.
	badSupply := c.Seal(t, parent)
	badSig := c.Seal(t, parent)
	sig := badSig.BaseBlock.BaseHeader.Signature.GetBytes()
	sig[len(sig)/2] ^= 0xFF
	s, err := common.GetSignatureFromBytes(sig, c.Op.Addr)
	if err != nil {
		t.Fatal(err)
	}
	badSig.BaseBlock.BaseHeader.Signature = s
	err = apply(badSig)
	if err == nil || !errors.Is(err, blocks.ErrNothingApplied) || blocks.StateChanged(err) {
		t.Fatalf("bad header signature: %v (StateChanged %v)", err, blocks.StateChanged(err))
	}

	badRoot := c.Seal(t, parent)
	badRoot.BaseBlock.BaseHeader.StateRoot = common.GetHashFromBytes(make([]byte, 32))
	c.Reseal(t, &badRoot)
	err = apply(badRoot)
	if err == nil || !errors.Is(err, blocks.ErrNothingApplied) || blocks.StateChanged(err) {
		t.Fatalf("wrong state root: %v (StateChanged %v)", err, blocks.StateChanged(err))
	}

	badSupply.BaseBlock.Supply++
	c.Reseal(t, &badSupply)
	err = apply(badSupply)
	if err == nil || !strings.Contains(err.Error(), "block supply checking fails") || !blocks.StateChanged(err) || errors.Is(err, blocks.ErrNothingApplied) {
		t.Fatalf("supply failure after the smart contracts: %v (StateChanged %v)", err, blocks.StateChanged(err))
	}
}
