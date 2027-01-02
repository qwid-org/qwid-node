package oracles

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// From NoPriceFrom on a block carries no price, whatever is submitted and
// whatever its parent carried; below it nothing changes.
func TestNoPriceFromTheSetBlock(t *testing.T) {
	if NoPriceFrom() != 100_000 {
		t.Fatalf("the price ends at %d; the release announces 100,000", NoPriceFrom())
	}
	resetPrice(t)
	from := NoPriceFrom()
	total := submitPrices(t, from-1, map[int16]int64{10: 500, 11: 500, 12: 500})
	data, _, _ := GeneratePriceData(from)
	if len(data) == 0 {
		t.Fatal("setup: no submissions")
	}
	for _, c := range []struct {
		name   string
		height int64
		data   []byte
		parent int64
		want   int64
	}{
		{"below, submitted", from - 1, data, 7, 500},
		{"below, nothing submitted: the parent's", from - 1, nil, 7, 7},
		{"at it, nothing submitted", from, nil, 7, 0},
		{"at it, submitted", from, data, 7, 0},
		{"later, parent without a price", from + 1, nil, 0, 0},
	} {
		if got, err := BlockPrice(c.height, total, c.data, c.parent); err != nil || got != c.want {
			t.Errorf("%s: %d, %v; want %d", c.name, got, err, c.want)
		}
		for _, p := range []int64{0, 7, 500} {
			if ok := VerifyPriceOracle(c.height, total, p, c.data, c.parent); ok != (p == c.want) {
				t.Errorf("%s: a block carrying %d accepted=%v", c.name, p, ok)
			}
		}
	}
	bad := append([]byte{1}, append(common.GetByteInt64(1), common.GetByteInt64(-5)...)...)
	if _, err := BlockPrice(from, total, bad, 0); err == nil {
		t.Error("malformed price data accepted once there is no price")
	}
}
