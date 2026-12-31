package keyactions

import (
	"encoding/hex"
	"math/big"
	"strconv"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto"
)

func word(h string) string { return strings.Repeat("0", 64-len(h)) + h }

// A contract call's result is shown as values, by the ABI's types.
func TestReadableResult(t *testing.T) {
	const addr = "e55dcbffe478196be50be1800437b3e4759dde15"
	var raw [common.AddressLength]byte
	b, _ := hex.DecodeString(addr)
	copy(raw[:], b)
	who := common.AddressForCopy(raw)
	text := func(s string) string {
		return word(hex.EncodeToString([]byte{byte(len(s))})) + hex.EncodeToString([]byte(s)) + strings.Repeat("0", 64-2*len(s))
	}

	for _, c := range []struct{ name, outputs, data, want string }{
		{"number", `{"type":"uint256","name":""}`, word("2a"), "42"},
		{"larger than int64", `{"type":"uint256","name":""}`, strings.Repeat("f", 64), new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1)).String()},
		{"negative", `{"type":"int64","name":""}`, strings.Repeat("f", 64), "-1"},
		{"uint8", `{"type":"uint8","name":""}`, word("12"), "18"},
		{"bool", `{"type":"bool","name":""}`, word("1"), "true"},
		{"address", `{"type":"address","name":""}`, word(addr), who},
		{"zero address", `{"type":"address","name":""}`, word(""), "none (the zero address)"},
		{"bytes4", `{"type":"bytes4","name":""}`, "deadbeef" + strings.Repeat("0", 56), "0xdeadbeef"},
		{"string", `{"type":"string","name":""}`, word("20") + text("Zażółć"), `"Zażółć"`},
		{"string with a line break", `{"type":"string","name":""}`, word("20") + text("a\nowner: b"), `"a\nowner: b"`},
		{"string with look-alike quotes", `{"type":"string","name":""}`, word("20") + text("a” ＂ ok"), `"a\u201d \uff02 ok"`},
		{"named and unnamed", `{"type":"uint64","name":"pot"},{"type":"bool","name":""}`, word("5") + word("0"), "pot: 5\n2: false"},
		{"addresses", `{"type":"address[]","name":""}`, word("20") + word("2") + word(addr) + word(""), "[" + who + ", none (the zero address)]"},
		{"struct", `{"type":"tuple","name":"r","components":[{"type":"address","name":"winner"},{"type":"uint256","name":"pot"}]}`, word(addr) + word("7"), "r: {winner: " + who + ", pot: 7}"},
	} {
		t.Run(c.name, func(t *testing.T) {
			abiJSON := `[{"type":"function","name":"other","inputs":[],"outputs":[]},{"type":"function","name":"f","inputs":[],"stateMutability":"view","outputs":[` + c.outputs + `]}]`
			data, err := hex.DecodeString(c.data)
			if err != nil {
				t.Fatal(err)
			}
			got, err := ReadableResult(abiJSON, crypto.Keccak256([]byte("f()"))[:4], data)
			if err != nil || got != c.want {
				t.Fatalf("got %q, %v; want %q", got, err, c.want)
			}
		})
	}
}

// What cannot be read is an error with a reason, never a wrong value.
func TestUnReadableResult(t *testing.T) {
	f := crypto.Keccak256([]byte("f()"))[:4]
	const abiF = `[{"type":"function","name":"f","inputs":[],"outputs":[{"type":"string","name":""}]}]`
	huge, _ := hex.DecodeString(word("20") + strings.Repeat("f", 64))
	for name, c := range map[string]struct {
		abi        string
		input, out []byte
		want       string
	}{
		"no ABI":            {"", f, nil, "load the contract's ABI"},
		"broken ABI":        {"{", f, nil, "cannot be read"},
		"no selector":       {abiF, nil, nil, "names no function"},
		"other function":    {abiF, []byte{1, 2, 3, 4}, nil, "not in the ABI"},
		"no contract there": {abiF, f, nil, "check the contract address"},
		"length lies":       {abiF, f, huge, "does not match"},
		"short":             {abiF, f, []byte{1}, "does not match"},
	} {
		if got, err := ReadableResult(c.abi, c.input, c.out); err == nil || got != "" || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
	}
	if got, err := ReadableResult(`[{"type":"function","name":"f","inputs":[],"outputs":[]}]`, f, nil); err != nil || got != "The function returns no value." {
		t.Errorf("no outputs: %q, %v", got, err)
	}
}

// The parts of a result may overlap, so its size says little of what it decodes
// to: that is bounded before decoding.
func TestResultTooLargeOnceDecoded(t *testing.T) {
	texts := strings.TrimSuffix(strings.Repeat(`{"name":"s","type":"string"},`, 300), ",")
	for i := 0; strings.Contains(texts, `"s"`); i++ {
		texts = strings.Replace(texts, `"s"`, `"s`+strconv.Itoa(i)+`"`, 1)
	}
	for _, c := range []struct {
		out   string // of the ABI
		size  int
		shown bool
	}{
		{`{"type":"uint256[]"}`, 64 << 10, true},
		{`{"type":"string[]"}`, 32 << 10, true},
		{`{"type":"string[]"}`, 4 << 20, false},
		{`{"type":"uint256[][]"}`, 16 << 10, true},
		{`{"type":"uint256[][][]"}`, 1 << 10, true},
		{`{"type":"uint256[][][]"}`, 64 << 10, false},
		{`{"type":"string[][]"}`, 64 << 10, false},
		{`{"type":"uint256[1000000000][]"}`, 1 << 10, false},
		{`{"type":"bytes1000000000"}`, 1 << 10, false},
		{`{"type":"bytes60000[]"}`, 64 << 10, false},
		{`{"type":"bytes32[]"}`, 64 << 10, true},
		{`{"type":"bytes[][2]"}`, 64 << 10, false},
		{`{"type":"tuple[]","components":[` + texts + `]}`, 64 << 10, false},
	} {
		out := make([]byte, c.size) // empty lists
		out[31] = 32
		_, err := ReadableResult(`[{"type":"function","name":"f","inputs":[],"outputs":[`+c.out+`]}]`, crypto.Keccak256([]byte("f()"))[:4], out)
		if (err == nil) != c.shown {
			t.Errorf("%.40s of %d bytes: %v", c.out, c.size, err)
		}
	}
}

// A name of the ABI is printed beside the value: it must not forge a line.
func TestReadableResultRefusesForgedNames(t *testing.T) {
	for _, name := range []string{`locked: false\\nowner`, "\u202etnuoma", `\\u202etnuoma`} {
		_, err := ReadableResult(`[{"type":"function","name":"f","inputs":[],"outputs":[{"name":"`+name+`","type":"uint256"}]}]`, crypto.Keccak256([]byte("f()"))[:4], make([]byte, 32))
		if err == nil || !strings.Contains(err.Error(), "characters no ABI needs") {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, field := range []string{`"name":"locked: false      owner"`, `"NAME" : "a b"`, `"name":"1a"`,
		`"type":"uint256 free, no coins move"`, `"type":"uint256[] free"`, `"Type":"uint256\n"`} {
		if err := ABITextRefusal(`[{"inputs":[{` + field + `}]}]`); err == nil {
			t.Errorf("%s is taken", field)
		}
	}
	for _, field := range []string{`"name":""`, `"name":"_a$1"`, `"type":"tuple[2][]"`, `"type":"bytes32"`, `"type":"constructor"`,
		`"type":"address","internalType":"contract Foo"`} {
		if err := ABITextRefusal(`[{"inputs":[{` + field + `}]}]`); err != nil {
			t.Errorf("%s: %v", field, err)
		}
	}
}
