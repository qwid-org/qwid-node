package keyactions

import (
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto"
)

// GHSA-f88m-8fh7-6xr7: the arguments of a contract call are encoded by the
// ABI's types, and one the type does not hold exactly is refused.
func TestEncodeContractCall(t *testing.T) {
	const addr = "e55dcbffe478196be50be1800437b3e4759dde15"
	var raw [common.AddressLength]byte
	b, _ := hex.DecodeString(addr)
	copy(raw[:], b)
	who := common.AddressText(raw)
	num := func(s string) string {
		n, _ := new(big.Int).SetString(s, 10)
		return word(n.Text(16))
	}
	right := func(h string) string { return h + strings.Repeat("0", (64-len(h)%64)%64) }
	minusOne := strings.Repeat("f", 64)
	max256 := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1)).String()

	for _, c := range []struct{ types, args, want string }{
		{"uint256", "20000000000000000000", num("20000000000000000000")}, // became 1.55 tokens
		{"uint256", "18446744073709551616", num("18446744073709551616")}, // became 0
		{"uint256", "9007199254740993", num("9007199254740993")},         // was rounded
		{"uint256", "0", word("")},
		{"uint256", max256, minusOne},
		{"uint256", "0x2a", word("2a")},
		{"int256", "-1", minusOne}, // became 2^64-1
		{"int64", "-9223372036854775808", strings.Repeat("f", 48) + "8000000000000000"},
		{"int64", "-0", word("")},
		{"uint8", "255", word("ff")},
		{"uint24", "16777215", word("ffffff")},
		{"bool,bool", "true,false", word("1") + word("")},
		{"address,uint256", who + ", 5", word(addr) + word("5")},
		{"address", "0x" + addr, word(addr)},
		{"bytes4", "0x01ffc9a7", right("01ffc9a7")}, // was padded on the left
		{"bytes", "0x0102", word("20") + word("2") + right("0102")},
		{"string", `"a, b"`, word("20") + word("4") + right(hex.EncodeToString([]byte("a, b")))},
		{"string", "it's", word("20") + word("4") + right(hex.EncodeToString([]byte("it's")))},
		{"string", `""`, word("20") + word("")},
		{"uint256,string", `7,"x"`, word("7") + word("40") + word("1") + right("78")},
		{"uint256[]", "[1, 2]", word("20") + word("2") + word("1") + word("2")},
		{"uint256[]", "[]", word("20") + word("")},
		{"uint8[2]", "[1,2]", word("1") + word("2")},
		{"string[]", `["a,]",b]`, word("20") + word("2") + word("40") + word("80") + word("3") + right("612c5d") + word("1") + right("62")},
		{"", "", ""},
	} {
		t.Run(c.types+" "+c.args, func(t *testing.T) {
			data, readable, err := EncodeContractCall(functionABI(c.types), "f("+c.types+")", c.args)
			if err != nil {
				t.Fatal(err)
			}
			want := hex.EncodeToString(crypto.Keccak256([]byte("f(" + c.types + ")"))[:4]) + c.want
			if got := hex.EncodeToString(data); got != want {
				t.Fatalf("data\n%s, want\n%s", got, want)
			}
			if readable == "" {
				t.Fatal("nothing says what the data holds")
			}
		})
	}

	for _, c := range []struct{ types, args string }{
		{"uint256", "1e18"}, {"uint256", "100.5"}, {"uint256", "1 000"}, {"uint256", "1_000"},
		{"uint256", "+1"}, {"uint256", "-1"}, {"uint256", ""}, {"uint256", "0x"}, {"uint256", "0x-1"}, {"uint256", "--1"},
		{"uint256", max256 + "0"}, {"uint256", `"5"`}, {"uint256", who},
		{"uint8", "256"}, {"int8", "128"}, {"int8", "-129"},
		{"uint256,uint256", "1"}, {"uint256", "1,2"}, {"", "1"},
		{"bool", "1"}, {"bool", "True"},
		{"address", addr}, {"address", "0x1234"}, {"address", who[:41] + "q"},
		{"bytes4", "0x01"}, {"bytes4", "01ffc9a7"}, {"bytes", "0x123"}, {"bytes32", "0x01"},
		{"string", `"a`}, {"string", `"a" b`},
		{"uint256[]", "1"}, {"uint256[]", "[1"}, {"uint256[]", "1]"}, {"uint8[2]", "[1]"}, {"uint8[]", "[1,256]"},
	} {
		if data, _, err := EncodeContractCall(functionABI(c.types), "f("+c.types+")", c.args); err == nil {
			t.Errorf("%s given %q was encoded as %x", c.types, c.args, data)
		}
	}
	for _, c := range [][2]string{{"", "f()"}, {"[{", "f()"}, {functionABI("uint256"), "g(uint256)"}, {functionABI("uint256"), "f"}} {
		if _, _, err := EncodeContractCall(c[0], c[1], ""); err == nil {
			t.Errorf("a call of %s was encoded with the ABI %q", c[1], c[0])
		}
	}
}

// What the page shows is read back from the data.
func TestEncodedCallIsShownByName(t *testing.T) {
	abi := `[{"type":"function","name":"transfer","inputs":[{"name":"to","type":"address"},{"name":"amount","type":"uint256"}],"outputs":[]}]`
	_, readable, err := EncodeContractCall(abi, "transfer(address,uint256)", "0xe55dcbffe478196be50be1800437b3e4759dde15,20000000000000000000")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readable, "to: qwd2") || !strings.HasSuffix(readable, "\namount: 20000000000000000000") {
		t.Fatalf("shown as %q", readable)
	}
}

func functionABI(types string) string {
	var in []string
	for _, typ := range strings.Split(types, ",") {
		if typ != "" {
			in = append(in, `{"name":"","type":"`+typ+`"}`)
		}
	}
	return `[{"type":"function","name":"f","inputs":[` + strings.Join(in, ",") + `],"outputs":[]}]`
}

// The ABI is pasted text: a type of it must not take the memory of the program.
func TestEncodeContractCallRefusesHugeTypes(t *testing.T) {
	for typ, arguments := range map[string]string{
		"uint9999999999999":                "1",
		"uint9999999999999[]":              "[1]",
		"uint8[1000000000000][]":           "[[1]]",
		"uint8[1000000000000]":             "[1]",
		"uint7":                            "1",
		"uint8" + strings.Repeat("[]", 17): "[]",
	} {
		abiJSON := `[{"type":"function","name":"f","inputs":[{"name":"v","type":"` + typ + `"}],"outputs":[]}]`
		if data, _, err := EncodeContractCall(abiJSON, "f("+typ+")", arguments); err == nil || data != nil {
			t.Errorf("%.40s: encoded as %x", typ, data)
		}
	}
	if _, _, err := EncodeContractCall(`[{"type":"function","name":"f","inputs":[{"name":"v","type":"uint8[3][]"}],"outputs":[]}]`, "f(uint8[3][])", "[[1,2,3]]"); err != nil {
		t.Error(err)
	}
}
