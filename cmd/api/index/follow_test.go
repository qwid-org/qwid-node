//go:build !qwid256

package index

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// noCredits is a Crediter that decides nothing.
type noCredits struct{}

func (noCredits) OnBlock(*Change, map[[32]byte]node.Location, node.Tip) error { return nil }

var txSerial int64

// mkTx is a distinct plain transfer with its hash set.
func mkTx(t *testing.T, s, r byte, amount int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transfer(s, r, amount)
	txSerial++
	tx.TxParam.Nonce = txSerial
	tx.GasPrice, tx.GasUsage = 10, 21000
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	return tx
}

func newIndexer(t *testing.T, f node.Node, cr Crediter) (*Indexer, Store) {
	t.Helper()
	s := openTemp(t)
	return NewIndexer(f, s, cr), s
}

// drain runs passes until the indexer rests, and returns how many advanced.
func drain(t *testing.T, ix *Indexer) int {
	t.Helper()
	passes, idle := 0, 0
	for i := 0; i < 1000; i++ {
		n, err := ix.Pass()
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			// A pass that only rolled back writes no block either: rest is
			// two idle passes in a row.
			if idle++; idle == 2 {
				return passes
			}
			continue
		}
		idle = 0
		passes++
	}
	t.Fatal("the indexer never came to rest")
	return 0
}

func sameChain(t *testing.T, f *node.Fake, s Store) {
	t.Helper()
	tip, _ := f.Tip()
	_, _, indexed, _ := s.Meta()
	if indexed != tip.Height {
		t.Fatalf("indexed %d, node at %d", indexed, tip.Height)
	}
	for h := int64(0); h <= tip.Height; h++ {
		want, _, _ := f.BlockHash(h)
		got, found, _ := s.BlockHash(h)
		if !found || got != want {
			t.Fatalf("block %d differs from the node's", h)
		}
	}
}

func TestSyncFromGenesis(t *testing.T) {
	f := node.NewFake([32]byte{1})
	var txs []transactionsDefinition.Transaction
	for h := 1; h <= 30; h++ {
		tx := mkTx(t, 1, 2, int64(h))
		txs = append(txs, tx)
		f.AddBlock(tx)
	}
	ix, s := newIndexer(t, f, noCredits{})
	ix.maxBlocks = 16
	if passes := drain(t, ix); passes != 2 {
		t.Fatalf("%d advancing passes, want 2 (31 blocks, 16 a pass)", passes)
	}
	sameChain(t, f, s)
	r, found, _ := s.Tx(txs[6].Hash)
	if !found || r.Height != 7 || r.Index != 0 || r.Amount != 7 || r.Fee != 210000 ||
		r.Kind != KindTransfer || r.State != StateConfirmed || r.Sender != addr(1).ByteValue || len(r.Raw) == 0 {
		t.Fatalf("row %+v", r)
	}
	b, _, _ := s.Block(7)
	if len(b.TxHashes) != 1 || b.TxHashes[0] != txs[6].Hash || b.Time == 0 {
		t.Fatalf("block row %+v", b)
	}
	if indexed, nodeHeight := ix.Lag(); indexed != 30 || nodeHeight != 30 {
		t.Fatal(indexed, nodeHeight)
	}
}

func TestNoAnswerMidPassWritesNothing(t *testing.T) {
	f := node.NewFake([32]byte{1})
	for h := 1; h <= 10; h++ {
		f.AddBlock(mkTx(t, 1, 2, 1), mkTx(t, 1, 2, 2), mkTx(t, 1, 2, 3))
	}
	ix, s := newIndexer(t, f, noCredits{})
	// Blocks 1..6 hold 18 transactions: the 21st read is the 3rd of block 7.
	f.FailAt("Tx", 21, node.ErrNoAnswer)
	n, err := ix.Pass()
	if !errors.Is(err, node.ErrNoAnswer) || n != 7 { // heights 0..6
		t.Fatalf("advanced %d, err %v", n, err)
	}
	if _, _, indexed, _ := s.Meta(); indexed != 6 {
		t.Fatal("indexed", indexed)
	}
	b7, _, _ := f.Block(7)
	for _, h := range b7.TransactionsHashes {
		if _, found, _ := s.Tx(h); found {
			t.Fatal("a transaction of the failed block was written")
		}
	}
	drain(t, ix)
	sameChain(t, f, s)
}

func TestUnplacedTransactionIsNoVerdict(t *testing.T) {
	// The block lists a transaction the node cannot place (a bare TX, or a
	// pool location): nothing is recorded, never "unknown".
	for _, loc := range []node.Location{node.LocUnknown, node.LocMain, node.LocMemEscrow} {
		f := node.NewFake([32]byte{1})
		tx := mkTx(t, 1, 2, 1)
		f.AddBlock(tx)
		f.SetLocation(tx.Hash, loc)
		ix, s := newIndexer(t, f, noCredits{})
		if _, err := ix.Pass(); !errors.Is(err, node.ErrNoAnswer) {
			t.Fatalf("%q: err %v", loc, err)
		}
		if _, found, _ := s.Tx(tx.Hash); found {
			t.Fatalf("%q: recorded", loc)
		}
		if _, _, indexed, _ := s.Meta(); indexed != 0 {
			t.Fatalf("%q: indexed %d", loc, indexed)
		}
	}
}

func TestSeqChangeDiscardsBlock(t *testing.T) {
	f := node.NewFake([32]byte{1})
	f.AddBlock(mkTx(t, 1, 2, 1))
	ix, s := newIndexer(t, f, noCredits{})
	// Tip call 1 opens the pass, call 2 closes block 0, call 3 closes block
	// 1: the sequence moves, at the same height, before it.
	f.OnTip = func(call int) {
		if call == 3 {
			f.BumpSeq(2)
		}
	}
	n, err := ix.Pass()
	if err != nil || n != 1 {
		t.Fatalf("advanced %d, err %v", n, err)
	}
	if _, _, indexed, _ := s.Meta(); indexed != 0 {
		t.Fatal("a block read across a rewind was written")
	}
	f.OnTip = nil
	drain(t, ix)
	sameChain(t, f, s)
}

func TestOddSeqWaits(t *testing.T) {
	f := node.NewFake([32]byte{1})
	f.AddBlock()
	f.BumpSeq(1)
	ix, s := newIndexer(t, f, noCredits{})
	if n, err := ix.Pass(); n != 0 || !errors.Is(err, node.ErrNoAnswer) {
		t.Fatal(n, err)
	}
	if _, _, indexed, _ := s.Meta(); indexed != -1 {
		t.Fatal("written during a rewind")
	}
	f.BumpSeq(1)
	drain(t, ix)
	sameChain(t, f, s)
}

func TestRollbackToCommonAncestor(t *testing.T) {
	f := node.NewFake([32]byte{1})
	var old []transactionsDefinition.Transaction
	for h := 1; h <= 20; h++ {
		tx := mkTx(t, 1, 2, int64(h))
		old = append(old, tx)
		f.AddBlock(tx)
	}
	ix, s := newIndexer(t, f, noCredits{})
	drain(t, ix)
	f.Rewind(16)
	var fresh []transactionsDefinition.Transaction
	for h := 17; h <= 22; h++ {
		tx := mkTx(t, 3, 4, int64(h))
		fresh = append(fresh, tx)
		f.AddBlock(tx)
	}
	drain(t, ix)
	sameChain(t, f, s)
	if _, found, _ := s.Tx(old[18].Hash); found {
		t.Fatal("a transaction of the abandoned branch survived")
	}
	if r, found, _ := s.Tx(old[15].Hash); !found || r.Height != 16 {
		t.Fatal("a transaction at the common ancestor was lost")
	}
	if r, found, _ := s.Tx(fresh[5].Hash); !found || r.Height != 22 {
		t.Fatal("the adopted branch is not indexed")
	}
}

func TestRollbackWhenNodeIsShorter(t *testing.T) {
	f := node.NewFake([32]byte{1})
	for h := 1; h <= 10; h++ {
		f.AddBlock()
	}
	ix, s := newIndexer(t, f, noCredits{})
	drain(t, ix)
	// Only behind, on the same chain: the index waits.
	f.Rewind(7)
	drain(t, ix)
	if _, _, indexed, _ := s.Meta(); indexed != 10 {
		t.Fatal("rolled back to a node that is only behind: indexed", indexed)
	}
	// It grows another block 8: a fork.
	f.AddBlock()
	drain(t, ix)
	sameChain(t, f, s)
}

func TestRewindTooDeep(t *testing.T) {
	f := node.NewFake([32]byte{1})
	for h := 1; h <= 140; h++ {
		f.AddBlock()
	}
	ix, s := newIndexer(t, f, noCredits{})
	drain(t, ix)
	f.Rewind(140 - 129)
	for h := 0; h < 129; h++ {
		f.AddBlock()
	}
	if _, err := ix.Pass(); !errors.Is(err, ErrRewindTooDeep) {
		t.Fatal("want ErrRewindTooDeep, got", err)
	}
	if _, _, indexed, _ := s.Meta(); indexed != 140 {
		t.Fatal("the index was touched")
	}
	// 128 blocks deep is still followed.
	g := node.NewFake([32]byte{1})
	for h := 1; h <= 140; h++ {
		g.AddBlock()
	}
	ix2, s2 := newIndexer(t, g, noCredits{})
	drain(t, ix2)
	g.Rewind(140 - 128)
	for h := 0; h < 128; h++ {
		g.AddBlock()
	}
	drain(t, ix2)
	sameChain(t, g, s2)
}

// wrongParent serves one block with another parent hash, the sequence
// unchanged.
type wrongParent struct {
	*node.Fake
	height int64
}

func (w wrongParent) Block(h int64) (blocks.Block, bool, error) {
	b, found, err := w.Fake.Block(h)
	if h == w.height {
		b.BaseBlock.BaseHeader.PreviousHash[0] ^= 1
	}
	return b, found, err
}

func TestParentMismatchEndsPass(t *testing.T) {
	f := node.NewFake([32]byte{1})
	for h := 1; h <= 5; h++ {
		f.AddBlock()
	}
	ix, s := newIndexer(t, wrongParent{f, 3}, noCredits{})
	n, err := ix.Pass()
	if err != nil || n != 3 { // heights 0, 1, 2
		t.Fatalf("advanced %d, err %v", n, err)
	}
	if _, _, indexed, _ := s.Meta(); indexed != 2 {
		t.Fatal("a block that does not link was written: indexed", indexed)
	}
}

func TestListedHashMustMatchBody(t *testing.T) {
	f := node.NewFake([32]byte{1})
	tx := mkTx(t, 1, 2, 1)
	f.AddBlock(tx)
	other := mkTx(t, 1, 2, 9)
	other.Hash = tx.Hash // the node answers another body under the listed hash
	f.SetTx(other, node.LocConfirmed)
	ix, s := newIndexer(t, f, noCredits{})
	if _, err := ix.Pass(); !errors.Is(err, node.ErrNoAnswer) {
		t.Fatal(err)
	}
	if _, found, _ := s.Tx(tx.Hash); found {
		t.Fatal("recorded a body that does not hash to its listed hash")
	}
}
