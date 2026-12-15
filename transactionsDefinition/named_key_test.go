package transactionsDefinition

import (
	"bytes"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
)

func namedKeyData(t *testing.T, scheme string, key []byte) TxData {
	t.Helper()
	id, err := common.KeyID(scheme, key)
	if err != nil {
		t.Fatal(err)
	}
	return TxData{Pubkey: common.PubKey{ByteValue: key, Scheme: scheme, Address: id}}
}

func keyOf(t *testing.T, scheme string, fill byte) []byte {
	t.Helper()
	n, err := oqs.PubKeyLength(scheme)
	if err != nil {
		t.Skipf("liboqs has no %s: %v", scheme, err)
	}
	return bytes.Repeat([]byte{fill}, n)
}

// Protocol 3G-1: an enclosed key travels as LB(scheme name) ‖ key inside the
// transaction's key field, the decoder gives it the id KeyID(name, key), and
// the name is part of what the transaction hash covers.
func TestEnclosedKeyTravelsWithItsSchemeName(t *testing.T) {
	key := keyOf(t, "MAYO-2", 7)
	md := namedKeyData(t, "MAYO-2", key)
	raw, err := md.GetBytes()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, append(common.BytesToLenAndBytes([]byte("MAYO-2")), key[:16]...)) {
		t.Fatal("the encoding does not carry LB(scheme name) before the key")
	}
	got, left, err := TxData{}.GetFromBytes(raw)
	if err != nil || len(left) != 0 {
		t.Fatalf("decode: %v, %d bytes left", err, len(left))
	}
	if got.Pubkey.Scheme != "MAYO-2" || !bytes.Equal(got.Pubkey.GetBytes(), key) || got.Pubkey.Address.ByteValue != md.Pubkey.Address.ByteValue {
		t.Fatalf("decoded key: scheme %q, id %s", got.Pubkey.Scheme, got.Pubkey.Address.GetHex())
	}
	other := md
	other.Pubkey.Scheme = "MAYO-1"
	raw2, err := other.GetBytes()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(raw, raw2) {
		t.Fatal("the scheme name is not in the bytes the transaction hash covers")
	}
}

// Two schemes of one public-key length (the two SPHINCS+ 128s variants, 32
// bytes): the same key bytes are two different keys with two different ids,
// and each is a key only of the slot whose scheme it names.
func TestSameLengthSchemesAreToldApartByName(t *testing.T) {
	const a, b = "SPHINCS+-SHA2-128s-simple", "SPHINCS+-SHAKE-128s-simple"
	key := keyOf(t, a, 9)
	if n, err := oqs.PubKeyLength(b); err != nil || n != len(key) {
		t.Skipf("%s: %v", b, err)
	}
	ida, _ := common.KeyID(a, key)
	idb, _ := common.KeyID(b, key)
	if ida.ByteValue == idb.ByteValue {
		t.Fatal("one id for one key under two schemes")
	}
	pa, err := common.NamedKeyInSlots(a, key, a, b)
	if err != nil || !pa.Primary || pa.Address.ByteValue != ida.ByteValue {
		t.Fatalf("the key named %s is not the primary key of (%s, %s): %v", a, a, b, err)
	}
	pb, err := common.NamedKeyInSlots(b, key, a, b)
	if err != nil || pb.Primary || pb.Address.ByteValue != idb.ByteValue {
		t.Fatalf("the key named %s is not the secondary key of (%s, %s): %v", b, a, b, err)
	}
	if _, err := common.NamedKeyInSlots(a, key, "Falcon-padded-512", b); err == nil {
		t.Fatal("a key naming a scheme in neither slot was placed in a slot")
	}
}

// What a relay can send in the key field and must not get past the decoder
// or the slot rule.
func TestMalformedNamedKeyIsRefused(t *testing.T) {
	key := keyOf(t, "MAYO-2", 3)
	lb := common.BytesToLenAndBytes
	var zero common.Address
	field := func(wire []byte) []byte {
		// A TxData with only the key field set, as GetBytes lays it out.
		bl := lb(nil)
		bl = append(bl, lb(zero.GetBytesWithPrimary())...)
		bl = append(bl, lb(wire)...)
		bl = append(bl, lb(common.GetByteInt64(0))...)
		bl = append(bl, lb(common.GetByteInt64(0))...)
		bl = append(bl, lb(make([]byte, common.AddressLength))...)
		bl = append(bl, lb(common.GetByteInt64(0))...)
		bl = append(bl, lb([]byte{0})...)
		b := zero.GetBytesWithPrimary()
		b = append(b, common.GetByteInt64(0)...)
		return append(b, lb(bl)...)
	}
	for name, wire := range map[string][]byte{
		"a bare key, no name (the encoding before 3G-1)": key,
		"an empty name":                append(lb(nil), key...),
		"a name longer than 32 bytes":  append(lb([]byte(strings.Repeat("S", 33))), key...),
		"a name with a control byte":   append(lb([]byte("MAYO-2\x00")), key...),
		"a name and no key":            lb([]byte("MAYO-2")),
		"a name length past the field": {0, 0, 0, 200, 'M', 'A'},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("panic: %v", r)
				}
			}()
			if md, _, err := (TxData{}).GetFromBytes(field(wire)); err == nil {
				t.Fatalf("decoded as a %q key of %d bytes", md.Pubkey.Scheme, len(md.Pubkey.GetBytes()))
			}
		})
	}
	// Well-formed on the wire, wrong for the slots: refused by the slot rule.
	for name, c := range map[string]struct {
		scheme string
		key    []byte
	}{
		"a key one byte short of its scheme": {"MAYO-2", key[1:]},
		"a scheme liboqs does not know":      {"NO-SUCH-SCHEME", key},
		"a scheme in neither slot":           {"MAYO-1", keyOf(t, "MAYO-1", 3)},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := common.NamedKeyInSlots(c.scheme, c.key, "Falcon-padded-512", "MAYO-2"); err == nil {
				t.Fatal("placed in a slot")
			}
		})
	}
}

// A key without a scheme name cannot be encoded: no sender builds the old form.
func TestKeyWithoutASchemeIsNotEncoded(t *testing.T) {
	md := TxData{Pubkey: common.PubKey{ByteValue: keyOf(t, "MAYO-2", 1)}}
	if _, err := md.GetBytes(); err == nil {
		t.Fatal("a key naming no scheme was encoded")
	}
}
