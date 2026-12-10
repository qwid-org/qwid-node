package genesis

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
)

// pinnedGenesis is a small fixed config. Its digest and tag are pinned below:
// a field added to Genesis without omitempty, or a protocol constant of
// another value (stage 3E section 11), changes the digest of every network's
// config, and this test is where that shows.
func pinnedGenesis() Genesis {
	return Genesis{
		Timestamp:              1700000000,
		ChainID:                23,
		Difficulty:             100,
		RewardRatio:            2e-08,
		BlockTimeInterval:      10,
		MaxTotalSupply:         2300000000000000000,
		InitSupply:             1000000000000000000,
		MaxGasUsage:            13700000,
		MaxGasPrice:            100000,
		MaxPeersConnected:      6,
		NumberOfHashesInBucket: 100,
		NumberOfBlocksInBucket: 100,
		MinStakingForNode:      100000000000000,
		MinStakingUser:         100000000000,
		OraclesHeightDistance:  6,
		VotingHeightDistance:   60,
		StakedBalances: []GenesisStaking{{
			Account: "aa", Amount: 5, DelegatedAccount: 1, OperationalAccount: true, PubKey: "bb",
		}},
		Transactions: []GenesisTransactions{{
			Account: "cc", Amount: 7, PubKey: "dd", Signature: "ee",
		}},
		Signature:                    "ff",
		OperatorPubKey:               "bb",
		MaxTransactionDelay:          60480,
		MaxTransactionInMultiSigPool: 100,
		MessageInitialization:        []byte{9, 2, 0, 2},
		MaxMessageSizeBytes:          151126018,
	}
}

const (
	pinnedDigestHex   = "dd36b0d7b4266ab27402b4f1ff1683ca09c94bf8b63acfde7fdac54c9aa6b9d2"
	pinnedChainTagHex = "6f45aef1f1a43d6112948102b947ba13f6682854cd2f54a2cc0c4b319ee0533d"
)

func TestChainTagOfPinnedConfig(t *testing.T) {
	g := pinnedGenesis()
	d, err := GenesisConfigDigest(g)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(d.GetBytes()); got != pinnedDigestHex {
		t.Fatalf("digest of the pinned config = %s, want %s\n"+
			"(a Genesis field without omitempty, or a changed protocol constant, changes every network's digest "+
			"and ChainTag: regenerate with go test ./genesis -run TestChainTagVectorsDocumentMatchesCode "+
			"-update-chain-tag-vectors -v)", got, pinnedDigestHex)
	}
	tag, err := ChainTagOf(g)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(tag[:]); got != pinnedChainTagHex {
		t.Fatalf("ChainTag of the pinned config = %s, want %s", got, pinnedChainTagHex)
	}
	// ChainTag = H( LB("QWID-chain-v1") || digest ), spelled out.
	want, _ := common.CalcHashToByte(append(common.BytesToLenAndBytes([]byte("QWID-chain-v1")), d.GetBytes()...))
	if hex.EncodeToString(want) != hex.EncodeToString(tag[:]) {
		t.Fatalf("ChainTag %x is not H(LB(kind) || digest) = %x", tag, want)
	}
}

func writeGenesisFile(t *testing.T, content []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "genesis.json")
	if err := os.WriteFile(p, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestChainTagFromFileMatchesChainTagOf(t *testing.T) {
	g := pinnedGenesis()
	b, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	fromFile, err := ChainTagFromFile(writeGenesisFile(t, b))
	if err != nil {
		t.Fatal(err)
	}
	of, err := ChainTagOf(g)
	if err != nil {
		t.Fatal(err)
	}
	if fromFile != of {
		t.Fatalf("file %x, struct %x", fromFile, of)
	}
	// The genesis fixture decodes and gives a tag, with no wallet loaded.
	if _, err := ChainTagFromFile(fixture3E); err != nil {
		t.Fatal(err)
	}
	if _, err := ChainTagFromFile(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("a missing file gave a tag")
	}
	if _, err := ChainTagFromFile(writeGenesisFile(t, []byte("{"))); err == nil {
		t.Fatal("a malformed file gave a tag")
	}
}

func TestChainTagIgnoresHeaderSignatureAndWhitespace(t *testing.T) {
	g := pinnedGenesis()
	compact, _ := json.Marshal(g)
	g.Signature = "0123"
	indented, _ := json.MarshalIndent(g, "", "    ")
	a, err := ChainTagFromFile(writeGenesisFile(t, compact))
	if err != nil {
		t.Fatal(err)
	}
	b, err := ChainTagFromFile(writeGenesisFile(t, []byte("\n  "+string(indented)+"\n\n")))
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatal("whitespace or the header signature changed the tag")
	}
	g.MinStakingUser++
	c, _ := ChainTagOf(g)
	if c == a {
		t.Fatal("a consensus parameter left the tag unchanged")
	}
}

func storedDigest(d common.Hash) func() (common.Hash, bool, error) {
	return func() (common.Hash, bool, error) { return d, true, nil }
}

func TestStartRefusesGenesisFileDifferingFromStoredChain(t *testing.T) {
	stored := pinnedGenesis()
	storedD, _ := GenesisConfigDigest(stored)
	edited := pinnedGenesis()
	edited.MinStakingForNode++
	editedD, _ := GenesisConfigDigest(edited)

	_, err := chainTagAtStart(edited, storedDigest(storedD))
	if err == nil {
		t.Fatal("a genesis.json edited after the chain started was accepted")
	}
	for _, d := range []common.Hash{storedD, editedD} {
		if !strings.Contains(err.Error(), hex.EncodeToString(d.GetBytes())) {
			t.Fatalf("the refusal does not name digest %x: %v", d.GetBytes(), err)
		}
	}

	// A stored block 0 that cannot be read is no licence to trust the file.
	if _, err := chainTagAtStart(stored, func() (common.Hash, bool, error) {
		return common.Hash{}, false, os.ErrPermission
	}); err == nil {
		t.Fatal("an unreadable block 0 was treated as no chain")
	}
}

func TestStartAcceptsMatchingGenesisFile(t *testing.T) {
	g := pinnedGenesis()
	d, _ := GenesisConfigDigest(g)
	want, _ := ChainTagOf(g)

	got, err := chainTagAtStart(g, storedDigest(d))
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("tag %x, want %x", got, want)
	}

	// No stored chain yet: the file decides.
	got, err = chainTagAtStart(g, func() (common.Hash, bool, error) { return common.Hash{}, false, nil })
	if err != nil || got != want {
		t.Fatalf("fresh database: tag %x, %v; want %x", got, err, want)
	}
}

func TestGenesisRefusesOraclesHeightDistanceAboveBound(t *testing.T) {
	for _, bad := range []int64{0, -1, common.MaxOraclesHeightDistance + 1, 1 << 40} {
		if err := validateOraclesHeightDistance(Genesis{OraclesHeightDistance: bad}); err == nil {
			t.Errorf("oracles_height_distance %d accepted", bad)
		}
	}
	for _, ok := range []int64{1, 6, common.MaxOraclesHeightDistance} {
		if err := validateOraclesHeightDistance(Genesis{OraclesHeightDistance: ok}); err != nil {
			t.Errorf("oracles_height_distance %d refused: %v", ok, err)
		}
	}
}

// The start-up check reads block 0's StateRoot from the database: nothing on
// a fresh database, the stored digest once block 0 is there.
func TestStoredGenesisDigestReadsBlockZero(t *testing.T) {
	withTempRegistry(t)
	if _, stored, err := storedGenesisDigest(); err != nil || stored {
		t.Fatalf("empty database: stored %v, %v", stored, err)
	}
	d, _ := GenesisConfigDigest(pinnedGenesis())
	bl := blocks.Block{BaseBlock: blocks.BaseBlock{BaseHeader: blocks.BaseHeader{
		PreviousHash: common.EmptyHash(), Height: 0, StateRoot: d,
		Signature: common.Signature{ByteValue: []byte{0, 1, 2}},
	}}}
	bl.BlockHash = common.GetHashFromBytes(bytes.Repeat([]byte{0x42}, 32))
	if err := bl.StoreBlock(); err != nil {
		t.Fatal(err)
	}
	got, stored, err := storedGenesisDigest()
	if err != nil || !stored || got != d {
		t.Fatalf("stored block 0: digest %x, stored %v, %v; want %x", got.GetBytes(), stored, err, d.GetBytes())
	}
	edited := pinnedGenesis()
	edited.MaxGasUsage++
	if _, err := chainTagAtStart(edited, storedGenesisDigest); err == nil {
		t.Fatal("an edited genesis.json was accepted against the stored block 0")
	}
	if _, err := chainTagAtStart(pinnedGenesis(), storedGenesisDigest); err != nil {
		t.Fatal(err)
	}
}

// Final review M3: the start-up decision setInitParams makes - the oracle
// distance check and the tag from the STORED block 0 - is one function, so its
// wiring is tested, not only its leaves: with a stored block 0 whose digest
// differs from the file's it must refuse, as setInitParams then stops.
func TestStartChainTagRefusesFileDifferingFromStoredBlockZero(t *testing.T) {
	withTempRegistry(t)
	d, _ := GenesisConfigDigest(pinnedGenesis())
	bl := blocks.Block{BaseBlock: blocks.BaseBlock{BaseHeader: blocks.BaseHeader{
		PreviousHash: common.EmptyHash(), Height: 0, StateRoot: d,
		Signature: common.Signature{ByteValue: []byte{0, 1, 2}},
	}}}
	bl.BlockHash = common.GetHashFromBytes(bytes.Repeat([]byte{0x42}, 32))
	if err := bl.StoreBlock(); err != nil {
		t.Fatal(err)
	}

	edited := pinnedGenesis()
	edited.MaxGasUsage++
	if tag, err := startChainTag(edited); err == nil {
		t.Fatalf("a genesis.json differing from the stored block 0 gave tag %x", tag)
	}

	badDistance := pinnedGenesis()
	badDistance.OraclesHeightDistance = common.MaxOraclesHeightDistance + 1
	if _, err := startChainTag(badDistance); err == nil {
		t.Fatal("an out-of-range oracles_height_distance was accepted")
	}

	want, _ := ChainTagOf(pinnedGenesis())
	if got, err := startChainTag(pinnedGenesis()); err != nil || got != want {
		t.Fatalf("matching genesis.json: tag %x, %v; want %x", got, err, want)
	}
}
