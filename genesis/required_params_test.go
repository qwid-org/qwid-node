package genesis

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/logger"
)

// DOCS-02: a consensus parameter genesis sets without a compiled fallback
// decodes as 0 when its key is missing, and the node ran with that. The
// node's start and SignConfig (applyGenesisParams) refuse such a config -
// key absent, 0 or negative - naming the key, before any parameter is set.
func TestGenesisRefusesMissingRequiredParams(t *testing.T) {
	logger.InitLogger()
	raw, err := os.ReadFile(fixture3E)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"chain_id", "max_gas_usage", "max_gas_price", "max_peers_connected",
		"number_of_hashes_in_bucket", "number_of_blocks_in_bucket", "min_staking_for_node", "min_staking_user",
		"voting_height_distance", "max_transaction_delay", "max_transaction_in_multi_sig_pool"} {
		if _, ok := m[key]; !ok {
			t.Fatalf("the fixture lacks %s", key)
		}
		for _, v := range []string{"", "0", "-1"} {
			edited := map[string]json.RawMessage{}
			for k, x := range m {
				edited[k] = x
			}
			if v == "" {
				delete(edited, key)
			} else {
				edited[key] = json.RawMessage(v)
			}
			b, err := json.Marshal(edited)
			if err != nil {
				t.Fatal(err)
			}
			g, err := DecodeConfig(b)
			if err != nil {
				t.Fatal(err)
			}
			if err := applyGenesisParams(g); err == nil || !strings.Contains(err.Error(), key) {
				t.Errorf("%s = %q: applyGenesisParams gave %v, want a refusal naming %s", key, v, err, key)
			}
		}
	}
}
