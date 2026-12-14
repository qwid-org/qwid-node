package common

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/crypto/blake2b"
)

// h160 computes H160( LB(domain) ‖ parts... ) independently of the code
// under test.
func h160(t *testing.T, parts ...[]byte) [AddressLength]byte {
	t.Helper()
	h, err := blake2b.New160(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range parts {
		h.Write(p)
	}
	var out [AddressLength]byte
	copy(out[:], h.Sum(nil))
	return out
}

func lb(b []byte) []byte {
	n := len(b)
	return append([]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}, b...)
}

// TestKeyIDVector: kid = H160( LB("QWID-key-v2") ‖ LB(scheme) ‖ key ).
func TestKeyIDVector(t *testing.T) {
	key := bytes.Repeat([]byte{1}, 897)
	got, err := KeyID("Falcon-padded-512", key)
	if err != nil {
		t.Fatal(err)
	}
	want := h160(t, lb([]byte("QWID-key-v2")), lb([]byte("Falcon-padded-512")), key)
	if got.ByteValue != want {
		t.Fatalf("KeyID = %x, want %x", got.ByteValue, want)
	}
	// The same key bytes under another scheme are another key.
	other, err := KeyID("Falcon-512", key)
	if err != nil || other.ByteValue == got.ByteValue {
		t.Fatalf("the scheme name is not part of the id (%v)", err)
	}
	for _, bad := range []struct {
		name string
		key  []byte
	}{{"", key}, {strings.Repeat("n", 33), key}, {"Falcon-padded-512", nil}, {"Falcon\x00512", key}} {
		if _, err := KeyID(bad.name, bad.key); err == nil {
			t.Errorf("KeyID(%q, %d bytes) gave no error", bad.name, len(bad.key))
		}
	}
}

func TestNamedKeyRoundTripAndRefusals(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 40)
	enc := EncodeNamedKey("MAYO-2", key)
	if !bytes.Equal(enc, append(lb([]byte("MAYO-2")), key...)) {
		t.Fatalf("encoding = %s", hex.EncodeToString(enc))
	}
	name, k, err := DecodeNamedKey(enc)
	if err != nil || name != "MAYO-2" || !bytes.Equal(k, key) {
		t.Fatalf("decoded %q, %d bytes, %v", name, len(k), err)
	}
	bad := map[string][]byte{
		"empty":             nil,
		"short prefix":      {0, 0, 0},
		"empty name":        append(lb(nil), key...),
		"name of 33 bytes":  append(lb([]byte(strings.Repeat("n", 33))), key...),
		"name with a NUL":   append(lb([]byte("MAYO\x002")), key...),
		"name with a space": append(lb([]byte("MAYO 2")), key...),
		"no key":            lb([]byte("MAYO-2")),
		"length past end":   {0, 0, 0, 9, 'M'},
	}
	for what, b := range bad {
		if _, _, err := DecodeNamedKey(b); err == nil {
			t.Errorf("%s: decoded without an error", what)
		}
	}
}

func TestSlotOfScheme(t *testing.T) {
	if p, ok := SlotOfScheme("Falcon-padded-512", "Falcon-padded-512", "MAYO-2"); !ok || !p {
		t.Fatal("the primary's name is not slot 1")
	}
	if p, ok := SlotOfScheme("MAYO-2", "Falcon-padded-512", "MAYO-2"); !ok || p {
		t.Fatal("the secondary's name is not slot 2")
	}
	if _, ok := SlotOfScheme("ML-DSA-44", "Falcon-padded-512", "MAYO-2"); ok {
		t.Fatal("a name of neither slot got a slot")
	}
	if _, ok := SlotOfScheme("", "Falcon-padded-512", ""); ok {
		t.Fatal("the empty name got a slot")
	}
}

// TestNamedKeyInSlots: the name decides the slot and the id; the key must
// have the named scheme's public-key length. Two schemes of one key length
// in force are told apart by name alone.
func TestNamedKeyInSlots(t *testing.T) {
	a, b := "SPHINCS+-SHA2-128s-simple", "SPHINCS+-SHAKE-128s-simple"
	key := bytes.Repeat([]byte{3}, 32)
	pa, err := NamedKeyInSlots(a, key, a, b)
	if err != nil || !pa.Primary || pa.Scheme != a {
		t.Fatalf("under the primary's name: %+v, %v", pa.Primary, err)
	}
	pb, err := NamedKeyInSlots(b, key, a, b)
	if err != nil || pb.Primary || pb.Scheme != b {
		t.Fatalf("under the secondary's name: %+v, %v", pb.Primary, err)
	}
	if pa.Address.ByteValue == pb.Address.ByteValue {
		t.Fatal("one key under two names has one id")
	}
	wantA, _ := KeyID(a, key)
	if pa.Address.ByteValue != wantA.ByteValue {
		t.Fatal("the id is not KeyID(scheme, key)")
	}
	if _, err := NamedKeyInSlots("Falcon-padded-512", key, "Falcon-padded-512", "MAYO-2"); err == nil {
		t.Fatal("a 32-byte key passed as a Falcon-padded-512 key")
	}
	if _, err := NamedKeyInSlots("MAYO-2", key, a, b); err == nil {
		t.Fatal("a key named for a scheme of neither slot passed")
	}
}
