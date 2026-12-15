package pubkeys

import (
	"bytes"
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Audit 2026-12-15 (consensus): an operator's two keys were recognised by
// slot alone. After the spare is replaced B -> C the old B key still sits in
// the registry as a secondary key, and it satisfied "has a spare key" for an
// operator that cannot sign under C. The readers take the scheme each slot
// runs as of the judged block.
func TestOperatorKeysAreOfTheSlotsSchemes(t *testing.T) {
	newRegistryFixture(t)
	const prim, spareB, spareC = "SCH-PRIMARY", "SPHINCS+-SHA2-128s-simple", "SPHINCS+-SHAKE-128s-simple"
	id := fxAddress(0x78)
	mk := func(scheme string, fill byte, primary bool, n int, at int64) common.PubKey {
		kb := bytes.Repeat([]byte{fill}, n)
		kid, err := common.KeyID(scheme, kb)
		if err != nil {
			t.Fatal(err)
		}
		kid.Primary = primary
		pk := common.PubKey{ByteValue: kb, Scheme: scheme, Address: kid, MainAddress: id, Primary: primary}
		fxStoreKey(t, pk)
		if err := StoreRegistration(kid, at, NotVoidable); err != nil {
			t.Fatal(err)
		}
		return pk
	}
	kp := mk(prim, 0x01, true, fxPrimLen, 10)
	kb := mk(spareB, 0x02, false, 32, 10)

	// While B is the spare (a block before the replacement) the B key counts
	// and is the key the reader gives.
	if ok, err := HasOperatorKeysAsOf(id, prim, spareB, 20); err != nil || !ok {
		t.Fatalf("under the spare B: %v, %v", ok, err)
	}
	if pk, err := LoadPubKeyWithPrimaryAsOf(id, false, spareB, 20); err != nil || !bytes.Equal(pk.GetBytes(), kb.GetBytes()) {
		t.Fatalf("the spare key under B: %v", err)
	}
	// The spare replaced by C: the B key is still listed as a secondary key
	// and does not count.
	if ok, err := HasOperatorKeysAsOf(id, prim, spareC, 40); err != nil || ok {
		t.Fatalf("under the spare C with only a B key: %v, %v", ok, err)
	}
	if _, err := LoadPubKeyWithPrimaryAsOf(id, false, spareC, 40); !errors.Is(err, ErrKeyNotFound) || errors.Is(err, ErrRegistryRead) {
		t.Fatalf("the spare key under C with only a B key: %v", err)
	}
	// A C key registered in the spare slot at 50 counts from then on...
	kc := mk(spareC, 0x03, false, 32, 50)
	if ok, err := HasOperatorKeysAsOf(id, prim, spareC, 49); err != nil || ok {
		t.Fatalf("under C before the C key was registered: %v, %v", ok, err)
	}
	if ok, err := HasOperatorKeysAsOf(id, prim, spareC, 50); err != nil || !ok {
		t.Fatalf("under C with the C key: %v, %v", ok, err)
	}
	if pk, err := LoadPubKeyWithPrimaryAsOf(id, false, spareC, 60); err != nil || !bytes.Equal(pk.GetBytes(), kc.GetBytes()) {
		t.Fatalf("the spare key under C: %v", err)
	}
	// ...and an earlier block, judged under B, still finds the B key.
	if pk, err := LoadPubKeyWithPrimaryAsOf(id, false, spareB, 60); err != nil || !bytes.Equal(pk.GetBytes(), kb.GetBytes()) {
		t.Fatalf("the spare key of an earlier block under B: %v", err)
	}
	// The slot counts too: a key of the primary's scheme is no spare key.
	if _, err := LoadPubKeyWithPrimaryAsOf(id, false, prim, 60); !errors.Is(err, ErrKeyNotFound) {
		t.Fatalf("a primary-slot key read as a spare key: %v", err)
	}
	if pk, err := LoadPubKeyWithPrimaryAsOf(id, true, prim, 60); err != nil || !bytes.Equal(pk.GetBytes(), kp.GetBytes()) {
		t.Fatalf("the primary key: %v", err)
	}
	if ok, err := HasOperatorKeysAsOf(id, spareC, prim, 60); err != nil || ok {
		t.Fatalf("keys in the wrong slots counted: %v, %v", ok, err)
	}
}
