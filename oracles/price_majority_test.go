package oracles

// R2-SALE-07: a price needs more than half of the eligible stake T at or
// below it and more than half at or above it; otherwise the block carries the
// parent's price forward.

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func majorityPriceData(entries [][3]int64) []byte {
	var b []byte
	for _, e := range entries { // id, height, price; ids ascending
		b = append(b, byte(e[0]))
		b = append(b, common.GetByteInt64(e[1])...)
		b = append(b, common.GetByteInt64(e[2])...)
	}
	return b
}

// Lane r3-consensus's TestResearchR3SaleThirdOfStakeSetsPrice: a producer
// holding 34% of the eligible stake embeds its own submission and three of
// six honest ones (67% together, above 2/3). Its price was the median of what
// it embedded; now no price is established and the block carries the
// parent's.
func TestThirdOfStakeCannotSetPrice(t *testing.T) {
	resetPrice(t)
	const honest, forged, h = int64(FixedQWDUSDPrice), int64(1_000_000_000_000), int64(100)
	stakeDelegated(t, 1, 3_400) // the producer's side: 34%
	for id := 2; id <= 7; id++ {
		stakeDelegated(t, id, 1_100) // six honest accounts: 66%
	}
	const total = int64(3_400 + 6*1_100)

	all := majorityPriceData([][3]int64{{1, h, forged}, {2, h, honest}, {3, h, honest}, {4, h, honest}, {5, h, honest}, {6, h, honest}, {7, h, honest}})
	if p, err := PriceFromData(all, total); err != nil || p != honest {
		t.Fatalf("control: every submission embedded gives %d (%v), want %d", p, err, honest)
	}
	chosen := majorityPriceData([][3]int64{{1, h, forged}, {2, h, honest}, {3, h, honest}, {4, h, honest}})
	if p, err := PriceFromData(chosen, total); !errors.Is(err, ErrPriceNotEstablished) {
		t.Fatalf("the producer's choice of submissions gives %d (%v), want not established", p, err)
	}
	if VerifyPriceOracle(h, total, forged, chosen, honest) {
		t.Errorf("PRICE SET BY A THIRD: a producer with 34%% of the eligible stake embeds three of six honest submissions (67%% together, above 2/3) and the block's price %d (honest %d) is valid", forged, honest)
	}
	if !VerifyPriceOracle(h, total, honest, chosen, honest) {
		t.Error("the block carrying the parent's price was refused")
	}
}

// The boundary in integers, on both sides: exactly half of T on each side
// sets no price, one base unit more on either side sets that side's price;
// the stake not embedded counts against every price.
func TestMajorityPriceBoundaryInIntegers(t *testing.T) {
	const low, high, parent = int64(100), int64(200), int64(7)
	for _, c := range []struct {
		name       string
		T, lo, hi  int64 // eligible stake, stake at low, stake at high
		want       int64 // 0: not established
		bothPrices bool
	}{
		{"exact half", 1_000, 500, 500, 0, true},
		{"one unit more at low", 1_000, 501, 499, low, true},
		{"one unit more at high", 1_000, 499, 501, high, true},
		{"odd T, 500 against 501", 1_001, 500, 501, high, true},
		{"odd T, 501 against 500", 1_001, 501, 500, low, true},
		// 70% of T embedded, split 35/35: not established.
		{"70% embedded, split", 1_000, 350, 350, 0, true},
		// 70% embedded, 501 of T at low: established at low.
		{"70% embedded, majority low", 1_000, 501, 199, low, true},
		// 70% embedded, 500 of T at high: half of T is not more than half.
		{"70% embedded, half of T at high", 1_000, 200, 500, 0, true},
		{"70% embedded, majority high", 1_000, 199, 501, high, true},
		// One price, just above 2/3 of T, more than half on each side.
		{"one price above 2/3", 9_000, 6_001, 0, low, false},
		// Exactly 2/3 of T embedded: the threshold refuses first.
		{"exactly 2/3", 9_000, 6_000, 0, 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			resetPrice(t)
			entries := [][3]int64{{1, 100, low}}
			stakeDelegated(t, 1, c.lo)
			if c.bothPrices {
				stakeDelegated(t, 2, c.hi)
				entries = append(entries, [3]int64{2, 100, high})
			}
			data := majorityPriceData(entries)
			got, err := PriceFromData(data, c.T)
			if c.want == 0 {
				if !errors.Is(err, ErrPriceNotEstablished) {
					t.Fatalf("price %d (%v), want not established", got, err)
				}
				if !VerifyPriceOracle(100, c.T, parent, data, parent) {
					t.Fatal("the parent's price was refused")
				}
			} else if err != nil || got != c.want {
				t.Fatalf("price %d (%v), want %d", got, err, c.want)
			}
			for _, p := range []int64{low, high, parent} {
				want := p == c.want || (c.want == 0 && p == parent)
				if VerifyPriceOracle(100, c.T, p, data, parent) != want {
					t.Errorf("VerifyPriceOracle(price %d) = %v, want %v", p, !want, want)
				}
			}
		})
	}
	if VerifyPriceOracle(100, 1_000, parent, []byte{1, 2}, parent) {
		t.Fatal("data that does not parse must refuse the block, even carrying the parent's price")
	}
}
