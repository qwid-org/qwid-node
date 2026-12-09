package genesis

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/stretchr/testify/require"
)

func TestProverGenesisExecution(t *testing.T) {
	// InitGenesis changes process-wide consensus parameters and caches.
	if os.Getenv("QWID_TEST_PROVER_GENESIS") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestProverGenesisExecution$")
		cmd.Env = append(os.Environ(), "QWID_TEST_PROVER_GENESIS=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}
	const fixtures = "../ethereum/sale/prover/header/tests/data/"
	raw, err := os.ReadFile(fixtures + "signed-genesis.witness")
	require.NoError(t, err)
	n := int(binary.BigEndian.Uint32(raw[1:5]))
	g, err := DecodeConfig(raw[5 : 5+n])
	require.NoError(t, err)
	oldSlots := common.AttestationSlots
	t.Cleanup(func() { common.AttestationSlots = oldSlots })
	common.AttestationSlots = g.AttestationSlots
	block, err := new(blocks.Block).GetFromBytes(raw[9+n:])
	require.NoError(t, err)
	g.Signature = hex.EncodeToString(block.GetHeader().Signature.GetBytes())
	config, err := json.Marshal(g)
	require.NoError(t, err)
	logger.InitLogger()
	db, err := new(database.BlockchainDB).InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	require.NoError(t, err)
	t.Cleanup(db.Close)
	database.MainDB = db
	pubkeys.InitPermanentTrie()
	transactionsPool.InitPermanentTrie()
	blocks.InitStateDB()
	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	common.ClearChainTagForTest(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".qwid/genesis/config")
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "genesis.json"), config, 0600))
	InitGenesis(true)
	got, err := blocks.LoadBlock(0)
	require.NoError(t, err)
	require.Equal(t, block.BlockHash, got.BlockHash)
	sc, err := blocks.ComputeStateRoot()
	require.NoError(t, err)
	raw, err = os.ReadFile(fixtures + "genesis-checkpoint.json")
	require.NoError(t, err)
	var checkpoint struct {
		Hash, State string
		Timestamp   uint64
	}
	require.NoError(t, json.Unmarshal(raw, &checkpoint))
	require.Equal(t, checkpoint.Hash, "0x"+hex.EncodeToString(got.BlockHash[:]))
	require.Equal(t, checkpoint.State, "0x"+hex.EncodeToString(sc[:]))
	require.Equal(t, checkpoint.Timestamp, uint64(got.GetBlockTimeStamp()))
}
