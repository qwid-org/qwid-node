package transactionsDefinition

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Stage 2C, spec section 5: a lock releases in full within MaxLockBlocks;
// 0/0 is no lock.
func TestLockScheduleRefusal(t *testing.T) {
	M := common.MaxLockBlocks
	cases := []struct {
		locked, release int64
		ok              bool
	}{
		{0, 0, true},
		{0, 1, false},
		{1, 0, false},
		{1, 1, true},
		{-1, 0, false},
		{10, -1, false},
		{10, 11, false},
		{10 * M, 9, false},
		{10 * M, 10, true},
		{10*M + 1, 10, false},
		{10*M + 1, 11, true},
		{M, 1, true},
		{M + 1, 1, false},
		{common.MaxTotalSupply, (common.MaxTotalSupply-1)/M + 1, true},
		{common.MaxTotalSupply, (common.MaxTotalSupply - 1) / M, false},
		{common.MaxTotalSupply, common.MaxTotalSupply, true},
		{1e16, 1e8, false}, // the shipped multi-node configs' allocation: ~31 years
	}
	for _, c := range cases {
		if err := LockScheduleRefusal(c.locked, c.release); (err == nil) != c.ok {
			t.Errorf("LockScheduleRefusal(%d, %d) = %v, want ok=%v", c.locked, c.release, err, c.ok)
		}
	}
}
