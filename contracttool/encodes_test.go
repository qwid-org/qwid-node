package contracttool

import (
	"math/big"
	"runtime"
	"testing"

	"github.com/qwid-org/qwid-node/core/abi"
)

// TestEncodesBoundsWhatItDecodes: lists that all point at the same words would
// decode to far more than was deployed.
func TestEncodesBoundsWhatItDecodes(t *testing.T) {
	typ, err := abi.NewType("uint256[][][]", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	in := abi.Arguments{{Type: typ}}
	good, err := in.Pack([][][]*big.Int{{{big.NewInt(1)}}})
	if err != nil || !encodes(in, good) {
		t.Fatalf("honest arguments refused: %v", err)
	}
	word := func(n int) []byte { return big.NewInt(int64(n)).FillBytes(make([]byte, 32)) }
	const n = 150
	data := word(32)
	for level := 0; level < 2; level++ { // every item points at the one list that follows
		data = append(data, word(n)...)
		for i := 0; i < n; i++ {
			data = append(data, word(32*n)...)
		}
	}
	data = append(data, word(n)...)
	data = append(data, make([]byte, 32*n)...)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if encodes(in, data) {
		t.Fatal("overlapping lists taken for an encoding")
	}
	runtime.ReadMemStats(&after)
	if used := after.TotalAlloc - before.TotalAlloc; used > 32<<20 {
		t.Fatalf("%d bytes of arguments took %d MB", len(data), used>>20)
	}
}
