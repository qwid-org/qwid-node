package common

import (
	"encoding/hex"
	"testing"
)

func addrOf(t *testing.T, start byte) Address {
	t.Helper()
	var a Address
	for i := range a.ByteValue {
		a.ByteValue[i] = start + byte(i)
	}
	a.Primary = true
	return a
}

// IdentityAddress = H160( LB("QWID-identity-v1") ‖ first(20) ‖ second(20) )
// (stage 2B design section 1). The expected values were computed outside Go
// (Python hashlib.blake2b, digest_size=20).
func TestIdentityAddressVector(t *testing.T) {
	first, second := addrOf(t, 1), addrOf(t, 101)
	expected, reversed := "94347c31cf8adc247c0c4abe4460ba526fe68061", "87f5bcffe7e47372a797ac7cce60aae9c8a7429f"
	if AddressLength == 32 {
		expected, reversed = "344d0a30f11475ffb9a167fe759027d7a816cc95fb4f779e1ce196d0e1720a23", "55c540804bed4af55928228e26d81da8da9a236b18926b1c8825e358491e2181"
	}
	got := IdentityAddress(first, second)
	if h := hex.EncodeToString(got.GetBytes()); h != expected {
		t.Fatalf("IdentityAddress(first, second) = %s", h)
	}
	rev := IdentityAddress(second, first)
	if h := hex.EncodeToString(rev.GetBytes()); h != reversed {
		t.Fatalf("IdentityAddress(second, first) = %s", h)
	}
	if got.ByteValue == rev.ByteValue {
		t.Fatal("the order of the two key ids must matter")
	}
	if !got.Primary {
		t.Fatal("an identity address is a plain 20-byte address (Primary set, as Address.Init does)")
	}
	// The slot flag of a key id is not part of the identity: only its 20 bytes.
	s2 := second
	s2.Primary = false
	if IdentityAddress(first, s2).ByteValue != got.ByteValue {
		t.Fatal("the key id's slot flag changed the identity address")
	}
}

func TestProvesIdentity(t *testing.T) {
	k, p := addrOf(t, 1), addrOf(t, 101)
	id := IdentityAddress(k, p)
	if !ProvesIdentity(id, k, p) {
		t.Fatal("the first key with its partner must prove the identity")
	}
	if !ProvesIdentity(id, p, k) {
		t.Fatal("the second key with its partner must prove the identity (either order)")
	}
	if ProvesIdentity(id, k, addrOf(t, 50)) {
		t.Fatal("a wrong partner proved the identity")
	}
	if ProvesIdentity(id, k, Address{}) {
		t.Fatal("a zero partner proved an identity")
	}
	self := IdentityAddress(k, k)
	if ProvesIdentity(self, k, k) {
		t.Fatal("a key that is its own partner proved an identity")
	}
}
