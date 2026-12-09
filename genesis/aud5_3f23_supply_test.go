package genesis

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/stretchr/testify/require"
	"math"
	"testing"
)

func TestGenesisSupplyBeforePersist(t *testing.T) {
	totals := account.SupplyTotals{Balances: 5, Staked: 6, Rewards: 7}
	require.NoError(t, checkGenesisSupply(totals, 2, 20))
	require.EqualError(t, checkGenesisSupply(totals, 2, 19), "genesis: the state totals 20 differ from the supply 19")
	require.ErrorContains(t, checkGenesisSupply(account.SupplyTotals{Balances: math.MaxInt64}, 1, math.MinInt64), "overflow")
}
