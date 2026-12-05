package transactionsDefinition

import (
	"math"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// AUD-M6: a one-base-unit limit survives into the OptData; "no limit" stays 0.
func TestDexOrderFromInput(t *testing.T) {
	am, opt, err := DexOrderFromInput(2, 1e-8)
	if err != nil || am != 200000000 || len(opt) != 16 || common.GetInt64FromByte(opt[8:]) != 1 {
		t.Fatalf("1-unit limit lost: am=%d opt=%x err=%v", am, opt, err)
	}
	for _, lim := range []float64{0} {
		_, opt, err := DexOrderFromInput(2, lim)
		if err != nil || len(opt) != 8 {
			t.Fatalf("limit %v must mean no limit: opt=%x err=%v", lim, opt, err)
		}
	}
	for _, lim := range []float64{4e-9, 1e-9, -1, 1e11, 1e12, math.NaN(), math.Inf(1)} {
		if _, _, err := DexOrderFromInput(2, lim); err == nil {
			t.Fatalf("limit %v must be refused", lim)
		}
	}
	for _, a := range []float64{-1, -1e-8, 4e-9, 1e12, math.NaN()} {
		if _, _, err := DexOrderFromInput(a, 0); err == nil {
			t.Fatalf("amount %v must be refused", a)
		}
	}
}
