package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/genesis"
)

func TestGenesisContextMatchesRiscZeroFixture(t *testing.T) {
	const fixtures = "../header/tests/data"
	witness, err := os.ReadFile(filepath.Join(fixtures, "genesis.witness"))
	if err != nil {
		t.Fatal(err)
	}
	expected, err := os.ReadFile(filepath.Join(fixtures, "genesis.journal"))
	if err != nil {
		t.Fatal(err)
	}
	if len(witness) == 0 || witness[0] != 'G' {
		t.Fatal("wrong witness type")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "genesis.json")
	out := filepath.Join(dir, "context")
	if err := os.WriteFile(input, witness[1:], 0600); err != nil {
		t.Fatal(err)
	}
	if err := exportContext(input, out); err != nil {
		// Since protocol 3G-1 an identity address depends on the protocol (key
		// ids name their scheme): a fixture of an earlier protocol names
		// accounts this build refuses. Recognised by its stored digest.
		skipFixtureOfPreviousProtocol(t, witness[1:], expected)
		t.Fatal(err)
	}
	// The witness encoding does not depend on the protocol digest: it is
	// checked before the skip (delta review L2).
	for _, check := range []struct {
		path string
		want []byte
	}{{out, witness}, {out + ".go-journal", expected}} {
		if check.path != out {
			skipFixtureOfPreviousProtocol(t, witness[1:], expected)
		}
		got, err := os.ReadFile(check.path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, check.want) {
			t.Fatalf("Go genesis encoding or protocol constants diverged from fixture %s", check.path)
		}
	}
}

func TestExecutedGenesisCheckpoint(t *testing.T) {
	const fixtures = "../header/tests/data/"
	checkpoint, err := os.ReadFile(fixtures + "genesis-checkpoint.json")
	if err != nil {
		t.Fatal(err)
	}
	var h genesisCheckpoint
	if err := json.Unmarshal(checkpoint, &h); err != nil {
		t.Fatal(err)
	}
	signed, err := os.ReadFile(fixtures + "signed-genesis.journal")
	if err != nil {
		t.Fatal(err)
	}
	fields, ok := bytes.CutPrefix(signed, []byte("QWID/signed-genesis/v1"))
	if !ok || len(fields) != 5*32 {
		t.Fatal("invalid reference genesis journal")
	}
	if !bytes.Equal(h.Context[:], fields[96:128]) || !bytes.Equal(h.Hash[:], fields[128:]) {
		t.Fatal("checkpoint differs from signed genesis")
	}
	got, err := checkpointJournal([32]byte(fields[:32]), h)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(fixtures + "executed-genesis.journal")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("checkpoint journal %x, fixture %x", got, want)
	}
}

// previousProtocolDigestHex is genesis.ProtocolConstantsDigest() of protocol
// 3F-2, the one the fixtures were made under (header/src/genesis.rs pins it
// too). KEYS-12 bumped ProtocolVersion; drop this skip once the fixtures are
// regenerated from the owner's re-signed genesis.
const previousProtocolDigestHex = "e19299010804ec06a6e1a1ec78d3298c6a8f6ddca72fc437a035ffe98888a77a"

// skipFixtureOfPreviousProtocol skips while the fixture journal's config
// digest is H(LB("QWID-genesis-v2") || H(config) || previous protocol digest)
// rather than this binary's (genesis.GenesisConfigDigest).
func skipFixtureOfPreviousProtocol(t *testing.T, config, journal []byte) {
	t.Helper()
	const prefix = len("QWID/genesis-context/v1")
	if len(journal) < prefix+64 {
		return
	}
	stored := journal[prefix+32 : prefix+64]
	g, err := genesis.DecodeConfig(config)
	if err != nil {
		return
	}
	if now, err := genesis.GenesisConfigDigest(g); err != nil || bytes.Equal(now.GetBytes(), stored) {
		return
	}
	pd, _ := hex.DecodeString(previousProtocolDigestHex)
	configHash, err := common.CalcHashToByte(config)
	if err != nil {
		return
	}
	pre := append(common.BytesToLenAndBytes([]byte("QWID-genesis-v2")), configHash...)
	before, err := common.CalcHashToByte(append(pre, pd...))
	if err == nil && bytes.Equal(before, stored) {
		t.Skipf("the RISC Zero fixtures were made under the previous protocol digest %s (ProtocolVersion now %s): "+
			"regenerate them from the owner's re-signed genesis", previousProtocolDigestHex, common.ProtocolVersion)
	}
}
