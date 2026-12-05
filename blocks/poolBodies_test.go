package blocks

import (
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Audit 2026-12-04, new issue 1 (D0 leak): the transactions block assembly
// drops from the main pool for good - aged out of the height window, held
// without paying the hold, a dead deployment or cancellation - left their D0
// bodies behind. They are released now, and the sweep deletes the bodies.

func withPoolBodiesDB(t *testing.T) {
	t.Helper()
	logger.InitLogger()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB := database.MainDB
	database.MainDB = pdb
	savedP, savedE, savedM := transactionsPool.PoolsTx, transactionsPool.PoolTxEscrow, transactionsPool.PoolTxMultiSign
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
	transactionsPool.PoolTxEscrow = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 1)
	transactionsPool.PoolTxMultiSign = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 2)
	initTestAccounts()
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB = savedDB
		transactionsPool.PoolsTx, transactionsPool.PoolTxEscrow, transactionsPool.PoolTxMultiSign = savedP, savedE, savedM
	})
}

// pooledWithBody admits tx to the main pool and writes its D0 body, as
// admission does.
func pooledWithBody(t *testing.T, tx transactionsDefinition.Transaction) []byte {
	t.Helper()
	if !transactionsPool.PoolsTx.AddTransaction(tx, tx.Hash) {
		t.Fatal("not added to the pool")
	}
	key := append(append([]byte{}, common.TransactionPoolHashesDBPrefix[:]...), tx.Hash.GetBytes()...)
	if err := database.MainDB.Put(key, []byte{1}); err != nil {
		t.Fatal(err)
	}
	return tx.Hash.GetBytes()
}

func hasPoolBody(h []byte) bool {
	ok, err := database.MainDB.IsKey(append(append([]byte{}, common.TransactionPoolHashesDBPrefix[:]...), h...))
	return err == nil && ok
}

func bodyTestTx(marker byte, sender common.Address, height int64) transactionsDefinition.Transaction {
	var recipient common.Address
	recipient.ByteValue[0], recipient.ByteValue[19] = 0x55, marker
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: int64(marker)},
		TxData:  transactionsDefinition.TxData{Recipient: recipient, Amount: 1},
		Height:  height, GasPrice: 1, GasUsage: 1,
	}
	b := make([]byte, common.HashLength)
	b[0], b[1] = 0xD0, marker
	tx.Hash.Set(b)
	return tx
}

func TestAgedOutTransactionBodyIsSwept(t *testing.T) {
	withPoolBodiesDB(t)
	var sender common.Address
	sender.ByteValue[0] = 7
	old := pooledWithBody(t, bodyTestTx(1, sender, 1))
	height := 2 + common.MaxTransactionAgeBlocks
	FilterUnbuildableTransactions([]transactionsDefinition.Transaction{bodyTestTx(1, sender, 1)}, height)
	if transactionsPool.PoolsTx.HasTransaction(old) {
		t.Fatal("an aged-out transaction stayed in the pool")
	}
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if hasPoolBody(old) {
		t.Error("the aged-out transaction's D0 body was kept")
	}
}

func TestDroppedHeldTransactionBodyIsSwept(t *testing.T) {
	withPoolBodiesDB(t)
	var sender common.Address
	sender.ByteValue[0] = 8
	account.AccountsRWMutex.Lock()
	account.Accounts.AllAccounts[sender.ByteValue] = account.Account{Address: sender.ByteValue, Balance: 1_000_000, TransactionDelay: 20}
	account.AccountsRWMutex.Unlock()
	tx := bodyTestTx(2, sender, 100)
	h := pooledWithBody(t, tx)
	if err := HeldTxRefusal(tx, nil); err == nil {
		t.Fatal("fixture: the escrow transfer pays its hold")
	}
	FilterUnbuildableTransactions([]transactionsDefinition.Transaction{tx}, 100)
	if transactionsPool.PoolsTx.HasTransaction(h) {
		t.Fatal("a held transaction that does not pay its hold stayed in the pool")
	}
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if hasPoolBody(h) {
		t.Error("the dropped held transaction's D0 body was kept")
	}
}

func TestMaturedCancellationBodyIsSwept(t *testing.T) {
	withPoolBodiesDB(t)
	cancel, _ := cancellationFixture(t, 100, 20)
	key := append(append([]byte{}, common.TransactionPoolHashesDBPrefix[:]...), cancel.Hash.GetBytes()...)
	if err := database.MainDB.Put(key, []byte{1}); err != nil {
		t.Fatal(err)
	}
	FilterUnbuildableTransactions([]transactionsDefinition.Transaction{cancel}, 120)
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if hasPoolBody(cancel.Hash.GetBytes()) {
		t.Error("the matured cancellation's D0 body was kept")
	}
}
