package services

import (
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/stretchr/testify/require"
)

// Signed blocks through block application: a chain that carries 0.1 USD per
// QWD goes on without a price from the set block, refuses the old carried
// price there and a missing one before it, and does the same after a rewind.
func TestBlocksCarryNoPriceFromTheSetBlock(t *testing.T) {
	const old = int64(10_000_000)
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	withTempDB(t)
	savedHeight := common.GetHeight()
	t.Cleanup(func() { common.SetHeight(savedHeight) })
	from := wiredchain.Base + 4
	t.Cleanup(oracles.SetNoPriceFromForTest(from))
	c := wiredchain.New(t)
	c.Tip.BaseBlock.PriceOracle = old

	refused := func(price int64) {
		t.Helper()
		bl := c.SealSibling(t, c.Tip)
		require.NotEqual(t, price, bl.BaseBlock.PriceOracle)
		bl.BaseBlock.PriceOracle = price
		c.Reseal(t, &bl)
		_, err := wiredchain.ApplyLive(t, bl, c.Tip)
		require.ErrorContains(t, err, "price oracle check fails")
	}
	for c.Tip.GetHeader().Height < from-1 {
		refused(0)
		require.Equal(t, old, c.Next(t).BaseBlock.PriceOracle)
	}
	last := c.Tip
	var after []blocks.Block
	for i := 0; i < 3; i++ {
		refused(old)
		after = append(after, c.Next(t))
		require.Zero(t, c.Tip.BaseBlock.PriceOracle)
	}

	ResetAccountsAndBlocksSync(from - 1)
	stored, err := blocks.LoadBlock(from - 1)
	require.NoError(t, err)
	require.Equal(t, old, stored.BaseBlock.PriceOracle, "an old block lost its price")
	parent := last
	for _, bl := range after {
		parent, err = wiredchain.ApplyLive(t, bl, parent)
		require.NoError(t, err)
	}
	require.Equal(t, from+2, common.GetHeight())
}
