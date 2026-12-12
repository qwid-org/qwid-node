package transactionsPool

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/stretchr/testify/require"
)

// REV5-1: reloading a held pool fails when the inclusion mark or the signed
// original cannot be read, and a multisig add or remove whose batch faults
// leaves the pool in memory equal to its records.

func TestHeldPoolReloadReadFault(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	defer withInMemoryDB(t)()
	savedE, savedM := PoolTxEscrow, PoolTxMultiSign
	defer func() { PoolTxEscrow, PoolTxMultiSign = savedE, savedM }()

	t.Run("inclusion mark", func(t *testing.T) {
		tx := buildEscrowTx(1)
		require.NoError(t, tx.StoreToDBPoolTx(common.EscrowPoolDBPrefix[:]))
		stop := database.FailReadsForTest(common.IncludedTxDBPrefix)
		err := LoadEscrowPoolFromDB()
		stop()
		require.Error(t, err, "an unreadable inclusion mark was a quarantine")
	})
	t.Run("signed original", func(t *testing.T) {
		orig := buildEscrowTx(2)
		require.NoError(t, orig.StoreToDBPoolTx(common.TransactionDBPrefix[:]))
		held := orig
		held.Height++
		require.False(t, held.HashMatchesBody())
		require.NoError(t, held.StoreToDBPoolTx(common.EscrowPoolDBPrefix[:]))
		stop := database.FailReadsForTest(common.TransactionDBPrefix)
		err := LoadEscrowPoolFromDB()
		stop()
		require.Error(t, err, "an unreadable signed original was a quarantine")
	})
	t.Run("multisig inclusion mark", func(t *testing.T) {
		tx := multiSignTestTx(t, 3, common.EmptyHash())
		require.NoError(t, tx.StoreToDBPoolTx(common.MultiSignPoolDBPrefix[:]))
		stop := database.FailReadsForTest(common.IncludedTxDBPrefix)
		err := LoadMultiSignPoolFromDB()
		stop()
		require.Error(t, err, "an unreadable inclusion mark was a quarantine")
	})
}

func TestMultiSignBatchFaultKeepsMemoryAndDB(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	defer withInMemoryDB(t)()
	allowSyntheticMultiSignSignatures(t)
	withFreshMultiSignPool(t)
	require.NoError(t, BeginPendingPoolJournal(1))
	defer EndPendingPoolJournal()

	kept := multiSignTestTx(t, 1, common.EmptyHash())
	require.True(t, AddMultiSignTransaction(kept))

	for _, fault := range []database.BatchFault{database.BatchFaultBeforeWrite, database.BatchFaultAfterWrite} {
		t.Run(faultName(fault), func(t *testing.T) {
			t.Run("add", func(t *testing.T) {
				tx := multiSignTestTx(t, 10+int64(fault), common.EmptyHash())
				requireStorageFault(t, fault, func() { AddMultiSignTransaction(tx) })
				require.False(t, PoolTxMultiSign.HasTransaction(tx.Hash.GetBytes()))
				requirePoolMatchesDB(t, common.MultiSignPoolDBPrefix)
			})
			t.Run("remove", func(t *testing.T) {
				require.True(t, PoolTxMultiSign.HasTransaction(kept.Hash.GetBytes()))
				requireStorageFault(t, fault, func() { RemoveMultiSignTransaction(kept.Hash.GetBytes()) })
				require.True(t, PoolTxMultiSign.HasTransaction(kept.Hash.GetBytes()))
				requirePoolMatchesDB(t, common.MultiSignPoolDBPrefix)
			})
		})
	}
}

func faultName(f database.BatchFault) string {
	if f == database.BatchFaultAfterWrite {
		return "after write"
	}
	return "before write"
}

func requireStorageFault(t *testing.T, fault database.BatchFault, fn func()) {
	t.Helper()
	ran := false
	restore := database.SetBatchFaultForTest(func(tag string) database.BatchFault {
		if tag == "pending-pool-change" {
			ran = true
			return fault
		}
		return database.BatchFaultNone
	})
	defer restore()
	defer func() {
		r := recover()
		se, ok := r.(common.StorageError)
		require.True(t, ok, "recovered %#v, want a storage fault", r)
		require.Error(t, se.Err)
		require.True(t, ran, "the pending-pool batch was not written")
	}()
	fn()
	t.Fatal("the batch fault did not stop the pool change")
}

func requirePoolMatchesDB(t *testing.T, prefix [2]byte) {
	t.Helper()
	keys, err := database.MainDB.LoadAllKeys(prefix[:])
	require.NoError(t, err)
	inDB := map[string]string{}
	for _, k := range keys {
		if len(k) != len(prefix)+common.HashLength {
			continue
		}
		v, err := database.MainDB.Get(k)
		require.NoError(t, err)
		inDB[string(k[len(prefix):])] = string(v)
	}
	pool := PoolTxMultiSign
	if prefix == common.EscrowPoolDBPrefix {
		pool = PoolTxEscrow
	}
	for _, e := range pool.PeekEntries(common.MaxTransactionInPool) {
		got, ok := inDB[string(e.Transaction.Hash.GetBytes())]
		require.True(t, ok, "pooled %x has no record", e.Transaction.Hash.GetBytes()[:8])
		require.Equal(t, string(e.Transaction.GetBytes()), got)
		delete(inDB, string(e.Transaction.Hash.GetBytes()))
	}
	require.Empty(t, inDB, "a record has no pooled transaction")
}
