package handlers

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestExplorerRewardAmounts(t *testing.T) {
	_, _, _, rows, err := stakingFromACCS(account.EncodePositions([]account.StakingPosition{{ID: 1, Accrued: 80, Entry: account.StakingEntry{Stake: 1, Rewards: 240}}}))
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, 0.00000240, rows[0].Settled)
	require.Equal(t, 0.00000080, rows[0].Accrued)
	require.Equal(t, 0.00000320, rows[0].Withdrawable)
}
