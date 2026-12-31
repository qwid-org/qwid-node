package handlers

import (
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/crypto"
)

// The page used to encode by itself and turned 1.5 and 1e18 into 1, rounded
// numbers beyond 2^53 and laid text out as no contract reads it.
func TestEncodeContractInput(t *testing.T) {
	const abi = `[{"type":"function","name":"n","inputs":[{"name":"v","type":"uint256"}]},
		{"type":"function","name":"i","inputs":[{"name":"v","type":"int64"}]},
		{"type":"function","name":"s","inputs":[{"name":"t","type":"string"},{"name":"b","type":"bool"}]},
		{"type":"function","name":"l","inputs":[{"name":"v","type":"uint8[]"}]},
		{"type":"function","name":"a","inputs":[{"name":"to","type":"address"}]},
		{"type":"function","name":"none","inputs":[]}]`
	word := func(s string) string { return strings.Repeat("0", 64-len(s)) + s }
	encode := func(function, arguments string) (int, map[string]string) {
		body, _ := json.Marshal(map[string]string{"abi": abi, "function": function, "arguments": arguments})
		w := httptest.NewRecorder()
		EncodeContractInput(w, httptest.NewRequest("POST", "/api/smartcontract/encode", strings.NewReader(string(body))))
		var res map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		return w.Code, res
	}
	for _, c := range []struct{ function, arguments, want string }{
		{"n(uint256)", "100", word("64")},
		{"n(uint256)", "9007199254740993", word("20000000000001")}, // 2^53 + 1
		{"n(uint256)", "1000000000000000000000", word("3635c9adc5dea00000")},
		{"n(uint256)", "0xff", word("ff")},
		{"i(int64)", "-1", strings.Repeat("f", 64)},
		{"s(string,bool)", ` "a, b" , true `, word("40") + word("1") + word("4") + "612c2062" + strings.Repeat("0", 56)},
		{"l(uint8[])", "[1, 2]", word("20") + word("2") + word("1") + word("2")},
		{"a(address)", "0x" + strings.Repeat("ab", 20), word(strings.Repeat("ab", 20))},
		{"none()", " ", ""},
	} {
		code, res := encode(c.function, c.arguments)
		if want := hex.EncodeToString(crypto.Keccak256([]byte(c.function))[:4]) + c.want; code != 200 || res["data"] != want {
			t.Errorf("%s with %q: %d %v, want %s", c.function, c.arguments, code, res, want)
		}
	}
	for _, c := range []struct{ function, arguments, why string }{
		{"n(uint256)", "1.5", "whole number"},
		{"n(uint256)", "1e18", "whole number"},
		{"n(uint256)", "12abc", "whole number"},
		{"n(uint256)", "-1", "does not fit"},
		{"n(uint256)", "", "takes 1 argument"},
		{"n(uint256)", "1,2", "takes 1 argument"},
		{"l(uint8[])", "[1,256]", "does not fit"},
		{"a(address)", strings.Repeat("ab", 20), "0x in front"},
		{"s(string,bool)", "'x', true", "double quotes"},
		{"s(string,bool)", `"x, true`, "double quotes"},
		{"gone()", "", "no function"},
	} {
		if code, res := encode(c.function, c.arguments); code != 400 || res["data"] != "" || !strings.Contains(res["error"], c.why) {
			t.Errorf("%s with %q: %d %v, want a refusal naming %q", c.function, c.arguments, code, res, c.why)
		}
	}
	if _, err := encodeContractInput(" ", "n(uint256)", "1"); err == nil {
		t.Error("encoded without an ABI")
	}
}
