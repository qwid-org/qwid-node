package services

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/stretchr/testify/require"
)

// HOSTSUPPLY-09: a database without block 0 that still holds a chain stops
// start-up at once, naming what it found - never the genesis path, which
// stopped later on a FATAL blaming the genesis supply, and never the wipe
// prompt. A database holding only what an interrupted first genesis writes
// (transaction bodies, key-registry records) is still a fresh node.
func TestStartUpWithoutBlock0OverAChainStops(t *testing.T) {
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)

	put := func(t *testing.T, k []byte) { require.NoError(t, database.MainDB.Put(k, make([]byte, 32))) }
	block0 := append(append([]byte{}, common.BlockByHeightDBPrefix[:]...), common.GetByteInt64(0)...)

	for _, c := range []struct {
		name    string
		prepare func(t *testing.T)
		found   string
	}{
		{"blocks above 0 stored", func(t *testing.T) {
			storeEVMChain(t, 5, func(int64) bool { return true })
			require.NoError(t, database.MainDB.Delete(block0))
		}, "persisted at height 5"},
		{"only a state commit marker left", func(t *testing.T) {
			blocks.InitStateDB()
			put(t, append(append([]byte{}, common.StateCommitDBPrefix[:]...), common.GetByteInt64(3)...))
		}, "state commit markers"},
		{"only a block body left", func(t *testing.T) {
			blocks.InitStateDB()
			put(t, append(append([]byte{}, common.BlocksDBPrefix[:]...), make([]byte, 32)...))
		}, "stored blocks"},
		{"only stored blocks left", func(t *testing.T) {
			storeEVMChain(t, 5, func(int64) bool { return false })
			require.NoError(t, database.MainDB.Delete(block0))
		}, "blocks indexed by height"},
	} {
		t.Run(c.name, func(t *testing.T) {
			withTempDB(t)
			c.prepare(t)

			h, err := checkMainChain()

			require.Equal(t, int64(-1), h)
			require.True(t, errors.Is(err, errGenesisBlockMissing), "error %v", err)
			msg, stop := startupStopMessage(err)
			require.True(t, stop, "start-up did not stop: %v", err)
			require.Contains(t, msg, c.found)
			require.Contains(t, msg, "not the wallets")
			_, found, gerr := database.MainDB.GetOptional(block0)
			require.NoError(t, gerr)
			require.False(t, found, "start-up wrote a block 0")
		})
	}

	t.Run("interrupted first genesis", func(t *testing.T) {
		withTempDB(t)
		blocks.InitStateDB()
		for _, k := range [][]byte{
			append(append([]byte{}, common.TransactionDBPrefix[:]...), make([]byte, 32)...),
			append(append([]byte{}, common.TransactionPoolHashesDBPrefix[:]...), make([]byte, 32)...),
			append(append([]byte{}, common.PubKeyRegistrationHeightDBPrefix[:]...), make([]byte, 20)...),
		} {
			put(t, k)
		}

		h, err := checkMainChain()

		require.Equal(t, int64(-1), h)
		require.False(t, errors.Is(err, errGenesisBlockMissing), "an interrupted genesis stopped start-up: %v", err)
		_, stop := startupStopMessage(err)
		require.False(t, stop, "an interrupted genesis stopped start-up: %v", err)
	})
}
