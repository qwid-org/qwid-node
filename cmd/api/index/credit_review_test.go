//go:build !qwid256

package index

import (
	"testing"

	"github.com/qwid-org/qwid-node/cmd/api/node"
)

// The node shows a block's effects (pool removals, void markers, a settled
// location) before it publishes that block's height: a read between two TIPS
// reads at height h can already hold block h+1, which may still fail.

func (c *chain) waiting() []Waiting {
	c.t.Helper()
	w, err := c.s.WaitingAfter([32]byte{}, 100)
	if err != nil {
		c.t.Fatal(err)
	}
	return w
}

func TestVoidOfABlockNotIndexedWaits(t *testing.T) {
	c := newChain(t)
	c.blocks(2)
	tx := mkTx(t, escrowSender, payee, 70)
	c.f.SetLocation(tx.Hash, node.LocConfEscrow)
	c.block(tx) // 3
	c.sync()
	// Block 4 is published; the node is applying block 5, which cancels it.
	c.blocks(1)
	c.f.SetLocation(tx.Hash, node.LocCancelled)
	c.f.SetVoid(tx.Hash, 5)
	c.sync()
	if r := c.row(tx); r.State != StateHeld {
		t.Fatalf("cancelled by a block the index does not hold: %+v", r)
	}
	// Block 5 failed; the transfer is held as before and settles later.
	c.f.SetLocation(tx.Hash, node.LocConfEscrow)
	c.blocks(4) // 5..8
	c.sync()
	if len(c.waiting()) != 1 {
		t.Fatal("the transfer is no longer watched")
	}
	c.f.SetLocation(tx.Hash, node.LocConfirmed)
	c.f.SetCredit(tx.Hash, node.Credit{Settled: 8, SettledTime: 1, Included: 3, IncludedTime: 1})
	c.blocks(1)
	c.sync()
	c.wantCredits([2]int64{8, 70})
}

func TestVoidTakesItsBlocksHeight(t *testing.T) {
	c := newChain(t)
	c.blocks(2)
	tx := mkTx(t, escrowSender, payee, 70)
	c.f.SetLocation(tx.Hash, node.LocConfEscrow)
	c.block(tx) // 3
	c.sync()
	c.f.SetLocation(tx.Hash, node.LocCancelled)
	c.block(cancellation(t, tx)) // 4: the void's block
	c.blocks(3)                  // 7
	c.sync()
	if r := c.row(tx); r.State != StateCancelled || r.DecidedAt != 4 {
		t.Fatalf("%+v", r)
	}
	// A fork below the cancellation opens it again.
	c.f.Rewind(3)
	c.f.SetLocation(tx.Hash, node.LocConfEscrow)
	c.blocks(2)
	c.sync()
	if r := c.row(tx); r.State != StateHeld || r.DecidedAt != -1 || len(c.waiting()) != 1 {
		t.Fatalf("after the fork: %+v", r)
	}
}

func TestMultisigSettledByABlockNotIndexedWaits(t *testing.T) {
	c := newChain(t)
	c.blocks(9)
	tx := mkTx(t, multiSender, payee, 70)
	c.f.SetLocation(tx.Hash, node.LocConfMulti)
	c.block(tx)                  // 10
	c.block(approval(t, 21, tx)) // 11: one of two
	// The node is applying block 12, whose approval settles it.
	c.f.SetLocation(tx.Hash, node.LocConfirmed)
	c.sync()
	c.wantCredits() // never at 11, the earlier approval's block
	// Block 12 failed; another block 12 comes without the approval.
	c.f.SetLocation(tx.Hash, node.LocConfMulti)
	c.blocks(3) // 12..14
	c.sync()
	c.wantCredits()
	if r := c.row(tx); r.State != StateHeld {
		t.Fatalf("%+v", r)
	}
	c.f.SetLocation(tx.Hash, node.LocConfirmed)
	c.block(approval(t, 22, tx)) // 15
	c.sync()
	c.wantCredits()
	c.blocks(1) // decided once the index is past the node's height of that read
	c.sync()
	c.wantCredits([2]int64{15, 70})
}

func TestDeferredDecisionDoesNotSurviveAForkAboveTheIndex(t *testing.T) {
	c := newChain(t)
	c.blocks(9)
	tx := mkTx(t, multiSender, payee, 70)
	c.block(tx)                  // 10: reads confirmed when indexed
	c.block(approval(t, 21, tx)) // 11
	c.block(approval(t, 22, tx)) // 12: settled here on this branch
	c.blocks(8)                  // tip 20
	c.ix.maxBlocks = 11          // heights 0..10: the index lags
	if _, err := c.ix.Pass(); err != nil {
		t.Fatal(err)
	}
	// The node forks below the approvals; on the new branch they land late.
	c.f.Rewind(10)
	c.f.SetLocation(tx.Hash, node.LocConfMulti)
	c.blocks(19) // 11'..29'
	a1, a2 := approval(t, 21, tx), approval(t, 22, tx)
	c.block(a1) // 30
	c.f.SetLocation(tx.Hash, node.LocConfirmed)
	c.block(a2) // 31
	c.blocks(9) // tip 40
	c.ix.maxBlocks = 1
	for {
		n, err := c.ix.Pass()
		if err != nil {
			t.Fatal(err)
		}
		_, _, indexed, _ := c.s.Meta()
		for _, ev := range c.events() {
			if indexed < 31 {
				t.Fatalf("credited at indexed height %d, before its settling approval (31) is indexed: %+v", indexed, ev)
			}
		}
		if n == 0 && indexed == 40 {
			break
		}
	}
	c.blocks(2)
	c.ix.maxBlocks = 256
	c.sync()
	c.wantCredits([2]int64{31, 70})
}

func TestEscrowDeepBareCRIsNotPlainAtFirstRead(t *testing.T) {
	// The node is syncing a batch: it answers heights whose state it has
	// not persisted, and CRED reads the last persist point. A held transfer
	// that settled inside the batch reads confirmed with no record yet.
	c := newChain(t)
	c.blocks(9)
	tx := mkTx(t, escrowSender, payee, 70)
	c.block(tx)   // 10
	c.blocks(490) // tip 500; it settled at 495, unpersisted
	c.sync()
	c.wantCredits()
	c.f.SetCredit(tx.Hash, node.Credit{Settled: 495, SettledTime: 1, Included: 10, IncludedTime: 1})
	c.blocks(1)
	c.sync()
	c.wantCredits([2]int64{495, 70})
}

func TestEscrowNeverHeldBecomesPlainAfterThePersistMargin(t *testing.T) {
	c := newChain(t)
	c.blocks(9)
	tx := mkTx(t, escrowSender, payee, 70)
	c.block(tx) // 10: sent before the policy took force
	c.blocks(490)
	c.sync() // first read at tip 500
	c.blocks(persistMargin - 1)
	c.sync()
	c.wantCredits()
	c.blocks(1)
	c.sync()
	c.wantCredits([2]int64{10, 70})
}

func TestNodeShorterOnTheSameChainIsNotAFork(t *testing.T) {
	c := newChain(t)
	c.blocks(4)
	c.block(mkTx(t, plainSender, payee, 70)) // 5
	c.blocks(200)
	c.sync()
	// The node restarts from an earlier point of the same chain - a crash,
	// or a resync from scratch - and is far below the index.
	c.f.Rewind(3)
	for i := 0; i < 3; i++ {
		if n, err := c.ix.Pass(); n != 0 || err != nil {
			t.Fatal(n, err)
		}
	}
	if _, _, indexed, _ := c.s.Meta(); indexed != 205 {
		t.Fatal("the index was rolled back to a node that is only behind: indexed", indexed)
	}
	c.wantCredits([2]int64{5, 70})
	// It grows another chain from there: now it is a fork, deeper than any
	// the node follows.
	c.blocks(1)
	if _, err := c.ix.Pass(); err != ErrRewindTooDeep {
		t.Fatal("want ErrRewindTooDeep, got", err)
	}
}
