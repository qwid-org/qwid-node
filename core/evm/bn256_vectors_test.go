package vm

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// EVM-12: the go-ethereum v1.17.11 precompile vectors for 0x06-0x08
// (testdata/precompiles, copied unchanged from its core/vm/testdata) through
// the precompiles of the set in force (Berlin). crypto/bn256 runs the
// cloudflare code on amd64 and arm64 - its assembly by default, its Go field
// arithmetic under -tags generic - so run this under both.
func TestBn256PrecompileVectors(t *testing.T) {
	for _, c := range []struct {
		file string
		addr byte
	}{{"bn256Add.json", 6}, {"bn256ScalarMul.json", 7}, {"bn256Pairing.json", 8}} {
		raw, err := os.ReadFile(filepath.Join("testdata", "precompiles", c.file))
		if err != nil {
			t.Fatal(err)
		}
		var vectors []struct {
			Input, Expected, Name string
			Gas                   uint64
		}
		if err := json.Unmarshal(raw, &vectors); err != nil {
			t.Fatal(err)
		}
		if len(vectors) == 0 {
			t.Fatalf("%s: no vectors", c.file)
		}
		p := PrecompiledContractsBerlin[common.BytesToVMAddress([]byte{c.addr})]
		for _, v := range vectors {
			in, err := hex.DecodeString(v.Input)
			if err != nil {
				t.Fatal(err)
			}
			want, err := hex.DecodeString(v.Expected)
			if err != nil {
				t.Fatal(err)
			}
			if gas := p.RequiredGas(in); gas != v.Gas {
				t.Errorf("%s %s: gas %d, want %d", c.file, v.Name, gas, v.Gas)
			}
			out, err := p.Run(in)
			if err != nil || !bytes.Equal(out, want) {
				t.Errorf("%s %s: %x (%v), want %x", c.file, v.Name, out, err, want)
			}
		}
	}
}
