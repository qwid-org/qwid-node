package common

import (
	"bytes"

	"github.com/qwid-org/qwid-node/crypto/blake2b"
)

// identityDomain separates identity addresses from every other hash of the
// chain (stage 2B, KEYS-03).
const identityDomain = "QWID-identity-v1"

// IdentityAddress is the address of the identity whose two keys have the ids
// first (slot 1) and second (slot 2), each the PubKeyToAddress of the key:
//
//	BLAKE2b( LB("QWID-identity-v1") ‖ first ‖ second, digest_size=AddressLength )
//
// The address commits to both keys, so an opening registration - one key and
// its partner's id - can only open the address those two keys make: a forged
// opening naming another partner opens another address (KEYS-03). The order
// matters; the slot flag of a key id does not.
func IdentityAddress(first, second Address) Address {
	h, err := blake2b.New(AddressLength, nil)
	if err != nil {
		// AddressLength is a valid digest size in both compiled profiles.
		panic(err)
	}
	h.Write(BytesToLenAndBytes([]byte(identityDomain)))
	h.Write(first.ByteValue[:])
	h.Write(second.ByteValue[:])
	var a Address
	copy(a.ByteValue[:], h.Sum(nil))
	a.Primary = true
	return a
}

// ProvesIdentity reports whether a key with id keyID and the partner id
// partner make the identity address: IdentityAddress(keyID, partner) or
// IdentityAddress(partner, keyID). The partner must be non-zero and differ
// from the key.
func ProvesIdentity(identity, keyID, partner Address) bool {
	var zero [AddressLength]byte
	if partner.ByteValue == zero || bytes.Equal(partner.ByteValue[:], keyID.ByteValue[:]) {
		return false
	}
	return IdentityAddress(keyID, partner).ByteValue == identity.ByteValue ||
		IdentityAddress(partner, keyID).ByteValue == identity.ByteValue
}
