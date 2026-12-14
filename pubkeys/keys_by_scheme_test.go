package pubkeys

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// TestKeysOfOneLengthAreToldApartByScheme: an identity holds two keys of the
// same length under two scheme names (as SPHINCS+ SHA2 and SHAKE of one level
// are). Every by-scheme reader returns only the named scheme's key.
func TestKeysOfOneLengthAreToldApartByScheme(t *testing.T) {
	fx := newRegistryFixture(t)
	const a, b = "SPHINCS+-SHA2-128s-simple", "SPHINCS+-SHAKE-128s-simple"
	id := fxAddress(0x77)
	mk := func(scheme string, fill byte, primary bool) common.PubKey {
		kb := bytes.Repeat([]byte{fill}, 32)
		kid, err := common.KeyID(scheme, kb)
		if err != nil {
			t.Fatal(err)
		}
		kid.Primary = primary
		pk := common.PubKey{ByteValue: kb, Scheme: scheme, Address: kid, MainAddress: id, Primary: primary}
		fxStoreKey(t, pk)
		if err := StoreRegistration(kid, 10, NotVoidable); err != nil {
			t.Fatal(err)
		}
		return pk
	}
	ka, kb := mk(a, 0x01, true), mk(b, 0x02, false)
	_ = fx
	if pk, err := LoadPubKeyOfSchemeAsOf(id, a, 20); err != nil || !bytes.Equal(pk.GetBytes(), ka.GetBytes()) {
		t.Fatalf("the %s key: %v", a, err)
	}
	if pk, err := LoadPubKeyOfSchemeAsOf(id, b, 20); err != nil || !bytes.Equal(pk.GetBytes(), kb.GetBytes()) {
		t.Fatalf("the %s key: %v", b, err)
	}
	if _, err := LoadPubKeyOfSchemeAsOf(id, "MAYO-2", 20); !errors.Is(err, ErrKeyNotFound) || errors.Is(err, ErrRegistryRead) {
		t.Fatalf("a scheme the identity has no key of: %v", err)
	}
	if ks, err := SecondFactorKeysAsOf(id, b, 20); err != nil || len(ks) != 1 || !bytes.Equal(ks[0].GetBytes(), kb.GetBytes()) {
		t.Fatalf("second-factor keys of %s: %d, %v", b, len(ks), err)
	}
	if ok, err := HasKeySurvivingBreakAt(id, a, 20, 21, Slot2); err != nil || !ok {
		t.Fatalf("a %s key surviving a slot-2 break: %v, %v", a, ok, err)
	}
	if ok, err := HasKeySurvivingBreakAt(id, "ML-DSA-44", 20, 21, Slot2); err != nil || ok {
		t.Fatalf("a key of a scheme it has none of: %v, %v", ok, err)
	}
}

// TestKeyRecordWithoutSchemeIsAReadFault: a record that names no scheme is
// damage (ErrRegistryRead), never "a key of no scheme".
func TestKeyRecordWithoutSchemeIsAReadFault(t *testing.T) {
	newRegistryFixture(t)
	kb := bytes.Repeat([]byte{9}, 32)
	kid, _ := common.KeyID("MAYO-2", kb)
	rec, _ := json.Marshal(common.PubKey{ByteValue: kb, Address: kid, MainAddress: fxAddress(0x55)})
	if err := database.MainDB.Put(append(append([]byte{}, common.PubKeyMarshalDBPrefix[:]...), kid.GetBytes()...), rec); err != nil {
		t.Fatal(err)
	}
	InvalidatePubKeyCache(kid.GetBytes())
	if _, err := LoadPubKey(kid.GetBytes()); !errors.Is(err, ErrRegistryRead) {
		t.Fatalf("LoadPubKey of a nameless record: %v", err)
	}
}
