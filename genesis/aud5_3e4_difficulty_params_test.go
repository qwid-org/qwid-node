package genesis

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// AUD5-3E-4, stage 3E section 4: the difficulty controller works between
// common.MinDifficulty (500) and common.MaxDifficulty (12800) and on a block
// time of at least one second. A genesis declaring anything else is refused
// when it is loaded, before anything is derived from it.
func TestGenesisRefusesDifficultyOutsideBounds(t *testing.T) {
	logger.InitLogger()
	if common.MinDifficulty != 500 || common.MaxDifficulty != 12800 {
		t.Fatalf("bounds %d..%d, want 500..12800", common.MinDifficulty, common.MaxDifficulty)
	}
	op := newKeyPair(t)
	for _, tc := range []struct {
		difficulty int32
		interval   int64
		refused    string
	}{
		{499, 10, "difficulty 499 must be in 500..12800"},
		{500, 10, ""},
		{12800, 10, ""},
		{12801, 10, "difficulty 12801 must be in 500..12800"},
		{820, 0, "block_time_interval 0 must be in 1..3600 seconds"},
		{820, 1, ""},
		{820, 3600, ""},
		{820, 3601, "block_time_interval 3601 must be in 1..3600 seconds"},
	} {
		g := identityConfig(op)
		g.Difficulty, g.BlockTimeInterval = tc.difficulty, tc.interval
		g.MessageInitialization = common.GetByteInt32(g.MaxMessageSizeBytes) // the pinned config's is not a valid pair
		_, err := loadConfig(t, g)
		if tc.refused == "" {
			if err != nil {
				t.Errorf("difficulty %d, interval %d: refused: %v", tc.difficulty, tc.interval, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.refused) {
			t.Errorf("difficulty %d, interval %d: Load gave %v, want %q", tc.difficulty, tc.interval, err, tc.refused)
		}
		// The node's start (applyGenesisParams) refuses it as well, before
		// it sets any parameter.
		if err := applyGenesisParams(g); err == nil || err.Error() != tc.refused {
			t.Errorf("difficulty %d, interval %d: applyGenesisParams gave %v, want %q", tc.difficulty, tc.interval, err, tc.refused)
		}
	}

	// The stage-3E fixture loads.
	if _, err := Load(fixture3E); err != nil {
		t.Fatalf("the genesis fixture %s was refused: %v", fixture3E, err)
	}
	b, err := os.ReadFile(fixture3E)
	if err != nil {
		t.Fatal(err)
	}
	var g Genesis
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if g.Difficulty != 820 || g.BlockTimeInterval != 10 {
		t.Fatalf("the fixture declares difficulty %d, interval %d; want 820, 10", g.Difficulty, g.BlockTimeInterval)
	}
}
