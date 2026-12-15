package genesis

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/logger"
)

// R2-SWEEP-01: the reward accumulator's bounds (account/accumulator.go) hold
// only while every minted amount stays below 2^58. A genesis whose
// max_total_supply reaches 2^58, or whose init_supply lies outside
// 0..max_total_supply, is refused by the node's start and SignConfig
// (applyGenesisParams), before any parameter is set.
func TestGenesisSupplyBounded(t *testing.T) {
	logger.InitLogger()
	raw, err := os.ReadFile(fixture3E)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		max, init int64
		key       string
	}{
		{1 << 58, 0, "max_total_supply"},
		{0, 0, "max_total_supply"},
		{-1, 0, "max_total_supply"},
		{1000, 1001, "init_supply"},
		{1000, -1, "init_supply"},
	} {
		g, err := DecodeConfig(raw)
		if err != nil {
			t.Fatal(err)
		}
		g.MaxTotalSupply, g.InitSupply = tc.max, tc.init
		if err := applyGenesisParams(g); err == nil || !strings.Contains(err.Error(), tc.key) {
			t.Errorf("max %d, init %d: applyGenesisParams gave %v, want a refusal naming %s", tc.max, tc.init, err, tc.key)
		}
	}
	for _, path := range []string{fixture3E, shippedGenesis} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var g Genesis
		if err := json.Unmarshal(b, &g); err != nil {
			t.Fatal(err)
		}
		if path == shippedGenesis && namesAccountsBefore3G1(g) {
			// The owner's config of before protocol 3G-1: its accounts are
			// regenerated and signed with this build (TestShippedGenesisIs3E).
			continue
		}
		if err := applyGenesisParams(g); err != nil {
			t.Fatalf("%s refused: %v", path, err)
		}
	}
}
