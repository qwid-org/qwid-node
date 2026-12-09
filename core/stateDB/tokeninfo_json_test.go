package stateDB

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTokenInfoJSONRoundTripsInvalidUTF8(t *testing.T) {
	sym := strings.Repeat("a", 30) + "\xe2\x82" // a multibyte rune cut in two
	in := TokenInfo{Name: "\xff\xfeabc", Symbols: sym, Decimals: 8, RegHeight: 7}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out TokenInfo
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Fatalf("round trip changed the token: %#v -> %#v", in, out)
	}
	m := map[string]TokenInfo{"x": in}
	b, err = json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var m2 map[string]TokenInfo
	if err := json.Unmarshal(b, &m2); err != nil || m2["x"] != in {
		t.Fatalf("map round trip: %v %#v", err, m2["x"])
	}
}

func TestTokenInfoReadsLegacyJSON(t *testing.T) {
	var out TokenInfo
	if err := json.Unmarshal([]byte(`{"name":"abc","symbols":"AB","decimals":6}`), &out); err != nil {
		t.Fatal(err)
	}
	if out != (TokenInfo{Name: "abc", Symbols: "AB", Decimals: 6}) {
		t.Fatalf("legacy form misread: %+v", out)
	}
}

// The RPC token list and the web front ends read the legacy keys.
func TestTokenInfoStillEmitsLegacyKeys(t *testing.T) {
	b, _ := json.Marshal(TokenInfo{Name: "abc", Symbols: "AB", Decimals: 6})
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["name"] != "abc" || m["symbols"] != "AB" || m["decimals"] != float64(6) {
		t.Fatalf("legacy keys missing: %s", b)
	}
}
