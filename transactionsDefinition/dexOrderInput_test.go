package transactionsDefinition

import (
	"math"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// AUD-M6: a one-base-unit limit survives into the OptData; "no limit" stays 0.
func TestDexOrderFromInput(t *testing.T) {
	am, opt, err := DexOrderFromInput(2, 1e-8, 8)
	if err != nil || am != 200000000 || len(opt) != 16 || common.GetInt64FromByte(opt[8:]) != 1 {
		t.Fatalf("1-unit limit lost: am=%d opt=%x err=%v", am, opt, err)
	}
	for _, lim := range []float64{0} {
		_, opt, err := DexOrderFromInput(2, lim, 8)
		if err != nil || len(opt) != 8 {
			t.Fatalf("limit %v must mean no limit: opt=%x err=%v", lim, opt, err)
		}
	}
	for _, lim := range []float64{4e-9, 1e-9, -1, 1e11, 1e12, math.NaN(), math.Inf(1)} {
		if _, _, err := DexOrderFromInput(2, lim, 8); err == nil {
			t.Fatalf("limit %v must be refused", lim)
		}
	}
	for _, a := range []float64{-1, -1e-8, 4e-9, 1e12, math.NaN()} {
		if _, _, err := DexOrderFromInput(a, 0, 8); err == nil {
			t.Fatalf("amount %v must be refused", a)
		}
	}
}

// The order amount is in the token's base units; the limit stays in QWD.
func TestDexOrderFromInputScalesAmountByTokenDecimals(t *testing.T) {
	am, opt, err := DexOrderFromInput(1, 2.5, 2)
	if err != nil || am != 100 || len(opt) != 16 || common.GetInt64FromByte(opt[8:]) != 250000000 {
		t.Fatalf("2-decimal token: am=%d opt=%x err=%v, want am=100 limit=250000000", am, opt, err)
	}
	if _, _, err := DexOrderFromInput(0.001, 0, 2); err == nil {
		t.Fatal("an amount finer than the token's decimals must be refused")
	}
	am, _, err = DexOrderFromInput(1, 0, 18)
	if err != nil || am != 1000000000000000000 {
		t.Fatalf("18-decimal token: am=%d err=%v", am, err)
	}
}

func TestTokenDecimalsFromLTKN(t *testing.T) {
	addr := common.Address{}
	addr.Init(append(make([]byte, 19), 0xaa))
	reply := []byte(`{"00000000000000000000000000000000000000aa":{"name":"T","symbols":"T","decimals":2}}`)
	d, err := TokenDecimalsFromLTKN(reply, addr)
	if err != nil || d != 2 {
		t.Fatalf("decimals = %d, %v; want 2", d, err)
	}
	if scale, symbol, err := TokenDisplayFromLTKN(reply, addr); err != nil || scale != 2 || symbol != "T" {
		t.Fatalf("registered token display = %d, %q, %v", scale, symbol, err)
	}
	other := common.Address{}
	other.Init(append(make([]byte, 19), 0xbb))
	if _, err := TokenDecimalsFromLTKN(reply, other); err == nil {
		t.Fatal("an unregistered token must be refused")
	}
	for _, bad := range [][]byte{nil, []byte("Timeout"), []byte(`{"00000000000000000000000000000000000000aa":{"decimals":19}}`)} {
		if _, err := TokenDecimalsFromLTKN(bad, addr); err == nil {
			t.Fatalf("reply %q must be refused", bad)
		}
	}
}
