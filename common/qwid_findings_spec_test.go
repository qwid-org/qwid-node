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

// TestQWID16_IsValidPubKeyLengthGatesRegistration verifies the QWID-2026-16
// gate: a registered key's byte length must be the public-key length of the
// scheme of its slot (GOV-04: in the configuration it is judged against, the
// parent's). Arbitrary lengths - the vector for bloating the pubkey trie and
// decode cache with unverifiable bytes - are rejected, and zero/negative
// lengths never validate.
func TestQWID16_NamedKeyLengthGatesRegistration(t *testing.T) {
	const prim, sec = "Falcon-padded-512", "MAYO-2"
	const primLen, secLen = 897, 4912
	cases := []struct {
		name   string
		scheme string
		n      int
		want   bool
	}{
		{"primary key under the primary's name accepted", prim, primLen, true},
		{"secondary key under the secondary's name accepted", sec, secLen, true},
		{"primary length under the secondary's name rejected", sec, primLen, false},
		{"secondary length under the primary's name rejected", prim, secLen, false},
		{"arbitrary large junk rejected (primary)", prim, 1 << 20, false},
		{"arbitrary large junk rejected (secondary)", sec, 1 << 20, false},
		{"off-by-one rejected", prim, primLen + 1, false},
		{"zero length rejected", prim, 0, false},
		{"a scheme in neither slot rejected", "MAYO-1", 1420, false},
	}
	for _, c := range cases {
		_, err := NamedKeyInSlots(c.scheme, make([]byte, c.n), prim, sec)
		if (err == nil) != c.want {
			t.Errorf("%s: NamedKeyInSlots(%s, %d bytes) = %v, want accepted=%v", c.name, c.scheme, c.n, err, c.want)
		}
	}
}
