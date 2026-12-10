package chainparams

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// R2-SWEEP-01: the offline tools refuse the supplies the node refuses
// (common.MaxTotalSupplyRefusal): max_total_supply in 1..2^58-1, init_supply
// in 0..max_total_supply.
func TestApplyGenesisFileRefusesUnboundedSupply(t *testing.T) {
	for cfg, key := range map[string]string{
		`{"max_total_supply": 288230376151711744}`:                      "max_total_supply", // 2^58
		`{"max_total_supply": 0}`:                                       "max_total_supply",
		`{"max_total_supply": 1000, "init_supply": 1001}`:               "init_supply",
		`{"max_total_supply": 1000, "init_supply": -1}`:                 "init_supply",
		`{"max_total_supply": 288230376151711743, "init_supply": 1000}`: "",
	} {
		path := filepath.Join(t.TempDir(), "genesis.json")
		if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := ApplyGenesisFile(path)
		if key == "" {
			if err != nil {
				t.Errorf("%s refused: %v", cfg, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%s: %v, want a refusal naming %s", cfg, err, key)
		}
	}
	for _, path := range []string{"../../genesis/testdata/genesis-3e.json", "../../genesis/config/genesis.json"} {
		if _, err := ApplyGenesisFile(path); err != nil {
			t.Errorf("%s refused: %v", path, err)
		}
	}
}
