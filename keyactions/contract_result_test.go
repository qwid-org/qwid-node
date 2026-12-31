package keyactions

import (
	"encoding/hex"
	"math/big"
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

func TestDeeplyNestedResultIsNotDecoded(t *testing.T) {
	for typ, shown := range map[string]bool{"uint256[][]": true, "string[]": true, "uint256[][][]": false, "string[][]": false, "bytes[][2]": false} {
		abiJSON := `[{"type":"function","name":"f","inputs":[],"outputs":[{"type":"` + typ + `"}]}]`
		out := make([]byte, 64) // an empty list
		out[31] = 32
		_, err := ReadableResult(abiJSON, crypto.Keccak256([]byte("f()"))[:4], out)
		if (err == nil) != shown {
			t.Errorf("%s: %v", typ, err)
		}
	}
}

// Overlapping strings: every offset names the same long one.
func TestLongResultIsNotDecoded(t *testing.T) {
	const abiJSON = `[{"type":"function","name":"f","inputs":[],"outputs":[{"type":"string[]"}]}]`
	result := func(n int) []byte { // n offsets, then a string of n words
		out := []byte{}
		add := func(v int) { out = append(out, new(big.Int).SetInt64(int64(v)).FillBytes(make([]byte, 32))...) }
		add(32)
		add(n)
		for range n {
			add(32 * n)
		}
		add(32 * n)
		return append(out, make([]byte, 32*n)...)
	}
	for n, shown := range map[int]bool{100: true, 1000: true, 60_000: false} {
		if _, err := ReadableResult(abiJSON, crypto.Keccak256([]byte("f()"))[:4], result(n)); (err == nil) != shown {
			t.Errorf("%d strings: %v", n, err)
		}
	}
}
