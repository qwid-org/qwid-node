package bn256

import (
	"bytes"
	"math/big"
	"testing"
)

// EVM-12 (ported from go-ethereum v1.17.11): MulScalar multiplies its
// argument a, not its receiver. Its only caller (Invert) passes the receiver
// as a. This package backs crypto/bn256 only off amd64 and arm64.
func TestGFp12MulScalarUsesItsArgument(t *testing.T) {
	pool := new(bnPool)
	a := Pair(new(G1).ScalarBaseMult(big.NewInt(3)), new(G2).ScalarBaseMult(big.NewInt(5))).p
	want := newGFp12(pool).Set(a)
	want.MulScalar(want, a.x, pool)
	got := newGFp12(pool).SetOne()
	got.MulScalar(a, a.x, pool)
	if !bytes.Equal((&GT{got}).Marshal(), (&GT{want}).Marshal()) {
		t.Fatal("MulScalar(a, b) on another receiver did not give a·b")
	}
}
