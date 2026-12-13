package transactionsPool

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/stretchr/testify/assert"
)

// buildEscrowTx returns a serializable delayed transaction for persistence tests.
func buildEscrowTx(marker byte) transactionsDefinition.Transaction {
	// A full-length primary signature (selector byte 0 + SignatureLength bytes)
	// so the transaction serializes and decodes through GetBytes/GetFromBytes.
	sigBytes := make([]byte, common.SignatureLength()+1)
	sig, _ := common.GetSignatureFromBytes(sigBytes, common.EmptyAddress())
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{
			ChainID:     common.GetChainID(),
			Sender:      common.EmptyAddress(),
			SendingTime: 1,
			Nonce:       int64(marker),
		},
		TxData: transactionsDefinition.TxData{
			Recipient:               common.EmptyAddress(),
			Amount:                  5,
			OptData:                 []byte{marker},
			EscrowTransactionsDelay: 20,
		},
		Height:    100,
		GasPrice:  1,
		GasUsage:  1,
		Signature: sig,
	}
	_ = tx.CalcHashAndSet()
	return tx
}

func withInMemoryDB(t *testing.T) func() {
	t.Helper()
	db := &database.BlockchainDB{}
	mem, err := db.InitPermanent(t.TempDir())
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	saved := database.MainDB
	database.MainDB = mem
	return func() {
		database.MainDB = saved
		mem.Close()
	}
}

func allowSyntheticEscrowSignatures(t *testing.T) {
	t.Helper()
	saved := verifyPersistedEscrow
	verifyPersistedEscrow = func(tx *transactionsDefinition.Transaction) (int64, bool, error) {
		return tx.GetHeight(), true, nil
	}
	t.Cleanup(func() { verifyPersistedEscrow = saved })
}

func TestEscrowPoolPersistsAcrossReload(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	cleanup := withInMemoryDB(t)
	defer cleanup()
	allowSyntheticEscrowSignatures(t)

	PoolTxEscrow = NewTransactionPool(common.MaxTransactionInPool, 1)
	tx := buildEscrowTx(7)
	hash := tx.GetHash().GetBytes()

	assert.True(t, AddEscrowTransaction(tx))
	assert.True(t, PoolTxEscrow.HasTransaction(hash), "escrow tx must be in the pool after add")

	// Simulate a node restart: the in-memory pool is lost.
	PoolTxEscrow = NewTransactionPool(common.MaxTransactionInPool, 1)
	assert.False(t, PoolTxEscrow.HasTransaction(hash))

	// Reload from the database restores the pending escrow.
	assert.NoError(t, LoadEscrowPoolFromDB())
	assert.True(t, PoolTxEscrow.HasTransaction(hash), "escrow tx must be restored from DB after restart")
}

func TestRemoveEscrowTransactionDeletesFromDB(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	cleanup := withInMemoryDB(t)
	defer cleanup()
	allowSyntheticEscrowSignatures(t)

	PoolTxEscrow = NewTransactionPool(common.MaxTransactionInPool, 1)
	tx := buildEscrowTx(9)
	hash := tx.GetHash().GetBytes()

	assert.True(t, AddEscrowTransaction(tx))
	RemoveEscrowTransaction(hash)
	assert.False(t, PoolTxEscrow.HasTransaction(hash))

	// After a restart the removed escrow must NOT reappear.
	PoolTxEscrow = NewTransactionPool(common.MaxTransactionInPool, 1)
	assert.NoError(t, LoadEscrowPoolFromDB())
	assert.False(t, PoolTxEscrow.HasTransaction(hash), "removed escrow must not be restored from DB")
}

func TestPoolHygienePreservesHeldTransactions(t *testing.T) {
	defer withInMemoryDB(t)()
	oldMain, oldEscrow, oldMulti := PoolsTx, PoolTxEscrow, PoolTxMultiSign
	defer func() { PoolsTx, PoolTxEscrow, PoolTxMultiSign = oldMain, oldEscrow, oldMulti }()
	for _, multi := range []bool{false, true} {
		PoolsTx = NewTransactionPool(common.MaxTransactionInPool, 0)
		PoolTxEscrow = NewTransactionPool(common.MaxTransactionInPool, 1)
		PoolTxMultiSign = NewTransactionPool(common.MaxTransactionInPool, 2)
		tx := buildEscrowTx(11)
		if multi {
			tx = multiSignTestTx(t, 12, common.EmptyHash())
		}
		hash := tx.Hash.GetBytes()
		assert.NoError(t, tx.StoreToDBPoolTx(common.TransactionDBPrefix[:]))
		MarkTxIncluded(hash, 10)
		if multi {
			assert.True(t, AddMultiSignTransaction(tx))
		} else {
			assert.True(t, AddEscrowTransaction(tx))
		}
		assert.True(t, PoolsTx.AddTransaction(tx, tx.Hash))
		assert.Error(t, CheckTransactionInDBAndInMarkleTrie(hash, nil))
		assert.True(t, PoolsTx.HasTransaction(hash))
		RemoveBlockBreakingTransactionByHash(hash, 11)
		assert.False(t, PoolsTx.HasTransaction(hash))
		pool := PoolTxEscrow
		if multi {
			pool = PoolTxMultiSign
		}
		assert.True(t, pool.HasTransaction(hash))
		assert.Zero(t, pool.BanCount(hash))
		if multi {
			PoolTxMultiSign = NewTransactionPool(common.MaxTransactionInPool, 2)
			assert.NoError(t, LoadMultiSignPoolFromDB())
			assert.True(t, PoolTxMultiSign.HasTransaction(hash))
		} else {
			PoolTxEscrow = NewTransactionPool(common.MaxTransactionInPool, 1)
			assert.NoError(t, LoadEscrowPoolFromDB())
			assert.True(t, PoolTxEscrow.HasTransaction(hash))
		}
	}
}

func TestLoadEscrowPoolRejectsInvalidSignature(t *testing.T) {
	cleanup := withInMemoryDB(t)
	defer cleanup()

	PoolTxEscrow = NewTransactionPool(common.MaxTransactionInPool, 1)
	tx := buildEscrowTx(12)
	assert.NoError(t, tx.StoreToDBPoolTx(common.EscrowPoolDBPrefix[:]))
	saved := verifyPersistedEscrow
	verifyPersistedEscrow = func(*transactionsDefinition.Transaction) (int64, bool, error) {
		return 0, false, nil
	}
	t.Cleanup(func() { verifyPersistedEscrow = saved })

	assert.NoError(t, LoadEscrowPoolFromDB())
	// An entry whose signature does not verify is NOT loaded into the active
	// pool...
	assert.False(t, PoolTxEscrow.HasTransaction(tx.GetHash().GetBytes()))
	// ...but it is QUARANTINED, not deleted: a signature failure after a voted
	// scheme replacement is not corruption, and erasing it would lose a pending
	// settlement that still-running nodes perform (QWID-2026-36). It stays in
	// the DB so a restart under the correct scheme can verify and load it.
	assert.True(t, transactionsDefinition.CheckFromDBPoolTx(common.EscrowPoolDBPrefix[:], tx.GetHash().GetBytes()))
}
