package serverrpc

import (
	"encoding/json"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/stretchr/testify/require"
)

func TestSTATReportsNativeSupplyComponents(t *testing.T) {
	logger.InitLogger()
	viewTestTip(t, 0)
	c := wiredchain.New(t)
	c.Next(t)
	statistics.InitStatsManager()
	var reply []byte
	handleSTAT(nil, &reply)
	require.Greater(t, len(reply), 2)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(reply[2:], &fields))
	sums := account.Totals()
	for k, want := range map[string]int64{"height": c.Tip.GetHeader().Height, "balances": sums.Balances, "staked": sums.Staked, "rewards": sums.Rewards} {
		require.Contains(t, fields, k)
		var got int64
		require.NoError(t, json.Unmarshal(fields[k], &got))
		require.Equal(t, want, got, k)
	}
}
