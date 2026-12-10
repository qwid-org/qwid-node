package transactionServices

// Fix plan 02, R4-KEYS-01: admission does not count the spend of the reveal a
// new reveal replaces (gap 3), and the relay sends every pooled reveal,
// first (gap 5, review F3).

import (
	"encoding/binary"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// fakeRevealBinds makes the pool read bind heights from binds, keyed by the
// hash's first byte.
func fakeRevealBinds(t *testing.T, binds map[byte]int64) {
	t.Helper()
	saved := transactionsPool.RevealBindHeightOf
	t.Cleanup(func() { transactionsPool.RevealBindHeightOf = saved })
	transactionsPool.RevealBindHeightOf = func(tx transactionsDefinition.Transaction, _ int64) (int64, error) {
		return binds[tx.Hash.GetBytes()[0]], nil
	}
}

func revealOf(sender common.Address, marker byte, price int64) transactionsDefinition.Transaction {
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1},
		TxData:  transactionsDefinition.TxData{Recipient: common.RecoveryRevealAddress},
		Height:  common.GetHeight(), GasPrice: price,
	}
	tx.GasUsage = tx.GasUsageEstimate()
	b := make([]byte, common.HashLength)
	b[0] = marker
	tx.Hash.Set(b)
	return tx
}

// TestOwnerRevealNotRefusedForCopierSpend: a copier's reveal of the victim's
// identity priced to its whole balance is pooled; the owner's reveal, which
// replaces it, is judged on the balance without it.
func TestOwnerRevealNotRefusedForCopierSpend(t *testing.T) {
	victim := admitAddr(0x61)
	fakeRevealBinds(t, map[byte]int64{1: 100, 2: 500}) // the owner's bind is older
	owner := revealOf(victim, 1, common.RecoveryRevealGasPrice)
	ownerFee, _ := owner.CalcFee()
	copier := revealOf(victim, 2, 4*common.RecoveryRevealGasPrice)
	copierFee, _ := copier.CalcFee()
	withAdmissionState(t, map[common.Address]int64{victim: copierFee})
	if ownerFee > copierFee {
		t.Fatal("setup: the owner's fee exceeds the balance")
	}
	if !transactionsPool.PoolsTx.AddTransaction(copier, copier.Hash) {
		t.Fatal("setup: the copier's reveal was not pooled")
	}
	if got := admitVerified(owner); got != admitted {
		t.Fatalf("the owner's reveal was answered %q beside the copier's reveal it replaces", got)
	}
	if transactionsPool.PoolsTx.TransactionExists(copier.Hash.GetBytes()) || !transactionsPool.PoolsTx.TransactionExists(owner.Hash.GetBytes()) {
		t.Fatal("the owner's reveal did not replace the copier's")
	}
}

// TestRelaySendsRevealsBelowTopPrices: with MaxTransactionsPerBlock
// transfers paying more, a pooled reveal is still relayed, and ahead of
// them, so a receiver's verification budget reaches it.
func TestRelaySendsRevealsBelowTopPrices(t *testing.T) {
	fakeRevealBinds(t, map[byte]int64{0xEE: 7})
	saved := transactionsPool.PoolsTx
	t.Cleanup(func() { transactionsPool.PoolsTx = saved })
	p := transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
	for i := 0; i < int(common.MaxTransactionsPerBlock); i++ {
		tx := transactionsDefinition.Transaction{GasPrice: 100}
		b := make([]byte, common.HashLength)
		binary.BigEndian.PutUint32(b[1:], uint32(i))
		tx.Hash.Set(b)
		p.AddTransaction(tx, tx.Hash)
	}
	reveal := revealOf(admitAddr(0x62), 0xEE, 1)
	p.AddTransaction(reveal, reveal.Hash)
	got := relayCandidates(p)
	if len(got) != int(common.MaxTransactionsPerBlock)+1 || got[0].Hash != reveal.Hash {
		t.Fatalf("the relay offers %d transactions, the reveal first: %v", len(got), len(got) > 0 && got[0].Hash == reveal.Hash)
	}
}
