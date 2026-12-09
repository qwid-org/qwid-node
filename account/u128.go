package account

import "math/bits"

// U128 is an unsigned 128-bit integer, Hi the upper and Lo the lower 64 bits.
// In a record it is 16 bytes little-endian: Lo, then Hi (design 0). The
// reward accumulator (accumulator.go) computes on it with math/bits only:
// every operation reports overflow instead of wrapping.
type U128 struct{ Hi, Lo uint64 }

// IsZero reports whether u is 0.
func (u U128) IsZero() bool { return u.Hi == 0 && u.Lo == 0 }

// Cmp compares u and v: -1, 0 or +1.
func (u U128) Cmp(v U128) int {
	switch {
	case u.Hi < v.Hi || (u.Hi == v.Hi && u.Lo < v.Lo):
		return -1
	case u == v:
		return 0
	}
	return 1
}

// Add returns u + v; ok is false when the sum does not fit in 128 bits.
func (u U128) Add(v U128) (sum U128, ok bool) {
	lo, c := bits.Add64(u.Lo, v.Lo, 0)
	hi, c := bits.Add64(u.Hi, v.Hi, c)
	return U128{Hi: hi, Lo: lo}, c == 0
}

// Sub returns u - v; ok is false when v > u.
func (u U128) Sub(v U128) (diff U128, ok bool) {
	lo, b := bits.Sub64(u.Lo, v.Lo, 0)
	hi, b := bits.Sub64(u.Hi, v.Hi, b)
	return U128{Hi: hi, Lo: lo}, b == 0
}

// u192 is an unsigned 192-bit intermediate, limbs little-endian: the value
// is w[0] + w[1]*2^64 + w[2]*2^128. The accumulator's products and its
// Distribute numerator need it (design 5.1: S x (acc - accPaid) < 2^180).
type u192 [3]uint64

// mul64x128 returns a * u exactly (at most 192 bits).
func mul64x128(a uint64, u U128) u192 {
	h0, l0 := bits.Mul64(a, u.Lo)
	h1, l1 := bits.Mul64(a, u.Hi)
	mid, c := bits.Add64(h0, l1, 0)
	return u192{l0, mid, h1 + c} // h1 <= 2^64-2, so h1 + c does not wrap
}

// divmod64 returns w / d and w mod d for d > 0.
func (w u192) divmod64(d uint64) (q u192, r uint64) {
	q[2], r = bits.Div64(0, w[2], d)
	q[1], r = bits.Div64(r, w[1], d)
	q[0], r = bits.Div64(r, w[0], d)
	return q, r
}

// u128 returns w as a U128; ok is false when w[2] != 0.
func (w u192) u128() (U128, bool) {
	return U128{Hi: w[1], Lo: w[0]}, w[2] == 0
}
