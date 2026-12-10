package common

import (
	"encoding/json"
	"math/big"
	"strconv"
	"testing"
)

// R2-WEB-04 (adopted from TestResearchR2Web04_CheckedAmountsAbove2pow26QWD,
// against ParseUnits): typed 8-decimal amounts just above 2^26 QWD arrive as
// exactly their base units - the float path moved them by a unit.
func TestResearchR2Web04_CheckedAmountsAbove2pow26QWD(t *testing.T) {
	for i := 0; i < 1000; i++ {
		s := "67108864." + leftPad8(i)
		got, err := ParseUnits(s, Decimals)
		if err != nil {
			t.Fatalf("%s refused: %v", s, err)
		}
		want, _ := new(big.Rat).SetString(s)
		want.Mul(want, big.NewRat(100000000, 1))
		if want.Num().Int64() != got {
			t.Fatalf("R2-WEB-04: %s became %d base units", s, got)
		}
	}
}

func leftPad8(i int) string {
	s := strconv.Itoa(i)
	for len(s) < 8 {
		s = "0" + s
	}
	return s
}

func TestParseUnits(t *testing.T) {
	for text, want := range map[string]int64{
		"0": 0, "0.1": 10000000, "0.29": 29000000, "1.5": 150000000, "00012": 1200000000,
		"0.00000001": 1, "92233720368.54775807": 9223372036854775807,
	} {
		if got, err := ParseUnits(text, 8); err != nil || got != want {
			t.Errorf("ParseUnits(%q) = %d, %v; want %d", text, got, err, want)
		}
	}
	for _, text := range []string{"", "abc", "1e3", "-1", "+1", " 1", "1 ", "1.", ".5", "1,5", "0x10", "NaN", "Infinity",
		"0.000000001", "92233720368.54775808", "1.2.3"} {
		if got, err := ParseUnits(text, 8); err == nil {
			t.Errorf("ParseUnits(%q) = %d, want refused", text, got)
		}
	}
	if _, err := ParseUnits("1.5", 0); err == nil {
		t.Error("a fraction of a 0-decimal asset must be refused")
	}
	if got, err := ParseUnits("1", 18); err != nil || got != 1000000000000000000 {
		t.Errorf("18 decimals: %d, %v", got, err)
	}
}

// DecimalText keeps a JSON number as its literal text and reads a string as
// is; Units treats an absent field as 0.
func TestDecimalTextKeepsTheText(t *testing.T) {
	var req struct {
		A, B, C, D DecimalText
	}
	if err := json.Unmarshal([]byte(`{"A":67108864.00000001,"B":"0.1","C":null,"D":1e3}`), &req); err != nil {
		t.Fatal(err)
	}
	if req.A != "67108864.00000001" || req.B != "0.1" || req.C != "" || req.D != "1e3" {
		t.Fatalf("%+v", req)
	}
	if v, err := req.A.Units(Decimals); err != nil || v != 6710886400000001 {
		t.Fatalf("A: %d %v", v, err)
	}
	if v, err := req.C.Units(Decimals); err != nil || v != 0 {
		t.Fatalf("absent: %d %v", v, err)
	}
	if _, err := req.D.Units(Decimals); err == nil || req.D.CheckShape() == nil {
		t.Fatal("an exponent must be refused")
	}
}
