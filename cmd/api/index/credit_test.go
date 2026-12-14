//go:build !qwid256

package index

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

const (
	plainSender  = 1
	escrowSender = 11
	multiSender  = 12
	payee        = 2
)

// chain is a fake node with an escrow account and a multisig account, an
// indexer with the real crediter on it, and the store.
type chain struct {
	t  *testing.T
	f  *node.Fake
	ix *Indexer
	s  Store
}

func newChain(t *testing.T) *chain {
	f := node.NewFake([32]byte{1})
	f.SetAccount(account.Account{Address: addr(escrowSender).ByteValue, TransactionDelay: 5})
	f.SetAccount(account.Account{Address: addr(multiSender).ByteValue, MultiSignNumber: 2})
	s := openTemp(t)
	return &chain{t: t, f: f, s: s, ix: NewIndexer(f, s, NewCrediter(f, s))}
}

// block appends a block; held lists the transactions the node holds in a
// pool from it on.
func (c *chain) block(txs ...transactionsDefinition.Transaction) int64 { return c.f.AddBlock(txs...) }

func (c *chain) blocks(n int) {
	for i := 0; i < n; i++ {
		c.f.AddBlock()
	}
}

func (c *chain) sync() { c.t.Helper(); drain(c.t, c.ix) }

func (c *chain) events() []Event {
	c.t.Helper()
	ev, err := c.s.Events([][20]byte{addr(payee).ByteValue}, 0, 1000)
	if err != nil {
		c.t.Fatal(err)
	}
	return ev
}

func (c *chain) row(tx transactionsDefinition.Transaction) TxRow {
	c.t.Helper()
	r, found, err := c.s.Tx(tx.Hash)
	if err != nil || !found {
		c.t.Fatalf("transaction not indexed: %v", err)
	}
	return r
}

// wantCredits checks the feed is exactly these (height, amount) credits, in
// order, with no revert.
func (c *chain) wantCredits(want ...[2]int64) {
	c.t.Helper()
	ev := c.events()
	if len(ev) != len(want) {
		c.t.Fatalf("events %+v, want %d credit(s) %v", ev, len(want), want)
	}
	for i, e := range ev {
		if e.Type != EventCredit || e.Height != want[i][0] || e.Amount != want[i][1] {
			c.t.Fatalf("event %d is %+v, want credit at %d of %d", i, e, want[i][0], want[i][1])
		}
	}
}

func approval(t *testing.T, signer byte, of transactionsDefinition.Transaction) transactionsDefinition.Transaction {
	tx := transfer(signer, payee, 0)
	tx.TxParam.MultiSignTx = of.Hash
	txSerial++
	tx.TxParam.Nonce = txSerial
	tx.GasPrice, tx.GasUsage = 10, 21000
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	return tx
}

func cancellation(t *testing.T, of transactionsDefinition.Transaction) transactionsDefinition.Transaction {
	tx := transfer(escrowSender, escrowSender, 0)
	tx.TxData.OptData = transactionsDefinition.CancellationOptData(of.Hash)
	txSerial++
	tx.TxParam.Nonce = txSerial
	tx.GasPrice, tx.GasUsage = 10, 21000
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	return tx
}

func TestPlainTransferCreditsAtInclusion(t *testing.T) {
	c := newChain(t)
	c.blocks(3)
	tx := mkTx(t, plainSender, payee, 70)
	h := c.block(tx)
	c.sync()
	c.wantCredits([2]int64{h, 70})
	if r := c.row(tx); r.State != StateConfirmed || r.CreditHeight != h || r.Pool != "" {
		t.Fatalf("%+v", r)
	}
}

func TestEscrowLiveSettles(t *testing.T) {
	c := newChain(t)
	c.blocks(9)
	tx := mkTx(t, escrowSender, payee, 70)
	c.f.SetLocation(tx.Hash, node.LocConfEscrow)
	if h := c.block(tx); h != 10 {
		t.Fatal(h)
	}
	c.sync()
	for h := 11; h <= 14; h++ {
		c.blocks(1)
		c.sync()
		c.wantCredits()
	}
	if r := c.row(tx); r.State != StateHeld || r.CreditHeight != -1 || r.Pool != "escrow" {
		t.Fatalf("while held: %+v", r)
	}
	c.blocks(1) // 15: the node settles it
	c.f.SetLocation(tx.Hash, node.LocConfirmed)
	c.f.SetCredit(tx.Hash, node.Credit{Settled: 15, SettledTime: 1, Included: 10, IncludedTime: 1})
	c.sync()
	c.wantCredits([2]int64{15, 70})
	if r := c.row(tx); r.State != StateConfirmed || r.CreditHeight != 15 {
		t.Fatalf("settled: %+v", r)
	}
	if w, _ := c.s.WaitingAfter([32]byte{}, 10); len(w) != 0 {
		t.Fatal("still waiting after settlement")
	}
}

func TestEscrowCancelledNeverCredits(t *testing.T) {
	c := newChain(t)
	c.blocks(2)
	tx := mkTx(t, escrowSender, payee, 70)
	c.f.SetLocation(tx.Hash, node.LocConfEscrow)
	c.block(tx)
	c.sync()
	c.f.SetLocation(tx.Hash, node.LocCancelled)
	c.block(cancellation(t, tx))
	c.sync()
	c.blocks(10)
	c.sync()
	c.wantCredits()
	if r := c.row(tx); r.State != StateCancelled || r.CreditHeight != -1 {
		t.Fatalf("%+v", r)
	}
	if w, _ := c.s.WaitingAfter([32]byte{}, 10); len(w) != 0 {
		t.Fatal("a cancelled transfer is still waiting")
	}
}

func TestEscrowHistoricWithCRED(t *testing.T) {
	c := newChain(t)
	c.blocks(9)
	tx := mkTx(t, escrowSender, payee, 70)
	c.block(tx) // 10; by the time the index reads it, it reads confirmed
	c.f.SetCredit(tx.Hash, node.Credit{Settled: 15, SettledTime: 1, Included: 10, IncludedTime: 1})
	c.blocks(490)
	c.sync()
	c.wantCredits([2]int64{15, 70})
	if r := c.row(tx); r.CreditHeight != 15 || r.Pool != "escrow" {
		t.Fatalf("%+v", r)
	}
}

func TestEscrowCreditNotEmittedBeforeItsBlockIsIndexed(t *testing.T) {
	c := newChain(t)
	c.blocks(9)
	tx := mkTx(t, escrowSender, payee, 70)
	c.block(tx)
	c.f.SetCredit(tx.Hash, node.Credit{Settled: 15, SettledTime: 1, Included: 10, IncludedTime: 1})
	c.blocks(490)
	c.ix.maxBlocks = 13 // heights 0..12
	if _, err := c.ix.Pass(); err != nil {
		t.Fatal(err)
	}
	c.wantCredits() // indexed 12 < 15: a credit here would lie above the index
	c.ix.maxBlocks = 256
	c.sync()
	c.wantCredits([2]int64{15, 70})
}

func TestEscrowSenderPlainBeforePolicy(t *testing.T) {
	c := newChain(t)
	c.blocks(9)
	tx := mkTx(t, escrowSender, payee, 70)
	c.block(tx) // sent before the policy took force: never held, no CRED
	c.blocks(490)
	c.sync()
	c.wantCredits() // one read decides nothing
	c.blocks(persistMargin)
	c.sync()
	c.wantCredits([2]int64{10, 70})
	if r := c.row(tx); r.Pool != "" {
		t.Fatalf("%+v", r)
	}
}

func TestEscrowBareCRNearTipWaits(t *testing.T) {
	c := newChain(t)
	c.blocks(4)
	tx := mkTx(t, escrowSender, payee, 70)
	c.block(tx) // 5
	c.blocks(1) // 6: it settled here, the node's persist point is behind
	c.sync()
	c.wantCredits()
	if r := c.row(tx); r.State != StateHeld || r.CreditHeight != -1 {
		t.Fatalf("undecided transfer recorded as %+v", r)
	}
	c.f.SetCredit(tx.Hash, node.Credit{Settled: 6, SettledTime: 1, Included: 5, IncludedTime: 1})
	c.blocks(1)
	c.sync()
	c.wantCredits([2]int64{6, 70})
}

func TestMultisigLiveSettlesAtApproval(t *testing.T) {
	c := newChain(t)
	c.blocks(9)
	tx := mkTx(t, multiSender, payee, 70)
	c.f.SetLocation(tx.Hash, node.LocConfMulti)
	c.block(tx) // 10
	c.sync()
	c.block(approval(t, 21, tx)) // 11: one of two
	c.sync()
	c.wantCredits()
	c.f.SetLocation(tx.Hash, node.LocConfirmed)
	c.block(approval(t, 22, tx)) // 12: settles
	c.sync()
	c.wantCredits() // the read may hold a block that still fails
	c.blocks(1)
	c.sync()
	c.wantCredits([2]int64{12, 70})
	if r := c.row(tx); r.State != StateConfirmed || r.CreditHeight != 12 || r.Pool != "multisig" {
		t.Fatalf("%+v", r)
	}
}

func TestMultisigSettledWhileIndexerLags(t *testing.T) {
	// The transfer reads held when its block is indexed; by the time the
	// first approval's block is indexed the node is already past the second
	// one. The credit is the settling approval's block, never the first's.
	c := newChain(t)
	c.blocks(9)
	tx := mkTx(t, multiSender, payee, 70)
	c.f.SetLocation(tx.Hash, node.LocConfMulti)
	c.block(tx) // 10
	c.sync()
	c.block(approval(t, 21, tx)) // 11
	c.f.SetLocation(tx.Hash, node.LocConfirmed)
	c.block(approval(t, 22, tx)) // 12
	c.ix.maxBlocks = 1
	if _, err := c.ix.Pass(); err != nil { // indexes 11 only
		t.Fatal(err)
	}
	c.wantCredits()
	c.ix.maxBlocks = 256
	c.sync()
	c.blocks(1)
	c.sync()
	c.wantCredits([2]int64{12, 70})
}

func TestMultisigExpired(t *testing.T) {
	c := newChain(t)
	c.blocks(2)
	tx := mkTx(t, multiSender, payee, 70)
	c.f.SetLocation(tx.Hash, node.LocConfMulti)
	c.block(tx)
	c.sync()
	c.f.SetLocation(tx.Hash, node.LocExpired)
	c.block(approval(t, 21, tx))
	c.sync()
	c.blocks(5)
	c.sync()
	c.wantCredits()
	if r := c.row(tx); r.State != StateExpired {
		t.Fatalf("%+v", r)
	}
}

func TestMultisigHistoricDeferred(t *testing.T) {
	c := newChain(t)
	c.blocks(9)
	tx := mkTx(t, multiSender, payee, 70)
	c.block(tx) // 10: reads confirmed by the time it is indexed
	c.blocks(1)
	c.block(approval(t, 21, tx)) // 12
	c.blocks(1)
	c.block(approval(t, 22, tx)) // 14
	c.blocks(486)                // tip 500
	c.ix.maxBlocks = 400
	if _, err := c.ix.Pass(); err != nil {
		t.Fatal(err)
	}
	c.wantCredits() // indexed 399 < 500: undecided
	if r := c.row(tx); r.CreditHeight != -1 {
		t.Fatalf("%+v", r)
	}
	c.sync()
	c.wantCredits() // indexed 500 = the node's height of the read: one more block
	c.blocks(1)
	c.sync()
	c.wantCredits([2]int64{14, 70})
	if r := c.row(tx); r.State != StateConfirmed || r.Pool != "multisig" {
		t.Fatalf("%+v", r)
	}
}

func TestMultisigSenderPlainBeforePolicy(t *testing.T) {
	c := newChain(t)
	c.blocks(9)
	tx := mkTx(t, multiSender, payee, 70)
	c.block(tx) // 10, no approval ever names it
	c.blocks(490)
	c.sync()
	c.wantCredits()
	c.blocks(1)
	c.sync()
	c.wantCredits([2]int64{10, 70})
	if r := c.row(tx); r.Pool != "" || r.State != StateConfirmed {
		t.Fatalf("%+v", r)
	}
}

func TestRollbackUndoesSettlement(t *testing.T) {
	c := newChain(t)
	c.blocks(9)
	tx := mkTx(t, escrowSender, payee, 70)
	c.f.SetLocation(tx.Hash, node.LocConfEscrow)
	c.block(tx) // 10
	c.blocks(4)
	c.blocks(1) // 15
	c.f.SetLocation(tx.Hash, node.LocConfirmed)
	c.f.SetCredit(tx.Hash, node.Credit{Settled: 15, SettledTime: 1, Included: 10, IncludedTime: 1})
	c.sync()
	c.wantCredits([2]int64{15, 70})

	c.f.Rewind(13) // the branch that settled it is gone
	c.f.SetLocation(tx.Hash, node.LocConfEscrow)
	c.f.ClearCredit(tx.Hash)
	c.blocks(2) // 14', 15'
	c.sync()
	ev := c.events()
	if len(ev) != 2 || ev[1].Type != EventRevert || ev[1].Height != 15 {
		t.Fatalf("events %+v", ev)
	}
	if r := c.row(tx); r.State != StateHeld || r.CreditHeight != -1 {
		t.Fatalf("after the fork: %+v", r)
	}
	c.blocks(1) // 16': settles on the new branch
	c.f.SetLocation(tx.Hash, node.LocConfirmed)
	c.f.SetCredit(tx.Hash, node.Credit{Settled: 16, SettledTime: 1, Included: 10, IncludedTime: 1})
	c.sync()
	ev = c.events()
	if len(ev) != 3 || ev[2].Type != EventCredit || ev[2].Height != 16 {
		t.Fatalf("events %+v", ev)
	}
}

func TestContractWithAmountNoCredit(t *testing.T) {
	c := newChain(t)
	tx := transfer(plainSender, payee, 70)
	tx.TxData.OptData = []byte{1, 2, 3, 4}
	tx.GasPrice, tx.GasUsage = 10, 21000
	tx.CalcHashAndSet()
	c.block(tx)
	self := mkTx(t, payee, payee, 5)
	c.block(self)
	c.sync()
	c.wantCredits()
	if r := c.row(tx); r.Kind != KindContract || r.State != StateConfirmed || r.CreditHeight != -1 {
		t.Fatalf("%+v", r)
	}
}

func TestHeldNonCreditingTransactionLeavesHeld(t *testing.T) {
	c := newChain(t)
	self := mkTx(t, escrowSender, escrowSender, 5)
	c.f.SetLocation(self.Hash, node.LocConfEscrow)
	c.block(self) // 1
	c.sync()
	c.blocks(5) // 6 = 1 + delay
	c.f.SetLocation(self.Hash, node.LocConfirmed)
	c.f.SetCredit(self.Hash, node.Credit{Settled: 6, SettledTime: 1, Included: 1, IncludedTime: 1})
	c.sync()
	if r := c.row(self); r.State != StateConfirmed || r.CreditHeight != -1 {
		t.Fatalf("%+v", r)
	}
	if ev, _ := c.s.Events([][20]byte{addr(escrowSender).ByteValue}, 0, 10); len(ev) != 0 {
		t.Fatal("a self transfer was credited")
	}
}

func TestNoCreditAboveIndexAndNoneMoved(t *testing.T) {
	// Over a mixed history, at every step: no credit lies above the indexed
	// height, and no transaction has two live credits.
	c := newChain(t)
	c.blocks(3)
	e := mkTx(t, escrowSender, payee, 1)
	c.f.SetLocation(e.Hash, node.LocConfEscrow)
	m := mkTx(t, multiSender, payee, 2)
	c.f.SetLocation(m.Hash, node.LocConfMulti)
	c.block(e, m, mkTx(t, plainSender, payee, 3)) // 4
	c.block(approval(t, 21, m))                   // 5
	c.blocks(3)                                   // 8
	c.blocks(1)                                   // 9: escrow settles
	c.f.SetLocation(e.Hash, node.LocConfirmed)
	c.f.SetCredit(e.Hash, node.Credit{Settled: 9, SettledTime: 1, Included: 4, IncludedTime: 1})
	c.f.SetLocation(m.Hash, node.LocConfirmed)
	c.block(approval(t, 22, m)) // 10
	c.blocks(7)
	c.ix.maxBlocks = 1
	for {
		n, err := c.ix.Pass()
		if err != nil {
			t.Fatal(err)
		}
		_, _, indexed, _ := c.s.Meta()
		live := map[[32]byte]int{}
		for _, ev := range c.events() {
			if ev.Height > indexed {
				t.Fatalf("at indexed %d: credit at %d", indexed, ev.Height)
			}
			if ev.Type == EventCredit {
				live[ev.TxHash]++
			} else {
				live[ev.TxHash]--
			}
			if live[ev.TxHash] > 1 {
				t.Fatalf("transaction %x credited twice", ev.TxHash[:2])
			}
		}
		if n == 0 {
			break
		}
	}
	c.blocks(1) // the multisig decision waits for the index to pass the node's height of its read
	c.ix.maxBlocks = 256
	c.sync()
	c.wantCredits([2]int64{4, 3}, [2]int64{9, 1}, [2]int64{10, 2})
}
