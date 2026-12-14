package blocks

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/pubkeys"
)

// Protocol 3G-1 (final review I1): a header signed in a slot is verified with
// the operator's key of THAT SLOT'S SCHEME, by name. Two schemes of one
// public-key length may follow each other now (the SPHINCS+ 128s pair,
// Dilithium2 -> ML-DSA-44), so "the operator's newest key of the slot" may be
// a key of the scheme the chain just retired - possibly retired because it
// was broken - and must never stand in for a key of the scheme in force.
func TestHeaderKeyIsOfTheSlotsSchemeByName(t *testing.T) {
	const retired, inForce = "SPHINCS+-SHA2-128s-simple", "SPHINCS+-SHAKE-128s-simple"
	primaryOnlyStageBKey(t) // database and registry
	old := schemeKey(t, retired, true)
	var pk common.PubKey
	if err := pk.Init(retired, true, old.pub, old.addr); err != nil {
		t.Fatal(err)
	}
	if err := StorePubKey(pk); err != nil {
		t.Fatal(err)
	}
	if err := StorePubKeyInPatriciaTrie(pk, retired, common.SigName2()); err != nil {
		t.Fatal(err)
	}
	if got, err := headerKeyAsOf(old.addr, retired, true, 0); err != nil || string(got.GetBytes()) != string(old.pub) {
		t.Fatalf("setup: the operator's %s key is not found by its own name: %v", retired, err)
	}
	got, err := headerKeyAsOf(old.addr, inForce, true, 0)
	if err == nil {
		t.Fatalf("a header under %s would be verified with the operator's %s key (%d bytes)", inForce, retired, len(got.GetBytes()))
	}
	if errors.Is(err, pubkeys.ErrRegistryRead) {
		t.Fatalf("no key of the scheme is an answer, not a registry fault: %v", err)
	}
}
