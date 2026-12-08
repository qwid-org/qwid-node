package account

// U128 is an unsigned 128-bit integer, Hi the upper and Lo the lower 64 bits.
// In a record it is 16 bytes little-endian: Lo, then Hi (design 0). Its
// arithmetic (the reward accumulator) comes with stage 3F Task 4.
type U128 struct{ Hi, Lo uint64 }

// IsZero reports whether u is 0.
func (u U128) IsZero() bool { return u.Hi == 0 && u.Lo == 0 }
