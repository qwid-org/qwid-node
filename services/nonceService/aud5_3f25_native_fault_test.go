package nonceServices

import (
	"bytes"
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/stretchr/testify/require"
	"sync/atomic"
	"testing"
)

func TestNativeFaultAtLiveBlockHandler(t *testing.T) {
	c, charges := wiredNode(t)
	tx := c.Tx(t, c.Op.Addr, nil)
	parent := c.Tip
	bl := c.Seal(t, parent, tx)
	c.Restamp(t, &bl, parent, wiredchain.LiveSecond(t, parent, bl.GetHeader().DelegatedAccount, bl.GetHeader().Height, bl.GetHeader().Difficulty))
	blocks.State.Native().SetCacheSizeForTest(0)
	key := append([]byte{'N', 'V', account.TypeAccount}, c.X.Addr.ByteValue[:]...)
	var hits atomic.Int64
	stop := database.FailReadsWhereForTest(func(k []byte) bool {
		if bytes.Equal(k, key) {
			hits.Add(1)
			return true
		}
		return false
	})
	defer stop()
	msg := services.GenerateBlockMessage(bl).GetBytes()
	OnMessage(faultPeer, msg)
	require.Positive(t, hits.Load())
	require.Equal(t, parent.GetHeader().Height, common.GetHeight())
	require.Zero(t, *charges)
	require.Zero(t, transactionsPool.PoolsTx.BanCount(tx.Hash[:]))
	stop()
	OnMessage(faultPeer, msg)
	require.Equal(t, bl.GetHeader().Height, common.GetHeight())
}
