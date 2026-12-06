package nonceServices

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2C final fix wave, item 9: a live block stamped ahead of our clock
// is held until its second (liveAdoption). If one of its transactions leaves
// the pool meanwhile (evicted by a better-paying one) and the periodic sweep
// runs, the body must still be there when the block is processed - else the
// block cannot apply live and waits for st recovery or sync.
func TestHeldLiveBlockKeepsItsBodiesAcrossThePeriodicSweep(t *testing.T) {
	logger.InitLogger()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Fatal(err)
	}
	savedDB, savedPool := database.MainDB, transactionsPool.PoolsTx
	database.MainDB = pdb
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
	transactionsPool.ResetPeriodicSweepForTest()
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB, transactionsPool.PoolsTx = savedDB, savedPool
		transactionsPool.ResetPeriodicSweepForTest()
	})

	var sender, recipient common.Address
	sender.ByteValue[0], recipient.ByteValue[0] = 0xB9, 0x9B
	sig, err := common.GetSignatureFromBytes(make([]byte, common.SignatureLength()), sender)
	if err != nil {
		t.Fatal(err)
	}
	tx := transactionsDefinition.Transaction{
		TxParam:   transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: 1},
		TxData:    transactionsDefinition.TxData{Recipient: recipient, Amount: 7},
		Signature: sig,
		Height:    5, GasPrice: 1, GasUsage: 1000,
	}
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	if err := tx.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	transactionsPool.PoolsTx.AddTransaction(tx, tx.Hash)

	block := blocks.Block{TransactionsHashes: []common.Hash{tx.Hash}}
	retried := make(chan struct{})
	holdLiveBlock(block, 1, func() { close(retried) })

	// While it is held: evicted, then the periodic sweep.
	transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
	if _, ran := transactionsPool.PeriodicSweep(time.Now()); !ran {
		t.Fatal("setup: the periodic sweep did not run")
	}

	select {
	case <-retried:
	case <-time.After(5 * time.Second):
		t.Fatal("the held block was never processed again")
	}
	if missing := blocks.IsAllTransactions(block); len(missing) != 0 {
		t.Fatalf("the held block lost %d body(ies) to the sweep before its second", len(missing))
	}

	// Not kept for good: once the block's second has passed, a body that
	// no block took is swept as before.
	saved := transactionsPool.SweepNow
	transactionsPool.SweepNow = func() time.Time { return time.Now().Add(time.Minute) }
	t.Cleanup(func() { transactionsPool.SweepNow = saved })
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], tx.Hash.GetBytes()) {
		t.Fatal("the held block's body outlived the hold")
	}
}

// Carry-over item 1 a: a hold is recorded only for a block whose hash list
// passes blocks.ValidateBlockTxHashes - no more than MaxTransactionsPerBlock
// hashes, none twice. The block is still processed at its second, where
// CheckBaseBlock refuses it.
func TestHeldLiveBlockWithInvalidHashListHoldsNothing(t *testing.T) {
	logger.InitLogger()
	savedPool := transactionsPool.PoolsTx
	t.Cleanup(func() { transactionsPool.PoolsTx = savedPool })
	oversized := make([]common.Hash, int(common.MaxTransactionsPerBlock)+1)
	for i := range oversized {
		oversized[i][0], oversized[i][1], oversized[i][2] = 0xC1, byte(i>>8), byte(i)
	}
	dup := common.Hash{0xC2}
	for name, hashes := range map[string][]common.Hash{
		"oversized": oversized,
		"duplicate": {dup, {0xC3}, dup},
	} {
		transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
		retried := make(chan struct{})
		holdLiveBlock(blocks.Block{TransactionsHashes: hashes}, 1, func() { close(retried) })
		if n := transactionsPool.PoolsTx.HeldCount(); n != 0 {
			t.Fatalf("%s: the block's invalid hash list created %d hold(s)", name, n)
		}
		select {
		case <-retried:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the held block was never processed again", name)
		}
	}
}
