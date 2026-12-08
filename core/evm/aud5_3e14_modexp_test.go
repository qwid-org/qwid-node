package vm

import (
	"bytes"
	"math"
	"math/big"
	"math/rand/v2"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/params"
)

// Stage 3E task 14 (design section 13, owner decision 2026-12-07): MODEXP is
// priced, in every instruction set, as
//
//	maxLen = max(baseLen, modLen), words = ceil(maxLen / 8)
//	mc  = 16 when maxLen <= 32, else 2 * words^2
//	adj = msb(expHead)                          when expLen <= 32 (0 for a zero head)
//	adj = 16 * (expLen - 32) + msb(expHead)     otherwise
//	gas = max(500, mc * max(1, adj))            (no divisor; beyond uint64: MaxUint64)
//
// so that a block full of MODEXP is no slower than other classes of work.

func TestModExpGasRule(t *testing.T) {
	if params.ModExpMinGas != 500 || params.ModExpSmallComplexity != 16 || params.ModExpLongExponentMultiplier != 16 {
		t.Fatalf("constants: min %d, small complexity %d, long-exponent multiplier %d",
			params.ModExpMinGas, params.ModExpSmallComplexity, params.ModExpLongExponentMultiplier)
	}
	ones := func(n int) []byte { return bytes.Repeat([]byte{0xFF}, n) }
	huge := new(big.Int).Lsh(big.NewInt(1), 64) // a length of 2^64 bytes
	lengths := func(b, e, m *big.Int) []byte {
		return append(append(common.LeftPadBytes(b.Bytes(), 32), common.LeftPadBytes(e.Bytes(), 32)...), common.LeftPadBytes(m.Bytes(), 32)...)
	}
	u := func(v uint64) *big.Int { return new(big.Int).SetUint64(v) }
	cases := []struct {
		name    string
		in      []byte
		want    uint64
		formula string
	}{
		{"8/1024/8 all-ones", modexpInput(8, 1024, 8, ones(8), ones(1024), ones(8)), 258_032, "16 * (16*992 + 255)"},
		{"1/32/1 all-ones", modexpInput(1, 32, 1, []byte{3}, ones(32), []byte{0xFB}), 4_080, "max(500, 16*255)"},
		{"1/1/1", modexpInput(1, 1, 1, []byte{3}, []byte{2}, []byte{5}), 500, "max(500, 16*1): the floor"},
		{"1/1/1 zero exponent", modexpInput(1, 1, 1, []byte{3}, []byte{0}, []byte{5}), 500, "max(500, 16*max(1, 0))"},
		{"32/32/32 all-ones", modexpInput(32, 32, 32, ones(32), ones(32), ones(32)), 4_080, "16*255 (maxLen 32: mc 16)"},
		{"33/32/33 all-ones", modexpInput(33, 32, 33, ones(33), ones(32), ones(33)), 12_750, "2*5^2*255 (maxLen 33: words 5)"},
		{"1/33/1 all-ones head", modexpInput(1, 33, 1, []byte{3}, ones(33), []byte{0xFB}), 16 * (16*1 + 255), "16 * (16*1 + 255) (expLen 33)"},
		{"33/33/33 all-ones head", modexpInput(33, 33, 33, ones(33), ones(33), ones(33)), 50 * (16*1 + 255), "2*5^2 * (16*1 + 255)"},
		{"64/1024/64 all-ones", modexpInput(64, 1024, 64, ones(64), ones(1024), ones(64)), 128 * 16_127, "2*8^2 * (16*992 + 255)"},
		{"zero lengths", modexpInput(0, 0, 0, nil, nil, nil), 500, "max(500, 16*1)"},
		{"empty input", nil, 500, "max(500, 16*1)"},
		{"modLen 2^64", lengths(u(1), u(1), huge), math.MaxUint64, "2*(2^61)^2 beyond uint64"},
		{"expLen 2^64", lengths(u(1), huge, u(1)), math.MaxUint64, "16 * 16*(2^64-32) beyond uint64"},
	}
	for _, c := range cases {
		if got := (&bigModExp{}).RequiredGas(c.in); got != c.want {
			t.Errorf("%s: gas %d, want %d = %s", c.name, got, c.want, c.formula)
		}
	}
}

// One configuration in every instruction set: the precompile at 0x05 of
// every map prices alike.
func TestModExpOneConfigurationInEveryInstructionSet(t *testing.T) {
	in := modexpInput(8, 1024, 8, bytes.Repeat([]byte{0xFF}, 8), bytes.Repeat([]byte{0xFF}, 1024), bytes.Repeat([]byte{0xFF}, 8))
	at := common.BytesToVMAddress([]byte{5})
	for name, set := range map[string]map[common.Address]PrecompiledContract{
		"Byzantium": PrecompiledContractsByzantium, "Istanbul": PrecompiledContractsIstanbul, "Berlin": PrecompiledContractsBerlin,
	} {
		pc, ok := set[at]
		if !ok {
			t.Fatalf("%s: no MODEXP precompile", name)
		}
		if got := pc.RequiredGas(in); got != 258_032 {
			t.Errorf("%s: 8/1024/8 costs %d, want 258,032", name, got)
		}
	}
}

// The repricing changes the gas only: Run's output is what big.Int.Exp
// gives, left-padded to the modulus length.
func TestModExpOutputUnchanged(t *testing.T) {
	r := rand.New(rand.NewChaCha8([32]byte{14}))
	rnd := func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(r.Uint32())
		}
		return b
	}
	for i := 0; i < 20; i++ {
		bl, el, ml := 1+r.IntN(64), 1+r.IntN(64), 1+r.IntN(64)
		base, exp, mod := rnd(bl), rnd(el), rnd(ml)
		mod[0] |= 1 // a non-zero modulus
		got, err := (&bigModExp{}).Run(modexpInput(uint64(bl), uint64(el), uint64(ml), base, exp, mod))
		if err != nil {
			t.Fatalf("input %d: %v", i, err)
		}
		b, e, m := new(big.Int).SetBytes(base), new(big.Int).SetBytes(exp), new(big.Int).SetBytes(mod)
		want := common.LeftPadBytes(new(big.Int).Exp(b, e, m).Bytes(), ml)
		if !bytes.Equal(got, want) {
			t.Fatalf("input %d (%d/%d/%d): output %x, want %x", i, bl, el, ml, got, want)
		}
	}
}
