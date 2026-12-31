package blocks

import (
	"errors"
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestNativeFaultAtHeldTxRefusal(t *testing.T) {
	withBalanceTestDB(t)
	injected := errors.New("injected NV read failure")
	fault := &stateDB.FaultingBackend{Prefix: common.NativeValueDBPrefix[:], Err: injected}
	// The account store stays bound to this backend after the test: a fault
	// left on would fail the next test's native reads.
	t.Cleanup(func() { fault.Enabled.Store(false) })
	defer WrapStateBackendForTest(func(b stateDB.Backend) stateDB.Backend { fault.Backend = b; return fault })()
	InitStateDB()
	defer account.BindStoreForTest(State.Native())()
	State.Native().SetCacheSizeForTest(0)
	tx := transactionsDefinition.Transaction{}
	tx.TxParam.Sender.ByteValue[0] = 1
	fault.Enabled.Store(true)
	err := HeldTxRefusal(tx, nil)
	require.ErrorIs(t, err, ErrLocalStorage)
	require.ErrorIs(t, err, injected)
}

func TestCorruptNativeValueIsLocalFault(t *testing.T) {
	withBalanceTestDB(t)
	InitStateDB()
	defer account.BindStoreForTest(State.Native())()
	tx := transactionsDefinition.Transaction{}
	tx.TxParam.Sender.ByteValue[0] = 2
	key := append([]byte{'N', 'V', account.TypeAccount}, tx.TxParam.Sender.ByteValue[:]...)
	require.NoError(t, database.MainDB.Put(key, []byte{0xff}))
	require.ErrorIs(t, HeldTxRefusal(tx, nil), ErrLocalStorage)
}

func TestNativeFaultOnlyAffectsReadersOfTheFailedRecords(t *testing.T) {
	withBalanceTestDB(t)
	fault := &stateDB.FaultingBackend{Prefix: common.NativeValueDBPrefix[:], Err: errors.New("NV unavailable")}
	t.Cleanup(func() { fault.Enabled.Store(false) })
	defer WrapStateBackendForTest(func(b stateDB.Backend) stateDB.Backend { fault.Backend = b; return fault })()
	InitStateDB()
	defer account.BindStoreForTest(State.Native())()
	State.Native().SetCacheSizeForTest(0)
	token := common.Address{ByteValue: [20]byte{3}}
	require.NoError(t, State.RegisterNewToken(token, "Token", "T", 8, 0))
	root, err := ComputeStateRoot()
	require.NoError(t, err)
	b := Block{}
	b.BaseBlock.BaseHeader.Height = 1
	b.BaseBlock.BaseHeader.StateRoot = root
	order := transactionsDefinition.Transaction{TxData: transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(515)}, ContractAddress: token}
	storeTipBlock(t, 1)
	require.NoError(t, PersistState(1))
	fault.Enabled.Store(true)
	require.NoError(t, VerifyStateRoot(b))
	require.NoError(t, DexOrderRefusal(order))
	require.ErrorIs(t, HeldTxRefusal(order, nil), ErrLocalStorage)
}

func TestNativeFaultAtEveryBlocksEntryPoint(t *testing.T) {
	c := newFaultChain(t)
	h := c.parent.GetHeader().Height
	tx := signedTx(t, c.x, testAddress(0xd7), 5000, h, 1)
	bl := realBlock(t, c.op, h+1, c.parent, nil, seedOf(1), tx)
	freshMainPool(t, tx)
	State.Native().SetCacheSizeForTest(0)
	before := stateRootNow(t, h)
	tree, err := CheckBaseBlock(bl, c.parent, true)
	require.NoError(t, err)
	defer tree.Destroy()
	stop := database.FailReadsWhereForTest(func(key []byte) bool { return len(key) >= 3 && string(key[:3]) == "NV\x01" })
	defer stop()
	require.Empty(t, FilterUnbuildableTransactions([]transactionsDefinition.Transaction{tx}, h+1))
	require.Empty(t, AssembleCandidate([]transactionsDefinition.Transaction{tx}, h+1))
	require.True(t, transactionsPool.PoolsTx.TransactionExists(tx.Hash[:]))
	require.ErrorIs(t, HeldTxRefusal(tx, nil), ErrLocalStorage)
	common.BlockMutex.Lock()
	err = CheckBlockAndTransferFunds(&bl, c.parent, tree, true)
	common.BlockMutex.Unlock()
	require.ErrorIs(t, err, ErrLocalStorage)
	stop()
	rewindTo(t, h, h)
	require.Equal(t, before, stateRootNow(t, h))
	require.Zero(t, transactionsPool.PoolsTx.BanCount(tx.Hash[:]))
	require.False(t, transactionsDefinition.CheckFromDBPoolTx(common.BadTransactionDBPrefix[:], tx.Hash[:]))
}
