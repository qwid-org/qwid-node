package blocks_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// R2-NETWORK-02 / R4-STATE-03 (fix plan 03): block application writes a
// state-root mismatch dump only for a producer that passes the operator and
// eligibility rules, and never rewrites a dump.

// dumpChain is wiredchain.New on a temporary database, with HOME (where the
// mismatch dumps go) a temporary directory and no dump of this process
// remembered. It returns the chain and the dump directory.
func dumpChain(t *testing.T) (*wiredchain.Chain, string) {
	t.Helper()
	logger.InitLogger()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Fatalf("RocksDB unavailable: %v", err)
	}
	saved, savedHeight := database.MainDB, common.GetHeight()
	database.MainDB = pdb
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB = saved
		common.SetHeight(savedHeight)
		blocks.InitStateDB()
	})
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("QWID_STATE_DUMP_DIR", "")
	blocks.ResetMismatchDumpsForTest(t)
	return wiredchain.New(t), filepath.Join(home, ".qwid", "logs")
}

func mismatchDumps(t *testing.T, dir string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(dir, "state-*-mismatch.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestMismatchDumpOnlyForEligibleProducer: a block declaring another state
// root, signed by a registered key that operates nothing, fails application
// at the state root and writes no dump; the same block from the eligible
// producer writes exactly one.
func TestMismatchDumpOnlyForEligibleProducer(t *testing.T) {
	c, dir := dumpChain(t)
	apply := func(bl blocks.Block) error {
		tree, err := transactionsPool.BuildMerkleTree(bl.GetHeader().Height, [][]byte{}, transactionsPool.GlobalMerkleTree.DB)
		if err != nil {
			t.Fatal(err)
		}
		defer tree.Destroy()
		return blocks.CheckBlockAndTransferFunds(&bl, c.Tip, tree, true)
	}

	stranger := c.Seal(t, c.Tip)
	stranger.BaseBlock.BaseHeader.StateRoot = common.Hash{0xD1}
	stranger.BaseBlock.BaseHeader.OperatorAccount = c.X.Addr
	wiredchain.ResealBy(t, &stranger, c.X)
	if err := apply(stranger); !errors.Is(err, blocks.ErrStateRootMismatch) {
		t.Fatalf("stranger's block: %v, want a state-root mismatch", err)
	}
	if got := mismatchDumps(t, dir); len(got) != 0 {
		t.Errorf("a stake-less key's block wrote %v", got)
	}

	eligible := c.Seal(t, c.Tip)
	eligible.BaseBlock.BaseHeader.StateRoot = common.Hash{0xD1}
	c.Reseal(t, &eligible)
	if err := apply(eligible); !errors.Is(err, blocks.ErrStateRootMismatch) {
		t.Fatalf("eligible producer's block: %v, want a state-root mismatch", err)
	}
	if got := mismatchDumps(t, dir); len(got) != 1 {
		t.Errorf("the eligible producer's block left %d dump(s) %v, want 1", len(got), got)
	}
}

// TestMismatchDumpNeverRewritten: mismatches at heights h+1, h+2, h+1, h+2
// leave two files, each written once - the second round writes nothing.
func TestMismatchDumpNeverRewritten(t *testing.T) {
	c, dir := dumpChain(t)
	h := c.Tip.GetHeader().Height
	at := func(height int64) {
		bad := blocks.Block{BaseBlock: blocks.BaseBlock{BaseHeader: blocks.BaseHeader{Height: height}}}
		if err := blocks.VerifyStateRoot(bad); !errors.Is(err, blocks.ErrStateRootMismatch) {
			t.Fatalf("height %d: %v, want a state-root mismatch", height, err)
		}
	}
	at(h + 1)
	at(h + 2)
	if got := mismatchDumps(t, dir); len(got) != 1 {
		t.Fatalf("dumps during cooldown: %v, want 1", got)
	}
	blocks.ElapseMismatchIntervalForTest()
	at(h + 2)
	files := mismatchDumps(t, dir)
	if len(files) != 2 {
		t.Fatalf("dumps %v, want 2", files)
	}
	const marker = "\nfixplan03 marker\n"
	for _, f := range files {
		fh, err := os.OpenFile(f, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fh.WriteString(marker); err != nil {
			t.Fatal(err)
		}
		fh.Close()
	}
	blocks.ElapseMismatchIntervalForTest()
	at(h + 1)
	at(h + 2)
	if got := mismatchDumps(t, dir); len(got) != 2 {
		t.Errorf("dumps %v after the second round, want the same 2", got)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if len(b) < len(marker) || string(b[len(b)-len(marker):]) != marker {
			t.Errorf("%s was rewritten", filepath.Base(f))
		}
	}
}
