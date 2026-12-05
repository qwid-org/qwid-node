package blocks

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Audit 2026-12-05 KEYS-12 (mitigation, producer policy): a reveal publishes
// the recovery secret, and whoever copies it from the mempool may bind it and
// wait out RecoveryBindDelayBlocks. The owner's head start is those blocks, so
// better-paying traffic must not keep the owner's reveal out of them, and a
// copier's reveal must not win a block over the owner's by paying more. No
// validity rule changes: a block ordering or omitting reveals otherwise stays
// valid.

// pricedTransfer is a plain transfer of the given price and declared gas.
func pricedTransfer(marker byte, price, gas int64) transactionsDefinition.Transaction {
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{Sender: testAddress(0xA0), Nonce: int64(marker)},
		TxData:  transactionsDefinition.TxData{Recipient: testAddress(0xA1), Amount: 1},
		Height:  common.GetHeight(), GasPrice: price, GasUsage: gas,
	}
	_ = tx.CalcHashAndSet()
	return tx
}

func containsTx(txs []transactionsDefinition.Transaction, h common.Hash) bool {
	for _, tx := range txs {
		if tx.Hash == h {
			return true
		}
	}
	return false
}

func TestCandidateTakesRevealsBeforePricedTransactions(t *testing.T) {
	f := newRecoveryFixture(t)
	if !f.bindFor(t, f.secret, f.newKey.addr, common.RecoveryBindDelayBlocks) {
		t.Fatal("setup: bind not stored")
	}
	reveal := f.reveal(t, f.secret, f.newKey, f.newKey) // gas price 1
	freshMainPool(t)

	// Better-paying transfers that alone fill the block's gas budget, best
	// first, as the pool serves them; the reveal comes last.
	big := common.MaxGasUsagePerBlock / 12
	var txs []transactionsDefinition.Transaction
	for i := 0; i < 20; i++ {
		txs = append(txs, pricedTransfer(byte(i), 100, big))
	}
	small := pricedTransfer(0xEE, 50, 1)
	txs = append(txs, small, reveal)

	got := AssembleCandidate(txs, common.GetHeight()+1)
	if len(got) == 0 || got[0].Hash != reveal.Hash {
		t.Fatal("the recovery reveal at gas price 1 is not the first transaction of the candidate")
	}
	var gas int64
	for _, tx := range got {
		gas += tx.GasUsage
	}
	if gas > common.MaxGasUsagePerBlock {
		t.Fatalf("candidate declares %d gas, over the block budget %d", gas, common.MaxGasUsagePerBlock)
	}
	// A transaction that does not fit is skipped, not the end of the block.
	if !containsTx(got, small.Hash) {
		t.Fatal("a transfer that still fits after one that did not was left out: the budget loop stops instead of skipping")
	}
}

func TestCompetingRevealsKeepOldestBind(t *testing.T) {
	f := newRecoveryFixture(t)
	copier := freshPrimaryKey(t)
	// The owner's bind is older; the copier bound the secret it read in the
	// mempool later, for its own key, and pays far more.
	if !f.bindFor(t, f.secret, f.newKey.addr, common.RecoveryBindDelayBlocks+40) ||
		!f.bindFor(t, f.secret, copier.addr, common.RecoveryBindDelayBlocks) {
		t.Fatal("setup: binds not stored")
	}
	owner := f.reveal(t, f.secret, f.newKey, f.newKey)
	stolen := f.reveal(t, f.secret, copier, copier)
	stolen.GasPrice = common.MaxGasPrice
	signIn(t, &stolen, copier, true)
	freshMainPool(t)

	height := common.GetHeight() + 1
	for _, order := range [][]transactionsDefinition.Transaction{{stolen, owner}, {owner, stolen}} {
		got := FilterUnbuildableTransactions(append([]transactionsDefinition.Transaction(nil), order...), height)
		if len(got) != 1 || got[0].Hash != owner.Hash {
			t.Fatal("the producer filter did not keep the reveal with the oldest bind")
		}
	}

	// Equal bind heights: the smaller hash, so every producer chooses alike.
	g := newRecoveryFixture(t)
	other := freshPrimaryKey(t)
	g.bindFor(t, g.secret, g.newKey.addr, common.RecoveryBindDelayBlocks)
	g.bindFor(t, g.secret, other.addr, common.RecoveryBindDelayBlocks)
	a := g.reveal(t, g.secret, g.newKey, g.newKey)
	b := g.reveal(t, g.secret, other, other)
	want := a
	if bytes.Compare(b.Hash.GetBytes(), a.Hash.GetBytes()) < 0 {
		want = b
	}
	for _, order := range [][]transactionsDefinition.Transaction{{a, b}, {b, a}} {
		got := FilterUnbuildableTransactions(append([]transactionsDefinition.Transaction(nil), order...), height)
		if len(got) != 1 || got[0].Hash != want.Hash {
			t.Fatal("a tie of bind heights was not broken by the transaction hash")
		}
	}
}

// A reveal that cannot apply yet - its bind has not matured - gets no place
// in the lane and stays pooled; one that can never apply - the commitment it
// opens is gone - is dropped from the pool, so dead reveals do not stay
// beyond eviction.
func TestRevealLaneOnlyForUsableReveals(t *testing.T) {
	f := newRecoveryFixture(t)
	f.bindFor(t, f.secret, f.newKey.addr, 10)
	young := f.reveal(t, f.secret, f.newKey, f.newKey)
	freshMainPool(t, young)
	if got := AssembleCandidate([]transactionsDefinition.Transaction{young}, common.GetHeight()+1); len(got) != 0 {
		t.Fatal("a reveal whose bind has not matured was put in the candidate")
	}
	if !transactionsPool.PoolsTx.TransactionExists(young.Hash.GetBytes()) {
		t.Fatal("a reveal waiting for its bind to mature was dropped from the pool")
	}

	g := newRecoveryFixture(t)
	g.bindFor(t, g.secret, g.newKey.addr, common.RecoveryBindDelayBlocks)
	dead := g.reveal(t, g.secret, g.newKey, g.newKey)
	freshMainPool(t, dead)
	acc := account.Accounts.AllAccounts[g.owner.addr.ByteValue]
	acc.RecoveryCommit = g.next.ByteValue // consumed by another reveal
	account.Accounts.AllAccounts[g.owner.addr.ByteValue] = acc
	if got := AssembleCandidate([]transactionsDefinition.Transaction{dead}, common.GetHeight()+1); len(got) != 0 {
		t.Fatal("a reveal of a consumed commitment was put in the candidate")
	}
	if transactionsPool.PoolsTx.TransactionExists(dead.Hash.GetBytes()) {
		t.Fatal("a reveal that can never apply stayed pooled")
	}
}

func TestRevealLaneHoldsAtMostMaxRevealsPerBlock(t *testing.T) {
	var txs []transactionsDefinition.Transaction
	bindHeight := map[common.Hash]int64{}
	for i := 0; i < MaxRevealsPerBlock+5; i++ {
		tx := pricedTransfer(byte(i), 1, 1)
		tx.TxData.Recipient = common.RecoveryRevealAddress
		tx.TxParam.Sender = testAddress(byte(i))
		_ = tx.CalcHashAndSet()
		bindHeight[tx.Hash] = int64(1000 - i) // later ones have the older binds
		txs = append(txs, tx)
	}
	transfer := pricedTransfer(0xF0, 100, 1)
	txs = append([]transactionsDefinition.Transaction{transfer}, txs...)
	got := revealsFirst(txs, bindHeight)
	if len(got) != len(txs) {
		t.Fatalf("the lane lost transactions: %d of %d", len(got), len(txs))
	}
	for i := 0; i < MaxRevealsPerBlock; i++ {
		if !got[i].IsRecoveryReveal() {
			t.Fatalf("position %d of the lane is not a reveal", i)
		}
		if i > 0 && bindHeight[got[i-1].Hash] > bindHeight[got[i].Hash] {
			t.Fatal("the lane is not ordered oldest bind first")
		}
	}
	if got[MaxRevealsPerBlock].Hash != transfer.Hash {
		t.Fatal("past the lane, the rest keeps its price order")
	}
}
