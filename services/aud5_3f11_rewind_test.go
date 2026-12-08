package services

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestCountersSurviveSnapshotAndRewind(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withTempDB(t)
	t.Cleanup(account.SnapshotStateForTest())
	oldHeight := common.GetHeight()
	t.Cleanup(func() { common.SetHeight(oldHeight) })
	blocks.InitStateDB()
	account.ResetStateForTest()
	addr := [20]byte{51}
	for h := int64(0); h <= 8; h++ {
		account.AddTransactionsRecipient(addr, common.Hash{byte(h)})
		account.AddTransactionsSender(addr, common.Hash{byte(h + 1)})
		account.AppendStakingEvent(addr, account.StakingEvent{Kind: account.EventStake, ID: 2, Height: h, Amount: 10 + h})
		require.NoError(t, account.StoreAccounts(h))
		require.NoError(t, account.StoreStakingAccounts(h))
		require.NoError(t, account.StoreViewInputs(h))
		require.NoError(t, account.StoreDexAccounts(h))
		storeTestBlock(t, h, 0, 0)
		require.NoError(t, blocks.PersistEVMState(h))
	}
	common.SetHeight(8)
	ResetAccountsAndBlocksSync(5)
	require.Equal(t, int64(5), common.GetHeight())
	sent, received, _ := account.HistoryCounters(addr)
	require.Equal(t, int64(6), sent)
	require.Equal(t, int64(6), received)
	require.False(t, account.AccountStored(addr))
	require.Equal(t, []common.Hash{{5}}, account.GetTxHistoryReceived(addr, 1))
	require.NoError(t, blocks.VerifyStateCommit(5))
	_, _, count := account.HistoryCounters(addr)
	require.Equal(t, int64(5), count)
	account.AppendStakingEvent(addr, account.StakingEvent{Kind: account.EventUnstake, ID: 2, Height: 6, Amount: 17})
	events, seqs, next, err := account.ReadStakingEvents(addr, 0, 2)
	require.NoError(t, err)
	require.Equal(t, []int64{5, 4}, seqs)
	require.Equal(t, int64(4), next)
	require.Equal(t, account.EventUnstake, events[0].Kind)
	require.Equal(t, account.EventStake, events[1].Kind)
}
