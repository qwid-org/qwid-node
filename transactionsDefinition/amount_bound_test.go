package transactionsDefinition

import (
	"math"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Audit 2026-12-05 COORD-06: |Amount| <= MaxTotalSupply. Verify refuses an
// amount out of range (the signed end-to-end cases are in
// blocks/audit_1205_coord06_test.go).
func TestVerifyRefusesAmountAboveSupply(t *testing.T) {
	cases := []struct {
		amount int64
		out    bool
	}{
		{math.MaxInt64, true},
		{common.MaxTotalSupply + 1, true},
		{common.MaxTotalSupply, false},
		{0, false},
		{-common.MaxTotalSupply, false},
		{-common.MaxTotalSupply - 1, true},
		{math.MinInt64, true},
	}
	for _, c := range cases {
		if got := AmountOutOfRange(c.amount); got != c.out {
			t.Errorf("AmountOutOfRange(%d) = %v, want %v", c.amount, got, c.out)
		}
	}
}

// The bound follows MaxTotalSupply as genesis sets it, read at check time.
func TestAmountBoundFollowsGenesisSupply(t *testing.T) {
	saved := common.MaxTotalSupply
	t.Cleanup(func() { common.MaxTotalSupply = saved })
	common.MaxTotalSupply = 1000
	if !AmountOutOfRange(1001) || AmountOutOfRange(1000) || !AmountOutOfRange(-1001) {
		t.Fatal("AmountOutOfRange does not read the current MaxTotalSupply")
	}
}
