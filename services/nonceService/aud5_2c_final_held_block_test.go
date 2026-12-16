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
// pooledBodyForHold sets up a database and a main pool holding one
// transaction whose body is stored in D0.
func pooledBodyForHold(t *testing.T) transactionsDefinition.Transaction {
	t.Helper()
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

	return tx
}

func TestHeldLiveBlockKeepsItsBodiesAcrossThePeriodicSweep(t *testing.T) {
	tx := pooledBodyForHold(t)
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
	height := int64(9100)
	for name, hashes := range map[string][]common.Hash{
		"oversized": oversized,
		"duplicate": {dup, {0xC3}, dup},
	} {
		transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
		retried := make(chan struct{})
		// A height of its own for each case: one block is held per height and
		// producer, and the first case's record is released only after its
		// retry returned - the second case, started at once, was then not held
		// at all and never retried.
		height++
		block := blocks.Block{TransactionsHashes: hashes}
		block.BaseBlock.BaseHeader.Height = height
		holdLiveBlock(block, 1, func() { close(retried) })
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

// Carry-over fix round 1 (I-1): a held block B1 that never applied leaves
// its transaction in the pool, so the next honest block B2 lists the same
// hash with a later second. B2 arrives after B1's hold expired but before a
// sweep; its hold must move the deadline forward, and the body must survive
// a periodic sweep after B1's deadline so that B2 can apply.
func TestNextBlockReholdsABodyAHeldBlockNeverApplied(t *testing.T) {
	tx := pooledBodyForHold(t)
	saved := transactionsPool.SweepNow
	t.Cleanup(func() { transactionsPool.SweepNow = saved })
	t0 := time.Now()
	b1 := blocks.Block{TransactionsHashes: []common.Hash{tx.Hash}}
	if !transactionsPool.PoolsTx.HoldBodies(b1.TransactionsHashes, t0, t0.Add(31*time.Second)) {
		t.Fatal("B1's hold was refused")
	}
	// Evicted while held; B1 never applies.
	transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
	b2 := blocks.Block{TransactionsHashes: []common.Hash{tx.Hash}}
	at := t0.Add(35 * time.Second) // B1's hold expired, not swept yet
	if !transactionsPool.PoolsTx.HoldBodies(b2.TransactionsHashes, at, at.Add(40*time.Second)) {
		t.Fatal("B2's hold was swallowed by B1's expired record")
	}
	transactionsPool.SweepNow = func() time.Time { return t0.Add(45 * time.Second) }
	if _, ran := transactionsPool.PeriodicSweep(t0.Add(45 * time.Second)); !ran {
		t.Fatal("setup: the periodic sweep did not run")
	}
	if missing := blocks.IsAllTransactions(b2); len(missing) != 0 {
		t.Fatalf("B2 lost %d body(ies) to the sweep after B1's deadline", len(missing))
	}
}

func TestHeldLiveBlockLimitPerProducerAndGlobal(t *testing.T) {
	done := make(chan int, 32)
	for i := 1; i <= 17; i++ {
		b := blocks.Block{BaseBlock: blocks.BaseBlock{BaseHeader: blocks.BaseHeader{Height: 42, DelegatedAccount: common.GetDelegatedAccountAddress(int16(i))}}}
		id := i
		holdLiveBlock(b, 1, func() { done <- id })
		if i == 1 {
			holdLiveBlock(b, 1, func() { done <- id })
		}
	}
	seen := map[int]bool{}
	deadline := time.After(4 * time.Second)
	for len(seen) < 16 {
		select {
		case id := <-done:
			if id > 16 || seen[id] {
				t.Fatalf("unexpected held block %d", id)
			}
			seen[id] = true
		case <-deadline:
			t.Fatalf("retried %d producers", len(seen))
		}
	}
	if !seen[1] {
		t.Fatal("first producer lost its slot")
	}
	select {
	case id := <-done:
		t.Fatalf("extra held block %d", id)
	case <-time.After(30 * time.Millisecond):
	}
}
