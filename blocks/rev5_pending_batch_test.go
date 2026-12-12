package blocks

import (
	"sort"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/stretchr/testify/require"
)

// REV5-1: a pending-pool write is one batch. A fault in it is a local
// storage fault: the block is not applied, nobody is ban-counted, and the
// reset leaves the pools, their records and the void markers as the parent
// had them. Applying the block again matches a run that never faulted.

func TestPendingPoolBatchFaultStopsTheBlock(t *testing.T) {
	for _, fault := range []database.BatchFault{database.BatchFaultBeforeWrite, database.BatchFaultAfterWrite} {
		name := "before write"
		if fault == database.BatchFaultAfterWrite {
			name = "after write"
		}
		t.Run(name, func(t *testing.T) {
			t.Run("add", func(t *testing.T) { pendingPoolFault(t, fault, "add") })
			t.Run("settle", func(t *testing.T) { pendingPoolFault(t, fault, "settle") })
			t.Run("cancel", func(t *testing.T) { pendingPoolFault(t, fault, "cancel") })
		})
	}
}

// pendingPoolFault applies an inclusion and the block that takes the transfer
// out of the pool (settlement, or a cancellation), then does it again with
// the named block's pending-pool batch faulting: "add" is the inclusion,
// "settle" and "cancel" are the exit.
func pendingPoolFault(t *testing.T, fault database.BatchFault, which string) {
	t.Helper()
	delay := int64(1)
	if which == "cancel" {
		delay = 5
	}
	chain, held, parent := escrowChain(t, delay)
	h := parent.GetHeader().Height
	sealedI := realBlock(t, chain.op, h+1, parent, nil, seedOf(1), held)
	bI, err := applyRealBlock(t, sealedI, parent)
	require.NoError(t, err)

	var exit Block
	if which == "cancel" {
		exit = realBlock(t, chain.op, h+2, bI, seedOf(1), seedOf(2), escrowCancelTx(t, chain.x, held.Hash, h+2, 2))
	} else {
		exit = realBlock(t, chain.op, h+2, bI, seedOf(1), seedOf(2))
	}
	bExit, err := applyRealBlock(t, exit, bI)
	require.NoError(t, err)
	final := pendingSnapNow(t, bExit.GetHeader().Height)

	faultBlock, faultParent, faultHeight := sealedI, parent, h
	if which != "add" {
		faultBlock, faultParent, faultHeight = exit, bI, h+1
	}
	rewindTo(t, faultHeight, bExit.GetHeader().Height)
	atParent := pendingSnapNow(t, faultHeight)

	ran := false
	restore := database.SetBatchFaultForTest(func(tag string) database.BatchFault {
		if tag == "pending-pool-change" {
			ran = true
			return fault
		}
		return database.BatchFaultNone
	})
	_, err = applyRealBlock(t, faultBlock, faultParent)
	restore()
	require.ErrorIs(t, err, ErrLocalStorage)
	require.True(t, ran, "the pending-pool batch was not written")
	for _, hash := range faultBlock.TransactionsHashes {
		require.Zero(t, transactionsPool.PoolsTx.BanCount(hash.GetBytes()), "transaction %x ban-counted", hash.GetBytes()[:8])
		require.False(t, transactionsDefinition.CheckFromDBPoolTx(common.BadTransactionDBPrefix[:], hash.GetBytes()),
			"transaction %x marked bad", hash.GetBytes()[:8])
	}
	rewindTo(t, faultHeight, faultHeight)
	require.Equal(t, atParent, pendingSnapNow(t, faultHeight))

	var tip Block
	if which == "add" {
		bI2, err := applyRealBlock(t, sealedI, parent)
		require.NoError(t, err)
		tip, err = applyRealBlock(t, exit, bI2)
		require.NoError(t, err)
	} else {
		tip, err = applyRealBlock(t, exit, bI)
		require.NoError(t, err)
	}
	require.Equal(t, final, pendingSnapNow(t, tip.GetHeader().Height))
}

func TestPendingPoolCrashBeforePersistMatchesContinuous(t *testing.T) {
	chain, held, parent := escrowChain(t, 1)
	h := parent.GetHeader().Height
	sealedI := realBlock(t, chain.op, h+1, parent, nil, seedOf(1), held)
	bI, err := applyRealBlock(t, sealedI, parent)
	require.NoError(t, err)
	sealedS := realBlock(t, chain.op, h+2, bI, seedOf(1), seedOf(2))
	bS, err := applyRealBlock(t, sealedS, bI)
	require.NoError(t, err)
	final := pendingSnapNow(t, bS.GetHeader().Height)

	rewindTo(t, h, bS.GetHeader().Height)
	// The pool batch of I committed with the block; the state persist did not.
	if _, err := applyUnpersisted(t, sealedI, parent); err != nil {
		t.Fatal(err)
	}
	rewindTo(t, h, h+1)
	transactionsPool.PoolTxEscrow = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 1)
	transactionsPool.PoolTxMultiSign = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 2)
	require.NoError(t, transactionsPool.LoadEscrowPoolFromDB())
	require.NoError(t, transactionsPool.LoadMultiSignPoolFromDB())
	require.False(t, transactionsPool.PoolTxEscrow.HasTransaction(held.Hash.GetBytes()), "the reload kept a transfer the rewind removed")

	bI2, err := applyRealBlock(t, sealedI, parent)
	require.NoError(t, err)
	sealedS = realBlock(t, chain.op, h+2, bI2, seedOf(1), seedOf(2))
	bS2, err := applyRealBlock(t, sealedS, bI2)
	require.NoError(t, err)
	require.Equal(t, final, pendingSnapNow(t, bS2.GetHeader().Height))
}

type pendingSnap struct {
	root   common.Hash
	escrow []string
	multi  []string
	ep     map[string]string
	mp     map[string]string
	cx     map[string]string
}

func pendingSnapNow(t *testing.T, height int64) pendingSnap {
	t.Helper()
	return pendingSnap{
		root:   stateRootNow(t, height),
		escrow: heldPoolHashes(transactionsPool.PoolTxEscrow),
		multi:  heldPoolHashes(transactionsPool.PoolTxMultiSign),
		ep:     prefixRecords(t, common.EscrowPoolDBPrefix),
		mp:     prefixRecords(t, common.MultiSignPoolDBPrefix),
		cx:     prefixRecords(t, common.VoidedTxDBPrefix),
	}
}

func heldPoolHashes(p *transactionsPool.TransactionPool) []string {
	var out []string
	for _, e := range p.PeekEntries(common.MaxTransactionInPool) {
		out = append(out, e.Transaction.Hash.GetHex())
	}
	sort.Strings(out)
	return out
}

func prefixRecords(t *testing.T, prefix [2]byte) map[string]string {
	t.Helper()
	keys, err := database.MainDB.LoadAllKeys(prefix[:])
	require.NoError(t, err)
	out := map[string]string{}
	for _, k := range keys {
		v, err := database.MainDB.Get(k)
		require.NoError(t, err)
		out[string(k)] = string(v)
	}
	return out
}

func escrowChain(t *testing.T, delay int64) (*faultChain, transactionsDefinition.Transaction, Block) {
	t.Helper()
	c := newFaultChain(t, func(_, x stageBKey) {
		acc := account.GetAccount(x.addr.ByteValue, 0)
		acc.TransactionDelay = delay
		account.SetAccountForTest(acc)
	})
	h := c.parent.GetHeader().Height
	held := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: c.x.addr, SendingTime: 1, Nonce: 1},
		TxData:  transactionsDefinition.TxData{Recipient: testAddress(0xd8), Amount: 7_000},
		Height:  h, GasPrice: 1, GasUsage: 100000,
	}
	require.NoError(t, transactionsDefinition.ApplyHoldFee(&held, common.HoldFee(delay)))
	c.x.sign(t, &held)
	return c, held, c.parent
}

func escrowCancelTx(t *testing.T, k stageBKey, target common.Hash, height, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: k.addr, OptData: transactionsDefinition.CancellationOptData(target)},
		Height:  height, GasPrice: 1, GasUsage: 100000,
	}
	k.sign(t, &tx)
	return tx
}
