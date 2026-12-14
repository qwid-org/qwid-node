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

// An approval naming a transaction that is not pending - only the
// transaction archive (TT) holds it, as for one that settled - has no effect
// and is not a block error. The transaction is not reloaded into the pool
// (RF-1, protocol 3F-4): that fallback once rescued a node whose restart lost
// the pool, which persistence and the pending-pool journal now cover, and it
// put a settled transaction back pending to settle again.
func TestApprovalOfATransactionOnlyInTheArchiveDoesNothing(t *testing.T) {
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

	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	var sender [common.AddressLength]byte
	account.SetAccountForTest(account.Account{
		Address:            sender,
		Balance:            1000,
		MultiSignNumber:    2,
		MultiSignAddresses: [][common.AddressLength]byte{{1}, {2}},
	})

	main := msTestTx(t, 1, common.EmptyHash())
	if err := main.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
		t.Fatalf("StoreToDBPoolTx: %v", err)
	}

	conf := msTestTx(t, 2, main.GetHash())
	if err := ProcessTransactionsMultiSign(conf, 120, nil); err != nil {
		t.Fatalf("ProcessTransactionsMultiSign = %v; an approval of nothing pending is no block error", err)
	}
	if transactionsPool.PoolTxMultiSign.HasTransaction(main.GetHash().GetBytes()) {
		t.Fatal("the transaction was reloaded from the archive into the multisig pool")
	}
	if got := account.GetAccount(sender, 0).Balance; got != 1000 {
		t.Fatalf("the sender's balance moved: %d", got)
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

func TestFullMultisigPoolExpiresStoredOwnerAtActivation(t *testing.T) {
	defer account.TakeWriterForTest()()
	logger.InitLogger()
	withBalanceTestDB(t)
	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	oldPool, oldHeight := transactionsPool.PoolTxMultiSign, common.MultisigExpiryHeight
	t.Cleanup(func() {
		transactionsPool.PoolTxMultiSign, common.MultisigExpiryHeight = oldPool, oldHeight
	})
	pool := transactionsPool.NewTransactionPool(2, 2)
	transactionsPool.PoolTxMultiSign = pool
	main := msTestTx(t, 1, common.EmptyHash())
	approval := msTestTx(t, 2, main.Hash)
	transactionsPool.MarkTxIncluded(main.Hash[:], main.Height)
	transactionsPool.MarkTxIncluded(approval.Hash[:], approval.Height)
	account.SetAccountForTest(account.Account{Address: main.TxParam.Sender.ByteValue, Balance: 100})
	if !account.AccountStored(main.TxParam.Sender.ByteValue) || !transactionsPool.AddMultiSignTransaction(main) || !transactionsPool.AddMultiSignTransaction(approval) || pool.FreeSlots() != 0 {
		t.Fatal("failed to fill the pool for a stored owner")
	}
	activation := main.Height + common.MaxTransactionInMultiSigPool + 2
	common.MultisigExpiryHeight = activation
	expireMultisigGroups(activation - 1)
	if pool.FreeSlots() != 0 {
		t.Fatal("old rules must retain the stored owner's group")
	}
	expireMultisigGroups(activation)
	if pool.FreeSlots() != 2 {
		t.Fatal("expiry did not release the full group")
	}
	transactionsPool.PoolTxMultiSign = transactionsPool.NewTransactionPool(2, 2)
	if err := transactionsPool.LoadMultiSignPoolFromDB(); err != nil {
		t.Fatal(err)
	}
	if transactionsPool.PoolTxMultiSign.HasTransaction(main.Hash[:]) || transactionsPool.PoolTxMultiSign.HasTransaction(approval.Hash[:]) {
		t.Fatal("restart restored an expired group")
	}
	if err := transactionsPool.UndoPendingPoolsAbove(activation - 1); err != nil {
		t.Fatal(err)
	}
	for _, hash := range []common.Hash{main.Hash, approval.Hash} {
		if !transactionsPool.PoolTxMultiSign.HasTransaction(hash[:]) {
			t.Fatal("rewind lost a member of the group")
		}
	}
}
