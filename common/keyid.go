package common

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/crypto/blake2b"
	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// KeyIDDomain separates key ids from every other hash of the chain. A key id
// commits to the key's signature scheme by NAME (protocol 3G-1): the same
// bytes under two schemes are two keys, and no rule has to tell a key's
// scheme from its length.
const KeyIDDomain = "QWID-key-v2"

// validSchemeName reports whether name can be a scheme name on the wire: 1 to
// oqs.SchemeNameFieldBytes() bytes of printable ASCII without a space (every
// liboqs name is). It does not say the scheme exists.
func validSchemeName(name string) bool {
	if len(name) == 0 || len(name) > oqs.SchemeNameFieldBytes() {
		return false
	}
	for i := 0; i < len(name); i++ {
		if name[i] <= 0x20 || name[i] >= 0x7f {
			return false
		}
	}
	return true
}

// KeyID is the id of the public key `key` of the signature scheme `scheme`:
//
//	H160( LB("QWID-key-v2") ‖ LB(scheme) ‖ key )
//
// The slot a key sits in is not part of its id.
func KeyID(scheme string, key []byte) (Address, error) {
	if !validSchemeName(scheme) {
		return Address{}, fmt.Errorf("key id: %q is no scheme name", scheme)
	}
	if len(key) == 0 {
		return Address{}, errors.New("key id: empty key")
	}
	h, err := blake2b.New160(nil)
	if err != nil {
		return Address{}, err
	}
	h.Write(BytesToLenAndBytes([]byte(KeyIDDomain)))
	h.Write(BytesToLenAndBytes([]byte(scheme)))
	h.Write(key)
	var a Address
	copy(a.ByteValue[:], h.Sum(nil))
	a.Primary = true
	return a, nil
}

// EncodeNamedKey is how a public key travels in a transaction: LB(scheme) ‖ key.
func EncodeNamedKey(scheme string, key []byte) []byte {
	return append(BytesToLenAndBytes([]byte(scheme)), key...)
}

// DecodeNamedKey reads EncodeNamedKey's bytes. It refuses a buffer that ends
// inside the name, a name that is no scheme name (empty, longer than the
// header's field, not printable ASCII) and an empty key. It does not judge
// whether the scheme is in force or the key has its length: NamedKeyInSlots
// does, against a parent's configuration.
func DecodeNamedKey(b []byte) (scheme string, key []byte, err error) {
	if len(b) < 4 {
		return "", nil, errors.New("named key: shorter than its length prefix")
	}
	n := binary.BigEndian.Uint32(b[:4])
	if n == 0 || n > uint32(oqs.SchemeNameFieldBytes()) || uint64(n) > uint64(len(b)-4) {
		return "", nil, fmt.Errorf("named key: a scheme name of %d bytes", n)
	}
	scheme = string(b[4 : 4+n])
	if !validSchemeName(scheme) {
		return "", nil, fmt.Errorf("named key: %q is no scheme name", scheme)
	}
	key = b[4+n:]
	if len(key) == 0 {
		return "", nil, errors.New("named key: no key after the scheme name")
	}
	return scheme, key, nil
}

// SlotOfScheme is the slot that carries the scheme `name` in the
// configuration whose slots carry sigName (primary) and sigName2: ok=false
// when neither does. The two slots never carry one name.
func SlotOfScheme(name, sigName, sigName2 string) (primary bool, ok bool) {
	switch {
	case name == "":
		return false, false
	case name == sigName:
		return true, true
	case name == sigName2:
		return false, true
	}
	return false, false
}

// NamedKeyInSlots is the key `key` of scheme `scheme` with its slot and id as
// the configuration sigName/sigName2 assigns them: the name must be one of
// the two and the key exactly that scheme's public-key length. Every
// consensus path takes an enclosed key's slot from here with the PARENT's
// names - never from this process's configuration, never from a length.
func NamedKeyInSlots(scheme string, key []byte, sigName, sigName2 string) (PubKey, error) {
	primary, ok := SlotOfScheme(scheme, sigName, sigName2)
	if !ok {
		return PubKey{}, fmt.Errorf("a key of scheme %q is no key of %s or %s", scheme, sigName, sigName2)
	}
	want, err := oqs.PubKeyLength(scheme)
	if err != nil {
		return PubKey{}, fmt.Errorf("scheme %q: %w", scheme, err)
	}
	if len(key) != want {
		return PubKey{}, fmt.Errorf("a %d-byte key is no %s key (%d bytes)", len(key), scheme, want)
	}
	id, err := KeyID(scheme, key)
	if err != nil {
		return PubKey{}, err
	}
	id.Primary = primary
	return PubKey{ByteValue: key, Scheme: scheme, Primary: primary, Address: id}, nil
}
