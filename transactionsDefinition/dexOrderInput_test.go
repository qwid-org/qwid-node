package transactionsDefinition

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// AUD-M6, R2-WEB-04: a one-base-unit limit survives into the OptData; "no
// limit" stays 0; anything but exact digits is refused.
func TestDexOrderFromInput(t *testing.T) {
	am, opt, err := DexOrderFromInput("2", "0.00000001", 8)
	if err != nil || am != 200000000 || len(opt) != 16 || common.GetInt64FromByte(opt[8:]) != 1 {
		t.Fatalf("1-unit limit lost: am=%d opt=%x err=%v", am, opt, err)
	}
	for _, lim := range []common.DecimalText{"", "0", "0.0"} {
		_, opt, err := DexOrderFromInput("2", lim, 8)
		if err != nil || len(opt) != 8 {
			t.Fatalf("limit %q must mean no limit: opt=%x err=%v", lim, opt, err)
		}
	}
	for _, lim := range []common.DecimalText{"0.000000004", "-1", "1e11", "NaN", "Infinity", "92233720368.54775808", "abc"} {
		if _, _, err := DexOrderFromInput("2", lim, 8); err == nil {
			t.Fatalf("limit %q must be refused", lim)
		}
		if err := DexOrderPrecheck("2", lim); err == nil {
			t.Fatalf("precheck: limit %q must be refused", lim)
		}
	}
	for _, a := range []common.DecimalText{"", "-1", "-0.00000001", "0.000000004", "1e12", "NaN", " 1", "1,5"} {
		if _, _, err := DexOrderFromInput(a, "", 8); err == nil {
			t.Fatalf("amount %q must be refused", a)
		}
		if err := DexOrderPrecheck(a, ""); err == nil && a != "0.000000004" { // scale is judged with the decimals
			t.Fatalf("precheck: amount %q must be refused", a)
		}
	}
}

// The order amount is in the token's base units; the limit stays in QWD.
func TestDexOrderFromInputScalesAmountByTokenDecimals(t *testing.T) {
	am, opt, err := DexOrderFromInput("1", "2.5", 2)
	if err != nil || am != 100 || len(opt) != 16 || common.GetInt64FromByte(opt[8:]) != 250000000 {
		t.Fatalf("2-decimal token: am=%d opt=%x err=%v, want am=100 limit=250000000", am, opt, err)
	}
	if _, _, err := DexOrderFromInput("0.001", "", 2); err == nil {
		t.Fatal("an amount finer than the token's decimals must be refused")
	}
	am, _, err = DexOrderFromInput("1", "", 18)
	if err != nil || am != 1000000000000000000 {
		t.Fatalf("18-decimal token: am=%d err=%v", am, err)
	}
	if err := DexOrderPrecheck("100", ""); err != nil {
		t.Fatalf("precheck must not judge the scale: %v", err)
	}
}

func TestTokenDecimalsFromLTKN(t *testing.T) {
	addr := common.Address{}
	addr.Init(append(make([]byte, common.AddressLength-1), 0xaa))
	reply := []byte(`{"` + addr.GetHex() + `":{"name":"T","symbols":"T","decimals":2}}`)
	d, err := TokenDecimalsFromLTKN(reply, addr)
	if err != nil || d != 2 {
		t.Fatalf("decimals = %d, %v; want 2", d, err)
	}
	if scale, symbol, err := TokenDisplayFromLTKN(reply, addr); err != nil || scale != 2 || symbol != "T" {
		t.Fatalf("registered token display = %d, %q, %v", scale, symbol, err)
	}
	other := common.Address{}
	other.Init(append(make([]byte, common.AddressLength-1), 0xbb))
	if _, err := TokenDecimalsFromLTKN(reply, other); err == nil {
		t.Fatal("an unregistered token must be refused")
	}
	for _, bad := range [][]byte{nil, []byte("Timeout"), []byte(`{"` + addr.GetHex() + `":{"decimals":19}}`)} {
		if _, err := TokenDecimalsFromLTKN(bad, addr); err == nil {
			t.Fatalf("reply %q must be refused", bad)
		}
	}
}

// TestWalkLTKN: the wallets' walk of the paged token list (R4-STATE-02)
// reads every page, stops at a short page, and also stops on an older node
// that answers the whole list whatever the payload.
func TestWalkLTKN(t *testing.T) {
	list := func(n int) map[string]json.RawMessage {
		m := map[string]json.RawMessage{}
		for i := 0; i < n; i++ {
			m[fmt.Sprintf("%0*x", 2*common.AddressLength, i)] = json.RawMessage(`{"decimals":2}`)
		}
		return m
	}
	all := list(600)
	keys := make([]string, 0, len(all))
	for k := range all {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	calls := 0
	paged := func(p []byte) []byte {
		calls++
		if len(p) < 3 || p[0] != 'P' {
			t.Fatalf("payload %x", p)
		}
		limit := int(binary.BigEndian.Uint16(p[1:3]))
		after := hex.EncodeToString(p[3:])
		page := map[string]json.RawMessage{}
		for _, k := range keys {
			if (len(p) == 3 || k > after) && len(page) < limit {
				page[k] = all[k]
			}
		}
		if len(page) == 0 {
			return nil
		}
		b, _ := json.Marshal(page)
		return b
	}
	got, err := WalkLTKN(paged)
	var m map[string]json.RawMessage
	if err != nil || json.Unmarshal(got, &m) != nil || len(m) != 600 || calls != 3 {
		t.Fatalf("paged walk: %d tokens in %d calls, %v", len(m), calls, err)
	}
	old, _ := json.Marshal(list(300))
	calls = 0
	got, err = WalkLTKN(func([]byte) []byte { calls++; return old })
	if err != nil || !bytes.Equal(got, old) || calls != 2 {
		t.Fatalf("older node: %d calls, %v", calls, err)
	}
	if got, err := WalkLTKN(func([]byte) []byte { return nil }); got != nil || err != nil {
		t.Fatalf("no tokens: %q %v", got, err)
	}
	for _, bad := range []string{"Timeout", "cannot read the token registry: x", `{"zz":{}}`} {
		if _, err := WalkLTKN(func([]byte) []byte { return []byte(bad) }); err == nil {
			t.Fatalf("reply %q accepted", bad)
		}
	}
}
