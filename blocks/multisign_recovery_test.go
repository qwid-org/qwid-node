package blocks

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// msTestTx builds a minimal transaction; mainHash zero => main multisig tx,
// otherwise a confirmation of mainHash.
func msTestTx(t *testing.T, nonce int64, mainHash common.Hash) transactionsDefinition.Transaction {
	t.Helper()
	sigBytes := make([]byte, common.SignatureLength()+1)
	sig, _ := common.GetSignatureFromBytes(sigBytes, common.EmptyAddress())
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{
			ChainID:     common.GetChainID(),
			Sender:      common.EmptyAddress(),
			SendingTime: nonce,
			Nonce:       nonce,
			MultiSignTx: mainHash,
		},
		TxData: transactionsDefinition.TxData{
			Recipient: common.EmptyAddress(),
			Amount:    0,
		},
		Height:    100,
		GasPrice:  1,
		GasUsage:  1,
		Signature: sig,
	}
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatalf("CalcHashAndSet: %v", err)
	}
	return tx
}

// TestProcessTransactionsMultiSignRecoversMainFromDB reproduces the stuck
// chain from production: block 140080 carried a multisig confirmation, the
// in-memory multisig pool was empty after restarts, and the block failed with
// "no main transaction in multi signature pool" on every retry, forever. The
// main tx sits in the confirmed transaction DB (its block was applied long
// ago), so it must be recovered from there and the block must apply.
func TestProcessTransactionsMultiSignRecoversMainFromDB(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()

	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB := database.MainDB
	database.MainDB = pdb
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB = savedDB
	})

	savedPool := transactionsPool.PoolTxMultiSign
	transactionsPool.PoolTxMultiSign = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 2)
	t.Cleanup(func() { transactionsPool.PoolTxMultiSign = savedPool })

	// The multisig account: 2 required signatures, so a single recovered
	// confirmation must NOT settle - just accumulate and let the block apply.
	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	var sender [common.AddressLength]byte
	account.SetAccountForTest(account.Account{
		Address:            sender,
		Balance:            1000,
		MultiSignNumber:    2,
		MultiSignAddresses: [][common.AddressLength]byte{{1}, {2}},
	})

	// The main tx lives ONLY in the confirmed DB - the pool is empty.
	main := msTestTx(t, 1, common.EmptyHash())
	if err := main.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
		t.Fatalf("StoreToDBPoolTx: %v", err)
	}

	conf := msTestTx(t, 2, main.GetHash())
	if err := ProcessTransactionsMultiSign(conf, 120, nil); err != nil {
		t.Fatalf("ProcessTransactionsMultiSign = %v; a block carrying a multisig confirmation "+
			"must apply once the main tx is recovered from the database", err)
	}

	// The recovered main tx is back in the pool (and persisted), so the next
	// confirmations can count toward settlement.
	if !transactionsPool.PoolTxMultiSign.HasTransaction(main.GetHash().GetBytes()) {
		t.Fatal("the recovered main tx did not go back into the multisig pool")
	}
}

// TestProcessTransactionsMultiSignIgnoresApprovalOfNothing: an approval whose
// main transaction is in no pool and no transaction DB approves nothing. It
// is not a block error (audit 2026-11-12 F-TX-04): anyone can send such an
// approval, the block check cannot tell, and an error here invalidated a
// block every node had already received. A main transaction that IS on the
// chain is always in the confirmed DB of a node that applied its block, so
// nothing genuine is skipped; a node that lost it would differ in balances
// and stop at the next block's state root.
func TestProcessTransactionsMultiSignIgnoresApprovalOfNothing(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()

	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB := database.MainDB
	database.MainDB = pdb
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB = savedDB
	})

	savedPool := transactionsPool.PoolTxMultiSign
	transactionsPool.PoolTxMultiSign = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 2)
	t.Cleanup(func() { transactionsPool.PoolTxMultiSign = savedPool })

	missing := common.Hash{}
	missing[0] = 0xFF
	conf := msTestTx(t, 3, missing)
	if err := ProcessTransactionsMultiSign(conf, 120, nil); err != nil {
		t.Fatalf("an approval of a transaction that exists nowhere failed the block: %v", err)
	}
	if transactionsPool.PoolTxMultiSign.HasTransaction(conf.GetHash().GetBytes()) {
		t.Fatal("the approval of nothing stayed in the multisig pool")
	}
}

func TestAbsentMultisigSenderWaitsForExpiry(t *testing.T) {
	defer account.TakeWriterForTest()()
	logger.InitLogger()
	withBalanceTestDB(t)
	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	prev := transactionsPool.PoolTxMultiSign
	t.Cleanup(func() { transactionsPool.PoolTxMultiSign = prev })
	transactionsPool.PoolTxMultiSign = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 2)
	main := msTestTx(t, 1, common.EmptyHash())
	approval := msTestTx(t, 2, main.Hash)
	if !transactionsPool.AddMultiSignTransaction(main) || !transactionsPool.AddMultiSignTransaction(approval) {
		t.Fatal("could not queue multisig group")
	}
	other := msTestTx(t, 3, common.EmptyHash())
	other.Height++
	if err := other.CalcHashAndSet(); err != nil || !transactionsPool.AddMultiSignTransaction(other) {
		t.Fatalf("could not queue younger group: %v", err)
	}
	last := main.Height + common.MaxTransactionInMultiSigPool
	for _, height := range []int64{main.Height + 1, last, last + 1} {
		if height == main.Height+1 {
			if err := ProcessTransactionsMultiSign(approval, height, nil); err != nil {
				t.Fatalf("height %d: %v", height, err)
			}
		}
		lastBlock := parentAt(t, height-1)
		next := lastBlock
		next.BaseBlock.BaseHeader.Height = height
		endOfBlockMaintenance(next, lastBlock)
		for _, hash := range []common.Hash{main.Hash, approval.Hash} {
			if transactionsPool.PoolTxMultiSign.HasTransaction(hash.GetBytes()) != (height <= last) {
				t.Fatalf("unexpected pool membership at height %d for %x", height, hash)
			}
		}
		if account.AccountStored(main.TxParam.Sender.ByteValue) {
			t.Fatal("processing created the sender")
		}
	}
	if !transactionsPool.PoolTxMultiSign.HasTransaction(other.Hash[:]) {
		t.Fatal("younger group was removed")
	}
	for _, hash := range []common.Hash{main.Hash, approval.Hash} {
		record, err := database.MainDB.Get(append(common.VoidedTxDBPrefix[:], hash[:]...))
		if err != nil || !bytes.Equal(record, common.VoidedRecord(last+1, common.VoidedExpired)) {
			t.Fatalf("expiry record %x, error %v", record, err)
		}
	}
	transactionsPool.UndoPendingPoolsAbove(last)
	for _, hash := range []common.Hash{main.Hash, approval.Hash} {
		if !transactionsPool.PoolTxMultiSign.HasTransaction(hash[:]) {
			t.Fatalf("rewind did not restore %x", hash)
		}
		if record, _ := database.MainDB.Get(append(common.VoidedTxDBPrefix[:], hash[:]...)); len(record) > 0 {
			t.Fatalf("rewind left expiry marker for %x", hash)
		}
	}
}
