package common

import (
	"bytes"
	"errors"
	"testing"
)

func secretOf(b byte) []byte { return bytes.Repeat([]byte{b}, RecoverySecretLength) }

func TestRecoveryAddressesAreReservedAndDistinct(t *testing.T) {
	if RecoveryBindAddress == RecoveryRevealAddress {
		t.Fatal("bind and reveal share an address")
	}
	if !IsRecoveryAddress(RecoveryBindAddress) || !IsRecoveryAddress(RecoveryRevealAddress) {
		t.Fatal("reserved address not recognised")
	}
	var plain Address
	plain.ByteValue[19] = 7
	if IsRecoveryAddress(plain) {
		t.Fatal("ordinary address recognised as reserved")
	}
}

func TestRecoveryHashesAreDomainSeparatedAndDeterministic(t *testing.T) {
	c1, err := RecoveryCommitment(secretOf(1))
	if err != nil {
		t.Fatal(err)
	}
	c1b, _ := RecoveryCommitment(secretOf(1))
	c2, _ := RecoveryCommitment(secretOf(2))
	if c1 != c1b || c1 == c2 {
		t.Fatal("commitment not deterministic or not secret-dependent")
	}
	tag, err := RecoveryTag(secretOf(1))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(tag[:20], c1.ByteValue[:]) {
		t.Fatal("tag and commitment share a prefix: domains not separated")
	}
	var id, k, next Address
	id.ByteValue[0], k.ByteValue[0], next.ByteValue[0] = 1, 2, 3
	p1, _ := RecoveryPayload(id, k, next, secretOf(1))
	k.ByteValue[0] = 9
	p2, _ := RecoveryPayload(id, k, next, secretOf(1))
	if p1 == p2 {
		t.Fatal("payload does not bind the new key")
	}
	if RecoveryBindKey(id, tag, p1) == RecoveryBindKey(next, tag, p1) {
		t.Fatal("bind key does not bind the identity")
	}
	// P-03: a bind with another payload must not collide with the owner's.
	if RecoveryBindKey(id, tag, p1) == RecoveryBindKey(id, tag, p2) {
		t.Fatal("bind key does not bind the payload")
	}
}

func TestRecoveryCommitmentRejectsWrongSecretLength(t *testing.T) {
	if _, err := RecoveryCommitment([]byte{1, 2, 3}); err == nil {
		t.Fatal("short secret accepted")
	}
}

// Stage 2A: the address-opening message takes the ChainTag in place of the
// chain id, so an opening signed on one network is useless on another, and
// none is made while the tag is unset.
func TestAddressOpenMessageBoundToTag(t *testing.T) {
	var id, nk, next, spare Address
	id.ByteValue[0], nk.ByteValue[0], next.ByteValue[0], spare.ByteValue[0] = 1, 2, 3, 4
	SetChainTagForTest(t, [32]byte{0xA1})
	a, err := AddressOpenMessage(id, nk, next, spare)
	if err != nil {
		t.Fatal(err)
	}
	SetChainTagForTest(t, [32]byte{0xB1})
	b, err := AddressOpenMessage(id, nk, next, spare)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a, b) {
		t.Fatal("the address-opening message does not depend on the tag")
	}
	ClearChainTagForTest(t)
	if _, err := AddressOpenMessage(id, nk, next, spare); !errors.Is(err, ErrChainTagUnset) {
		t.Fatalf("address-opening message without a tag: err = %v, want ErrChainTagUnset", err)
	}
}
