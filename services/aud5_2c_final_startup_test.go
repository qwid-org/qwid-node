package services

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/stretchr/testify/require"
)

// Stage 2C final fix wave, M-3: a start-up that cannot install the tip
// block's signature schemes must not go on under stale schemes (it would
// refuse honest transactions and penalise the relays). checkMainChain
// reports it as errTipSchemesUnreadable, which SetBlockHeightAfterCheck
// makes fatal; a fresh database and a readable tip start as before.
func TestStartupRefusesATipWhoseSchemesCannotBeRead(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()

	// Only the genesis block stored: nothing to install, start at 0.
	withTempDB(t)
	storeLinkedChain(t, 0, func(int64) bool { return true })
	h, err := checkMainChain()
	require.NoError(t, err, "a fresh database")
	require.Equal(t, int64(0), h)

	// A readable tip mid-chain (empty slots: "unchanged"). checkMainChain
	// would go on to select the wallet, which reads the wallet directory:
	// the install step is checked alone.
	withTempDB(t)
	storeLinkedChain(t, 5, func(int64) bool { return true })
	require.NoError(t, installTipSchemes(5), "a readable tip")

	// The tip's slot config cannot be decoded.
	withTempDB(t)
	storeLinkedChain(t, 5, func(h int64) bool { return h < 5 })
	tip, err := blocks.LoadBlock(5)
	require.NoError(t, err)
	tip.BaseBlock.BaseHeader.Encryption1 = []byte{1, 2, 3}
	tip.BlockHash, err = tip.CalcBlockHash()
	require.NoError(t, err)
	require.NoError(t, tip.StoreBlock())
	require.NoError(t, blocks.PersistState(5))
	require.NoError(t, checkBlockConsistency(5), "setup: the tip is otherwise consistent")
	require.True(t, errors.Is(installTipSchemes(5), errTipSchemesUnreadable))
	_, err = checkMainChain()
	require.Error(t, err, "start-up went on with the tip's schemes unreadable")
	require.True(t, errors.Is(err, errTipSchemesUnreadable), "error %v", err)
}
