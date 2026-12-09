package genesis

import (
	"bytes"
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

const shippedGenesis = "config/genesis.json"

// TestShippedGenesisIs3E: the shipped genesis.json is a signed config of the
// stage 3E shape - it decodes without a removed field, its parameters apply,
// its ChainTag computes and its signatures verify as a node verifies them.
// While the file is the pre-3E testnet config the test skips; it becomes live
// when the owner regenerates and signs a new genesis.json.
func TestShippedGenesisIs3E(t *testing.T) {
	logger.InitLogger()
	raw, err := os.ReadFile(shippedGenesis)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(`"difficulty_multiplier"`)) {
		t.Skip("shipped genesis.json is the pre-3E testnet config; becomes live when the owner regenerates and signs it (docs/genesis-procedure.md)")
	}
	g, err := DecodeConfig(raw)
	if err != nil {
		t.Fatalf("the shipped genesis.json does not decode: %v", err)
	}
	if err := applyGenesisParams(g); err != nil {
		t.Fatalf("the shipped genesis.json's parameters are refused: %v", err)
	}
	tag, err := ChainTagOf(g)
	if err != nil {
		t.Fatal(err)
	}
	common.SetChainTagForTest(t, tag)
	op, _, err := deriveGenesisIdentities(g)
	if err != nil {
		t.Fatal(err)
	}
	if g.Signature == "" {
		t.Fatal("the shipped genesis.json is not signed")
	}
	if err := verifyAsNode(g, op); err != nil {
		t.Fatalf("the shipped genesis.json's signatures do not verify: %v", err)
	}
}
