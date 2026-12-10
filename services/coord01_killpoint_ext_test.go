package services_test

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/stretchr/testify/require"
)

// R2-COORD-01 reached by a crash instead of a fork rewind (fix plan 05; the
// research test TestResearchR4StateKillBetweenBlockAndPersistPoint): the node
// stops between StoreBlock (BI, BH, IX) and the persist point, start-up
// removes the block and its IX marks, and the block's transactions keep their
// TT bodies. They are no longer on our chain: admission takes them again
// (DETS reads the same IX predicate, TestOnChainParity), and the block still
// applies afterwards.
func TestOrphanedByKillPointIsAdmittedAgain(t *testing.T) {
	r := services.RunBelowTipForTest(t, 4)
	h := r.Tip()
	last := r.Above[len(r.Above)-1]
	require.NotEmpty(t, last.TransactionsHashes)
	fatal := wiredchain.StopOnFatal(t)
	ran := services.FaultOnceForTest(t, stateDB.PersistBatchTag, database.BatchFaultBeforeWrite)
	require.True(t, wiredchain.RunUntilFatal(func() {
		wiredchain.ApplyLive(t, last, services.LastBlockOfForTest(t, h-1))
	}))
	require.True(t, ran())
	require.Len(t, *fatal, 1)

	require.Equal(t, h-1, services.RestartForTest(t))
	for _, x := range last.TransactionsHashes {
		hb := x.GetBytes()
		_, included, err := transactionsPool.LookupIncludedTxHeight(hb)
		require.NoError(t, err)
		require.False(t, included, "IX of the removed block survived the start-up")
		tx, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionDBPrefix[:], hb)
		require.NoError(t, err, "the TT body is kept")
		require.False(t, transactionsPool.PoolsTx.HasTransaction(hb))
		require.NoError(t, transactionServices.AdmitLocalTransactions([]transactionsDefinition.Transaction{tx}))
		require.True(t, transactionsPool.PoolsTx.HasTransaction(hb), "R2-COORD-01: the orphaned transaction was answered already known")
	}
	_, err := wiredchain.ApplyLive(t, last, services.LastBlockOfForTest(t, h-1))
	require.NoError(t, err, "block h cannot be applied again after the stop")
	r.CheckTip(t, "re-applied after the stop")
	for _, x := range last.TransactionsHashes {
		_, included, err := transactionsPool.LookupIncludedTxHeight(x.GetBytes())
		require.NoError(t, err)
		require.True(t, included)
	}
}
