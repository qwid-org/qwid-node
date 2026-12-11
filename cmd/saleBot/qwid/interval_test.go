package qwid

import (
	"encoding/json"
	"os"
	"testing"
)

// The bot's block interval is the genesis one (the sale's budget floor
// counts in it): the shipped config and the stage 3E fixture.
func TestBlockIntervalIsGenesis(t *testing.T) {
	for _, f := range []string{"../../../genesis/config/genesis.json", "../../../genesis/testdata/genesis-3e.json"} {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var g struct {
			Interval *int64 `json:"block_time_interval"`
		}
		if err := json.Unmarshal(raw, &g); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if g.Interval == nil || *g.Interval != BlockIntervalSeconds {
			t.Fatalf("%s: block_time_interval %v, the bot counts %d s", f, g.Interval, BlockIntervalSeconds)
		}
	}
}
