package bn256

import (
	"math/big"
	"os"
	"regexp"
	"testing"
)

// EVM-12 (ported from go-ethereum v1.17.11): a twist point keeps t = z², and
// negation keeps z, so it must keep t. In the Miller loop the negated point
// is only ever the affine argument of lineFunctionAdd, which reads x and y.
func TestTwistNegKeepsT(t *testing.T) {
	p := &twistPoint{}
	p.Set(twistGen)
	n := &twistPoint{}
	n.Neg(p)
	if n.t != p.t || n.z != p.z {
		t.Fatalf("Neg: z %v t %v, want z %v t %v", n.z, n.t, p.z, p.t)
	}
}

// EVM-12: MulScalar multiplies its argument a, not its receiver. Its only
// caller (Invert) passes the receiver as a.
func TestGFp12MulScalarUsesItsArgument(t *testing.T) {
	a := Pair(new(G1).ScalarBaseMult(big.NewInt(3)), new(G2).ScalarBaseMult(big.NewInt(5))).p
	want := (&gfP12{}).Set(a)
	want.MulScalar(want, &a.x)
	got := (&gfP12{}).SetOne()
	got.MulScalar(a, &a.x)
	if *got != *want {
		t.Fatal("MulScalar(a, b) on another receiver did not give a·b")
	}
}

// EVM-12: Go's assembler reserves R27 (REGTMP, which it may clobber in any
// instruction it synthesises) and R28 (g), and R29 is the frame pointer:
// gfpMul is a frameless leaf, so a value left in R29 stays in its caller's
// frame pointer and breaks frame-pointer unwinding (execution tracer,
// profiles) - doc/asm.html, "ARM64".
func TestArm64AssemblyLeavesReservedRegisters(t *testing.T) {
	reserved := regexp.MustCompile(`\bR(27|28|29)\b`)
	for _, f := range []string{"gfp_arm64.s", "mul_arm64.h"} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if m := reserved.FindAll(src, -1); len(m) > 0 {
			t.Errorf("%s uses reserved registers %q", f, m)
		}
	}
}
