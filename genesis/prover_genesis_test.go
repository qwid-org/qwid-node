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
	network := os.Getenv("QWID_TEST_PROVER_GENESIS")
	if network == "" {
		for _, name := range []string{"reference", "live"} {
			t.Run(name, func(t *testing.T) {
				skipFixtureOfPreviousProtocol(t, name)
				cmd := exec.Command(os.Args[0], "-test.run=^TestProverGenesisExecution$")
				cmd.Env = append(os.Environ(), "QWID_TEST_PROVER_GENESIS="+name)
				out, err := cmd.CombinedOutput()
				require.NoError(t, err, "%s", out)
			})
		}
		return
	}
	g, raw, n, checkpointFile := proverWitness(t, network)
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
	raw, err = os.ReadFile(proverFixtures + checkpointFile)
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

const proverFixtures = "../ethereum/sale/prover/header/tests/data/"

// proverWitness reads the network's signed-genesis witness: its config, the
// raw witness, the config's length and the checkpoint file's name.
func proverWitness(t *testing.T, network string) (Genesis, []byte, int, string) {
	t.Helper()
	witness, checkpointFile := "signed-genesis.witness", "genesis-checkpoint.json"
	if network == "live" {
		witness, checkpointFile = "live-genesis.witness", "live-genesis-checkpoint.json"
	}
	raw, err := os.ReadFile(proverFixtures + witness)
	require.NoError(t, err)
	n := int(binary.BigEndian.Uint32(raw[1:5]))
	g, err := DecodeConfig(raw[5 : 5+n])
	require.NoError(t, err)
	return g, raw, n, checkpointFile
}

// skipFixtureOfPreviousProtocol skips while the witness's genesis block was
// made under the previous protocol digest (KEYS-12 bumped ProtocolVersion):
// its StateRoot is the config's digest under that digest, not this binary's.
// The fixtures are regenerated from the owner's re-signed genesis
// (ethereum/sale/prover/README.md).
func skipFixtureOfPreviousProtocol(t *testing.T, network string) {
	t.Helper()
	g, raw, n, _ := proverWitness(t, network)
	oldSlots := common.AttestationSlots
	defer func() { common.AttestationSlots = oldSlots }()
	common.AttestationSlots = g.AttestationSlots
	block, err := new(blocks.Block).GetFromBytes(raw[9+n:])
	require.NoError(t, err)
	stored := block.GetHeader().StateRoot
	if now, err := GenesisConfigDigest(g); err != nil || now == stored {
		return
	}
	var before common.Hash
	withProtocolDigest(t, previousProtocolDigest(t), func() { before, err = GenesisConfigDigest(g) })
	if err == nil && before == stored {
		t.Skipf("the %s prover fixture was made under the previous protocol digest %s (ProtocolVersion now %s): "+
			"regenerate it from the owner's re-signed genesis", network, previousProtocolDigestHex, common.ProtocolVersion)
	}
}
