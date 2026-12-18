package genesis

import (
	"fmt"
	"os"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// chainTagKind is the domain of the ChainTag derivation.
const chainTagKind = "QWID-chain-v1"

// ChainTagFromDigest is ChainTag = H( LB("QWID-chain-v1") || digest ), where
// digest is a GenesisConfigDigest - the StateRoot of the chain's block 0.
func ChainTagFromDigest(digest common.Hash) ([32]byte, error) {
	b := common.BytesToLenAndBytes([]byte(chainTagKind))
	b = append(b, digest.GetBytes()...)
	h, err := common.CalcHashToByte(b)
	if err != nil {
		return [32]byte{}, err
	}
	var tag [32]byte
	if len(h) != len(tag) {
		return [32]byte{}, fmt.Errorf("chain tag hash is %d bytes, want 32", len(h))
	}
	copy(tag[:], h)
	return tag, nil
}

// ChainTagOf is the ChainTag of the network started from config g.
func ChainTagOf(g Genesis) ([32]byte, error) {
	d, err := GenesisConfigDigest(g)
	if err != nil {
		return [32]byte{}, err
	}
	return ChainTagFromDigest(d)
}

// ChainTagFromFile computes the ChainTag from a genesis.json alone, for
// offline tools: no wallet (Load would open one) and no database. Decoded as
// the node decodes it (DecodeConfig: a removed field is refused). The tag
// depends on this binary's protocol constants as well as on the file.
func ChainTagFromFile(path string) ([32]byte, error) {
	_, tag, err := ReadNetworkConfig(path)
	return tag, err
}

// ReadNetworkConfig derives the tag and all client parameters, including
// the numeric chain ID, from the same read of genesis.json.
func ReadNetworkConfig(path string) (Genesis, [32]byte, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return Genesis{}, [32]byte{}, err
	}
	g, err := DecodeConfig(content)
	if err != nil {
		return Genesis{}, [32]byte{}, fmt.Errorf("cannot decode genesis config %s: %w", path, err)
	}
	tag, err := ChainTagOf(g)
	return g, tag, err
}

// storedGenesisDigest reads the StateRoot of the stored block 0 - the
// GenesisConfigDigest the chain was started with. stored is false when the
// database holds no block 0 yet.
func storedGenesisDigest() (digest common.Hash, stored bool, err error) {
	if database.MainDB == nil {
		return common.Hash{}, false, fmt.Errorf("database is not open")
	}
	key := append(append([]byte{}, common.BlockByHeightDBPrefix[:]...), common.GetByteInt64(0)...)
	ok, err := database.MainDB.IsKey(key)
	if err != nil {
		return common.Hash{}, false, err
	}
	if !ok {
		return common.Hash{}, false, nil
	}
	bl, err := blocks.LoadBlock(0)
	if err != nil {
		return common.Hash{}, true, fmt.Errorf("cannot read the stored genesis block: %w", err)
	}
	return bl.BaseBlock.BaseHeader.StateRoot, true, nil
}

// chainTagAtStart decides the node's ChainTag at start. With a stored chain
// the tag is that of block 0's digest, and a genesis.json whose digest differs
// (edited after the chain started) is refused: signing under the file's tag
// would sign for a network that does not exist. Only a database without block
// 0 lets the file decide. A block 0 that cannot be read is an error, never
// "no chain".
func chainTagAtStart(g Genesis, stored func() (common.Hash, bool, error)) ([32]byte, error) {
	fileDigest, err := GenesisConfigDigest(g)
	if err != nil {
		return [32]byte{}, fmt.Errorf("cannot hash genesis config: %w", err)
	}
	storedDigest, ok, err := stored()
	if err != nil {
		return [32]byte{}, err
	}
	if !ok {
		return ChainTagFromDigest(fileDigest)
	}
	if storedDigest != fileDigest {
		pd := g.ProtocolDigest()
		return [32]byte{}, fmt.Errorf("genesis.json does not match the stored chain: its config digest is %x, "+
			"block 0 of the database was made from config digest %x - the binary's protocol constants or the "+
			"genesis.json differ (protocol digest %x). Run the release binary the chain was started with and "+
			"restore the genesis.json it was started with, or start from an empty database for the new config",
			fileDigest.GetBytes(), storedDigest.GetBytes(), pd[:])
	}
	return ChainTagFromDigest(storedDigest)
}

// startChainTag is setInitParams' start-up decision: the oracle distance
// check, then the tag from the stored block 0 (chainTagAtStart with the
// database reader), refusing a genesis.json that differs from it.
func startChainTag(g Genesis) ([32]byte, error) {
	if err := validateOraclesHeightDistance(g); err != nil {
		return [32]byte{}, err
	}
	return chainTagAtStart(g, storedGenesisDigest)
}

// validateOraclesHeightDistance refuses an oracle distance outside
// 1..MaxOraclesHeightDistance.
func validateOraclesHeightDistance(g Genesis) error {
	if g.OraclesHeightDistance < 1 || g.OraclesHeightDistance > common.MaxOraclesHeightDistance {
		return fmt.Errorf("oracles_height_distance %d must be in 1..%d",
			g.OraclesHeightDistance, common.MaxOraclesHeightDistance)
	}
	return nil
}

// maxBlockTimeInterval (an hour) bounds the genesis block time: the
// controller's T*w stays small and a config cannot declare an absurd one
// (stage 3E fix round 1).
const maxBlockTimeInterval = 3600

// validateDifficultyParams refuses a start difficulty outside the
// controller's bounds and a target block time below one second (stage 3E
// section 4.1, Q13) or above maxBlockTimeInterval: block 1 and 2 keep the genesis difficulty, so a start
// value outside common.MinDifficulty..MaxDifficulty would be a difficulty no
// later block can have.
func validateDifficultyParams(g Genesis) error {
	if g.Difficulty < common.MinDifficulty || g.Difficulty > common.MaxDifficulty {
		return fmt.Errorf("difficulty %d must be in %d..%d", g.Difficulty, common.MinDifficulty, common.MaxDifficulty)
	}
	if g.BlockTimeInterval < 1 || g.BlockTimeInterval > maxBlockTimeInterval {
		return fmt.Errorf("block_time_interval %d must be in 1..%d seconds", g.BlockTimeInterval, maxBlockTimeInterval)
	}
	return nil
}
