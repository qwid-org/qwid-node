package transactionServices

// Final review, lane rev-pool (adapted from its probe): POOL-1, an included
// transaction pooled again between application and StoreBlock's IX.

import (
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// fpStoreBlock stores a block at height listing hashes, as the live, sync
// and kept-suffix paths do after application.
func fpStoreBlock(t *testing.T, height int64, hashes ...common.Hash) {
	t.Helper()
	sig, err := common.GetSignatureFromBytes([]byte{0, 1, 2, 3}, common.EmptyAddress())
	if err != nil {
		t.Fatal(err)
	}
	bl := blocks.Block{BaseBlock: blocks.BaseBlock{BaseHeader: blocks.BaseHeader{PreviousHash: common.EmptyHash(), DelegatedAccount: common.EmptyAddress(),
		OperatorAccount: common.EmptyAddress(), Height: height, Encryption1: []byte{}, Encryption2: []byte{}, SignatureMessage: []byte{1}, Signature: sig},
		BlockTimeStamp: 1000, PriceOracleData: []byte{}, RandOracleData: []byte{}}, TransactionsHashes: hashes}
	if bl.BlockHash, err = bl.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
	if err := bl.StoreBlock(); err != nil {
		t.Fatal(err)
	}
}

// fpApplied pools a payment of k and takes it through block application's
// archive step (D0 -> TT, pool removal, balance debited), before IX.
func fpApplied(t *testing.T) (m1Key, transactionsDefinition.Transaction) {
	t.Helper()
	const balance = 1_000_000_000
	k := admitSender(t, balance)
	pay := k.signed(t, m1Transfer(k.addr, 400_000_000, 1))
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{pay}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	h := pay.Hash.GetBytes()
	d0 := append(common.TransactionPoolHashesDBPrefix[:], h...)
	raw, err := database.MainDB.Get(d0)
	if err != nil || len(raw) == 0 {
		t.Fatalf("setup: no D0 body: %v", err)
	}
	if err := database.MainDB.Put(append(common.TransactionDBPrefix[:], h...), raw); err != nil {
		t.Fatal(err)
	}
	_ = database.MainDB.Delete(d0)
	transactionsPool.PoolsTx.RemoveTransactionByHash(h)
	fee, _ := pay.CalcFee()
	r3SetBalance(k.addr, balance-400_000_000-fee)
	return k, pay
}

// fpGone: the included transaction is neither pooled, nor counted in its
// sender's pending spend, nor kept as a D0 body; the sender's next payable
// send is taken.
func fpGone(t *testing.T, k m1Key, pay transactionsDefinition.Transaction) {
	t.Helper()
	h := pay.Hash.GetBytes()
	if transactionsPool.PoolsTx.TransactionExists(h) {
		t.Errorf("POOL-1: the included transaction is still pooled, pending spend %d", transactionsPool.PoolsTx.PendingSpend(k.addr.GetBytes()))
	}
	if transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], h) {
		t.Error("POOL-1: the included transaction's D0 body was kept")
	}
	next := k.signed(t, m1Transfer(k.addr, 500_000_000, 2))
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{next}); err != nil {
		t.Errorf("POOL-1: the sender's next payable send was refused: %v", err)
	}
}

// A copy relayed while the block applies is pooled again (IX not written
// yet); storing the block removes it.
func TestIncludedCopyLeavesAtStoreBlock(t *testing.T) {
	k, pay := fpApplied(t)
	if a := admitToPool(pay, nil); a != admitted {
		t.Fatalf("setup: the copy in the window answered %v", a)
	}
	fpStoreBlock(t, common.GetHeight()+1, pay.Hash)
	fpGone(t, k, pay)
}

// A copy whose inclusion check ran before the block was stored and whose
// insertion came after StoreBlock's removal takes itself out.
func TestIncludedCopyInsertedAfterStoreBlockLeaves(t *testing.T) {
	k, pay := fpApplied(t)
	stored := false
	beforePoolInsert = func() {
		if !stored {
			stored = true
			fpStoreBlock(t, common.GetHeight()+1, pay.Hash)
		}
	}
	t.Cleanup(func() { beforePoolInsert = func() {} })
	if a := admitToPool(pay, nil); a != alreadyKnown {
		t.Errorf("POOL-1: the copy inserted after the block was stored answered %v, want already known", a)
	}
	if !stored {
		t.Fatal("setup: the block was not stored between the check and the insertion")
	}
	fpGone(t, k, pay)
}

// A failed IX read after the insertion is no refusal: the transaction is
// pooled, and a "refused" reply would make a wallet offer a second send.
func TestIncludedCopyReReadFaultIsNoRefusal(t *testing.T) {
	_, pay := fpApplied(t)
	restore := func() {}
	stored := false
	beforePoolInsert = func() {
		if !stored {
			stored = true
			fpStoreBlock(t, common.GetHeight()+1, pay.Hash)
			restore = database.FailReadsForTest(common.IncludedTxDBPrefix)
		}
	}
	t.Cleanup(func() { beforePoolInsert = func() {}; restore() })
	a := admitToPool(pay, nil)
	restore()
	if !stored {
		t.Fatal("setup: the block was not stored between the check and the insertion")
	}
	if a != admitted || !transactionsPool.PoolsTx.TransactionExists(pay.Hash.GetBytes()) {
		t.Errorf("POOL-1: an unreadable IX after the insertion answered %v (pooled %v), want admitted", a, transactionsPool.PoolsTx.TransactionExists(pay.Hash.GetBytes()))
	}
}
