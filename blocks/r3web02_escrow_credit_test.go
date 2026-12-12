package blocks

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/stretchr/testify/require"
)

// R3-WEB-02: the node-local escrow record (account.EscrowCredit, NV type
// 0x41) the sale's attesters read through RPC CRED. Inclusion writes the
// height and time of the including block, a credit of the recipient the
// height and time of the settling block; every other way out of the escrow
// pool removes the record, and a credit without its inclusion record writes
// nothing.

// escrowCreditUnit: sender (delay 20, funded) sent amount to recipient,
// included at height 100, time 1000.
func escrowCreditUnit(t *testing.T) (sender, recipient common.Address, tx transactionsDefinition.Transaction) {
	t.Helper()
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	withBalanceTestDB(t)
	initTestAccounts()
	withFreshHeldPools(t)
	sender, recipient = testAddress(31), testAddress(32)
	account.SetAccountForTest(account.Account{Address: sender.ByteValue, Balance: 1_000_000_000, TransactionDelay: 20})
	tx = transferTx(t, sender, recipient, 100_000_000, common.EmptyHash(), 31)
	require.NoError(t, ProcessTransaction(tx, 100, 1000))
	c, ok := account.GetEscrowCredit([32]byte(tx.Hash))
	require.True(t, ok, "inclusion wrote no record")
	require.Equal(t, account.EscrowCredit{Included: 100, IncludedTime: 1000}, c)
	return sender, recipient, tx
}

func TestEscrowCreditRecordsInclusionAndCredit(t *testing.T) {
	defer account.TakeWriterForTest()()
	_, recipient, tx := escrowCreditUnit(t)
	require.NoError(t, ProcessTransactionsEscrow(119, 1190, nil))
	c, _ := account.GetEscrowCredit([32]byte(tx.Hash))
	require.False(t, c.IsSettled(), "settled before the delay")
	require.NoError(t, ProcessTransactionsEscrow(120, 1200, nil))
	c, ok := account.GetEscrowCredit([32]byte(tx.Hash))
	require.True(t, ok)
	require.Equal(t, account.EscrowCredit{Included: 100, IncludedTime: 1000, Settled: 120, SettledTime: 1200}, c)
	require.Equal(t, int64(100_000_000), balanceOf(t, recipient))
}

func TestEscrowCreditOnlyForACredit(t *testing.T) {
	cancel := func(t *testing.T, sender common.Address, target common.Hash) {
		t.Helper()
		c := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 2, Nonce: 2},
			TxData:  transactionsDefinition.TxData{Recipient: sender, OptData: transactionsDefinition.CancellationOptData(target)},
			Height:  110, GasPrice: 1, GasUsage: 1,
		}
		require.NoError(t, c.CalcHashAndSet())
		require.NoError(t, ProcessTransaction(c, 110, 1100))
	}
	voidMarker := func(t *testing.T, h common.Hash) bool {
		t.Helper()
		_, found, err := database.MainDB.GetOptional(append(common.VoidedTxDBPrefix[:], h.GetBytes()...))
		require.NoError(t, err)
		return found
	}
	noRecord := func(t *testing.T, h common.Hash, recipient common.Address) {
		t.Helper()
		_, ok := account.GetEscrowCredit([32]byte(h))
		require.False(t, ok, "a record without a credit")
		require.NoError(t, ProcessTransactionsEscrow(120, 1200, nil))
		_, ok = account.GetEscrowCredit([32]byte(h))
		require.False(t, ok, "a record after the settlement block")
		require.Zero(t, balanceOf(t, recipient))
	}

	// A failed debit at settlement voids the transfer (review sale02-followup
	// N4): the CX record VOID answers names the block, no credit record is
	// left, and undoing that block's pool changes restores the entry and
	// clears the marker, as for a cancellation.
	t.Run("failed debit", func(t *testing.T) {
		defer account.TakeWriterForTest()()
		sender, recipient, tx := escrowCreditUnit(t)
		account.SetBalance(sender.ByteValue, 0)
		transactionsPool.BeginPendingPoolJournal(120)
		require.NoError(t, ProcessTransactionsEscrow(120, 1200, nil))
		transactionsPool.EndPendingPoolJournal()
		_, ok := account.GetEscrowCredit([32]byte(tx.Hash))
		require.False(t, ok, "a failed debit left a record")
		require.Zero(t, balanceOf(t, recipient))
		require.False(t, transactionsPool.PoolTxEscrow.HasTransaction(tx.Hash.GetBytes()))
		record, err := database.MainDB.Get(append(common.VoidedTxDBPrefix[:], tx.Hash.GetBytes()...))
		require.NoError(t, err, "a failed debit left no void marker")
		require.Equal(t, common.VoidedRecord(120, common.VoidedExpired), record)

		transactionsPool.UndoPendingPoolsAbove(119)
		require.True(t, transactionsPool.PoolTxEscrow.HasTransaction(tx.Hash.GetBytes()), "the rewind did not restore the entry")
		require.False(t, voidMarker(t, tx.Hash), "the rewind left the void marker")
	})
	t.Run("cancellation", func(t *testing.T) {
		defer account.TakeWriterForTest()()
		sender, recipient, tx := escrowCreditUnit(t)
		cancel(t, sender, tx.Hash)
		require.True(t, voidMarker(t, tx.Hash))
		noRecord(t, tx.Hash, recipient)
	})
	t.Run("cancellation whose CX write fails", func(t *testing.T) {
		defer account.TakeWriterForTest()()
		sender, _, tx := escrowCreditUnit(t)
		saved := putVoidMarker
		putVoidMarker = func([]byte, []byte) error { return errors.New("injected CX write failure") }
		defer func() { putVoidMarker = saved }()
		func() {
			defer func() {
				r := recover()
				se, ok := r.(common.StorageError)
				require.True(t, ok, "recovered %#v, want a local fault and the block not applied", r)
				require.EqualError(t, se.Err, "injected CX write failure")
			}()
			c := transactionsDefinition.Transaction{
				TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 2, Nonce: 2},
				TxData:  transactionsDefinition.TxData{Recipient: sender, OptData: transactionsDefinition.CancellationOptData(tx.Hash)},
				Height:  110, GasPrice: 1, GasUsage: 1,
			}
			require.NoError(t, c.CalcHashAndSet())
			require.NoError(t, ProcessTransaction(c, 110, 1100))
			t.Fatal("a failed void marker applied the cancellation")
		}()
		require.False(t, voidMarker(t, tx.Hash), "the CX write did not fail")
	})
	t.Run("credit without its inclusion record", func(t *testing.T) {
		defer account.TakeWriterForTest()()
		_, recipient, tx := escrowCreditUnit(t)
		account.SetEscrowCredit([32]byte(tx.Hash), account.EscrowCredit{})
		require.NoError(t, ProcessTransactionsEscrow(120, 1200, nil))
		require.Equal(t, int64(100_000_000), balanceOf(t, recipient), "the transfer did not settle")
		_, ok := account.GetEscrowCredit([32]byte(tx.Hash))
		require.False(t, ok, "a credit record with a guessed inclusion")
	})
}

// escrowBlocks is a stored chain at base whose sender x is an escrow account
// (delay 1) and the two blocks that include x's transfer (I = base+1) and
// credit it (S = base+2), sealed, not applied.
type escrowBlocks struct {
	c     *faultChain
	held  transactionsDefinition.Transaction
	hash  [32]byte
	recip common.Address
}

func newEscrowBlocks(t *testing.T) *escrowBlocks {
	t.Helper()
	c := newFaultChain(t, func(_, x stageBKey) {
		acc := account.GetAccount(x.addr.ByteValue, 0)
		acc.TransactionDelay = 1
		account.SetAccountForTest(acc)
	})
	h := c.parent.GetHeader().Height
	e := &escrowBlocks{c: c, recip: testAddress(0xd8)}
	e.held = transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: c.x.addr, SendingTime: 1, Nonce: 1},
		TxData:  transactionsDefinition.TxData{Recipient: e.recip, Amount: 7_000},
		Height:  h, GasPrice: 1, GasUsage: 100000,
	}
	require.NoError(t, transactionsDefinition.ApplyHoldFee(&e.held, common.HoldFee(1)))
	c.x.sign(t, &e.held)
	e.hash = [32]byte(e.held.Hash)
	return e
}

// applyUnpersisted is applyRealBlock without the persist point: a block of
// a sync batch, or a live block before its commit.
func applyUnpersisted(t *testing.T, bl, parent Block) (Block, error) {
	t.Helper()
	defer account.TakeWriterForTest()()
	tree, err := CheckBaseBlock(bl, parent, true)
	if err != nil {
		return bl, err
	}
	defer tree.Destroy()
	if err := CheckBlockAndTransferFunds(&bl, parent, tree, true); err != nil {
		return bl, err
	}
	require.NoError(t, bl.StoreBlock())
	return bl, nil
}

func persistedCredit(t *testing.T, hash [32]byte) (account.EscrowCredit, bool) {
	t.Helper()
	c, ok, err := PersistedEscrowCredit(hash)
	require.NoError(t, err)
	return c, ok
}

// TestEscrowCreditThroughBlocks: the record through real block application
// - its times are the including and the settling block's -, never in the
// state root (live and in a sync batch: a block declaring the state root
// without the record is accepted with it, and the reverse), undone by a
// rewind and a discard, and never guessed.
func TestEscrowCreditThroughBlocks(t *testing.T) {
	e := newEscrowBlocks(t)
	c := e.c
	h := c.parent.GetHeader().Height
	sealedI := realBlock(t, c.op, h+1, c.parent, nil, seedOf(1), e.held)
	bI, err := applyRealBlock(t, sealedI, c.parent)
	require.NoError(t, err)
	included := account.EscrowCredit{Included: h + 1, IncludedTime: bI.GetBlockTimeStamp()}
	got, ok := persistedCredit(t, e.hash)
	require.True(t, ok)
	require.Equal(t, included, got)
	rootI := stateRootNow(t, h+1)
	sealedS := realBlock(t, c.op, h+2, bI, seedOf(1), seedOf(2))
	bS, err := applyRealBlock(t, sealedS, bI)
	require.NoError(t, err)
	settled := included
	settled.Settled, settled.SettledTime = h+2, bS.GetBlockTimeStamp()
	got, ok = persistedCredit(t, e.hash)
	require.True(t, ok)
	require.Equal(t, settled, got)
	require.Equal(t, int64(7_000), balanceOf(t, e.recip))
	rootS := stateRootNow(t, h+2)
	// DETS shows the TT body: it hashes to its hash although inclusion reset
	// the pooled copy's height (S4-02), so saleBot attest can tie the body's
	// sender, nonce, recipient and amount to the hash it approves.
	body, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionDBPrefix[:], e.hash[:])
	require.NoError(t, err)
	require.True(t, body.HashMatchesBody(), "the archived body does not hash to its key")

	// Rewind to I: the credit undone, the inclusion kept.
	rewindTo(t, h+1, h+2)
	got, ok = persistedCredit(t, e.hash)
	require.True(t, ok)
	require.Equal(t, included, got)
	require.Equal(t, rootI, stateRootNow(t, h+1))

	// Discard: S applied, not persisted, then the reset to I.
	_, err = applyUnpersisted(t, sealedS, bI)
	require.NoError(t, err)
	live, _ := account.GetEscrowCredit(e.hash)
	require.Equal(t, settled, live)
	rewindTo(t, h+1, h+2)
	live, _ = account.GetEscrowCredit(e.hash)
	require.Equal(t, included, live, "the discard kept the credit")

	// A read fault of the record leaves the block unapplied and no credit.
	State.Native().SetCacheSizeForTest(0)
	stop := database.FailReadsWhereForTest(func(k []byte) bool {
		return len(k) >= 3 && string(k[:3]) == string([]byte{'N', 'V', account.TypeEscrowCredit})
	})
	_, err = applyUnpersisted(t, sealedS, bI)
	stop()
	require.ErrorIs(t, err, ErrLocalStorage)
	rewindTo(t, h+1, h+1)
	got, _ = persistedCredit(t, e.hash)
	require.Equal(t, included, got, "a read fault left a credit")

	// Without the inclusion record S is accepted - its declared root is
	// the state's without 0x41 - and writes no credit (never a guessed
	// time); the root after it is the one with the credit.
	dropRecord := func() {
		defer account.TakeWriterForTest()()
		account.SetEscrowCredit(e.hash, account.EscrowCredit{})
	}
	dropRecord()
	require.Equal(t, rootI, stateRootNow(t, h+1), "0x41 is in the state root")
	_, err = applyRealBlock(t, sealedS, bI)
	require.NoError(t, err)
	_, ok = persistedCredit(t, e.hash)
	require.False(t, ok, "a credit without its inclusion record")
	require.Equal(t, rootS, stateRootNow(t, h+2), "0x41 is in the state root")

	// Sync batch: I and S applied in one batch, persisted once at its end.
	for _, drop := range []bool{false, true} {
		rewindTo(t, h, h+2)
		_, ok = persistedCredit(t, e.hash)
		require.False(t, ok, "the rewind below the inclusion kept the record")
		func() {
			defer transactionsPool.BeginBlockBatch()()
			pooled(t, e.held)
			_, err := applyUnpersisted(t, sealedI, c.parent)
			require.NoError(t, err)
			if drop {
				dropRecord()
			}
			_, err = applyUnpersisted(t, sealedS, bI)
			require.NoError(t, err)
		}()
		require.NoError(t, PersistState(h+2))
		require.Equal(t, rootS, stateRootNow(t, h+2), "batch: 0x41 is in the state root")
		got, ok = persistedCredit(t, e.hash)
		if drop {
			require.False(t, ok, "batch: a credit without its inclusion record")
		} else {
			require.True(t, ok)
			require.Equal(t, settled, got, "batch: the credit's times")
		}
	}
}
