package common

// Lock-in tests for the smart-contract return-data decoders (QWID-2026-09).
// The inputs are contract-controlled; malformed data must decode to
// zero-values deterministically, never panic. Fix already applied — keep green.

import "testing"

func TestQWID09_GetUintFromSCByteToleratesShortInput(t *testing.T) {
	for _, n := range []int{0, 1, 7, 24, 31} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("GetUintFromSCByte panicked on %d-byte contract return (%v) — "+
						"this is on the block-application path (QWID-2026-09)", n, r)
				}
			}()
			if got := GetUintFromSCByte(make([]byte, n)); got != 0 {
				t.Fatalf("short input returned %d, want 0", got)
			}
		}()
	}
}

func TestQWID09_GetStringFromSCBytesToleratesMalformed(t *testing.T) {
	cases := [][]byte{
		nil,
		make([]byte, 10), // shorter than one word
		make([]byte, 32), // length word present, no data
		func() []byte { // declares a huge length
			b := make([]byte, 64)
			for i := 24; i < 32; i++ {
				b[i] = 0xff
			}
			return b
		}(),
	}
	for i, c := range cases {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("GetStringFromSCBytes panicked on malformed case %d (%v) (QWID-2026-09)", i, r)
				}
			}()
			_ = GetStringFromSCBytes(c, 0) // any deterministic result; must not panic
		}()
	}
}

// TestQWID16_IsValidPubKeyLengthGatesRegistration verifies the QWID-2026-16
// gate: a registered key's byte length must be the public-key length of the
// scheme of its slot (GOV-04: in the configuration it is judged against, the
// parent's). Arbitrary lengths - the vector for bloating the pubkey trie and
// decode cache with unverifiable bytes - are rejected, and zero/negative
// lengths never validate.
func TestQWID16_IsValidPubKeyLengthGatesRegistration(t *testing.T) {
	const prim, sec = "Falcon-padded-512", "MAYO-2"
	const primLen, secLen = 897, 4912
	cases := []struct {
		name    string
		n       int
		primary bool
		want    bool
	}{
		{"primary length accepted", primLen, true, true},
		{"secondary length accepted", secLen, false, true},
		{"primary length wrong slot rejected", primLen, false, false},
		{"secondary length wrong slot rejected", secLen, true, false},
		{"arbitrary large junk rejected (primary)", 1 << 20, true, false},
		{"arbitrary large junk rejected (secondary)", 1 << 20, false, false},
		{"off-by-one rejected", primLen + 1, true, false},
		{"zero length rejected", 0, true, false},
		{"negative length rejected", -1, false, false},
	}
	for _, c := range cases {
		if got := IsValidPubKeyLength(c.n, c.primary, prim, sec); got != c.want {
			t.Errorf("%s: IsValidPubKeyLength(%d, primary=%v)=%v, want %v", c.name, c.n, c.primary, got, c.want)
		}
	}
}
