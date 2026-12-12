package serverrpc

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/stretchr/testify/require"
)

// A rewind whose target has no usable persist point lands lower. While the
// blocks above that target are already gone and the old height is still
// published, the rewind sequence is odd and STAT reports it. Afterwards the
// sequence is even and two higher.
func TestRewindSequenceWhileTargetLandsLower(t *testing.T) {
	logger.InitLogger()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	require.NoError(t, err)
	savedDB, savedHeight := database.MainDB, common.GetHeight()
	database.MainDB = pdb
	t.Cleanup(func() {
		services.SetRewindBeforeHeightPublishForTest(nil)
		common.SetHeight(savedHeight)
		pdb.Close()
		database.MainDB = savedDB
	})

	blocks.InitStateDB()
	account.ResetStateForTest()
	for h := int64(0); h <= 10; h++ {
		storeGapBlock(t, h)
		require.NoError(t, blocks.PersistState(h))
	}
	for h := int64(11); h <= 20; h++ {
		storeGapBlock(t, h) // stored, but not a persist point
	}
	common.SetHeight(42)
	statistics.InitStatsManager()

	before := common.RewindSequence()
	require.Equal(t, uint64(0), before%2, "sequence %d is odd before the rewind", before)

	services.SetRewindBeforeHeightPublishForTest(func() {
		_, found, err := blocks.LoadBlockOptional(20)
		require.NoError(t, err)
		require.False(t, found, "block 20 is still stored while the old height is published")
		require.Equal(t, int64(42), common.GetHeight())
		seq := common.RewindSequence()
		require.Equal(t, before+1, seq)
		require.Equal(t, uint64(1), seq%2)

		var reply []byte
		handleSTAT(nil, &reply)
		require.Greater(t, len(reply), 2)
		var fields map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(reply[2:], &fields))
		raw, ok := fields["rewinds"]
		require.True(t, ok, "STAT reply has no rewinds field: %s", reply[2:])
		var got uint64
		require.NoError(t, json.Unmarshal(raw, &got))
		require.Equal(t, seq, got)
		var height int64
		require.NoError(t, json.Unmarshal(fields["height"], &height))
		require.Equal(t, int64(42), height)
	})

	require.True(t, services.ResetAccountsAndBlocksSync(20), "rewind refused")
	require.Equal(t, int64(10), common.GetHeight(), "rewind asked for 20 must land on the persist point at 10")
	after := common.RewindSequence()
	require.Equal(t, before+2, after)
	require.Equal(t, uint64(0), after%2)
}

func storeGapBlock(t *testing.T, h int64) {
	t.Helper()
	sig, err := common.GetSignatureFromBytes(make([]byte, common.SignatureLength()), common.EmptyAddress())
	require.NoError(t, err)
	bl := blocks.Block{
		BaseBlock: blocks.BaseBlock{
			BaseHeader: blocks.BaseHeader{
				DelegatedAccount: common.EmptyAddress(),
				OperatorAccount:  common.EmptyAddress(),
				Height:           h,
				Encryption1:      []byte{},
				Encryption2:      []byte{},
				SignatureMessage: []byte{1, 2, 3},
				Signature:        sig,
			},
			PriceOracleData: []byte{},
			RandOracleData:  []byte{},
		},
		TransactionsHashes: []common.Hash{},
	}
	bl.BlockHash = common.GetHashFromBytes([]byte{byte(h), byte(h >> 8), 0xbe, 0xef})
	require.NoError(t, bl.StoreBlock())
}
