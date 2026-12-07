package transactionsDefinition

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func addr(t *testing.T, first byte) common.Address {
	t.Helper()
	b := make([]byte, common.AddressLength)
	for i := range b {
		b[i] = first + byte(i)
	}
	a := common.Address{}
	if err := a.Init(b); err != nil {
		t.Fatalf("could not build an address: %v", err)
	}
	return a
}

// The rule that decides whether a key with no on-chain history may open an
// account (stage 2B): the address commits to the pair of keys, so the key and
// the partner its opening names must make it. Registration is not a
// prerequisite for holding a balance, so an unregistered address can be
// funded; binding a key to it hands its holder the power to sign as it.
func TestOpeningRequiresTheKeyAndItsPartnerToMakeTheIdentity(t *testing.T) {
	key, partner := addr(t, 0x10), addr(t, 0x40)
	victim := common.IdentityAddress(key, partner)
	saved := keyBoundElsewhere
	keyBoundElsewhere = func(_, _ common.Address, _ int64) (bool, error) { return false, nil }
	t.Cleanup(func() { keyBoundElsewhere = saved })
	opening := func(p common.Address) *Transaction {
		tx := &Transaction{}
		tx.TxData.Recipient, tx.TxData.OptData = CommitmentRegistration(p, nil)
		return tx
	}

	// A forger's own spare named as the partner opens another address.
	if opening(addr(t, 0x90)).openingRefusal(victim, key, true, true, false, 0) == nil {
		t.Fatal("a key with a partner the address does not commit to opened it")
	}
	// The key the address once was the hash of no longer opens it.
	if opening(partner).openingRefusal(key, key, true, true, false, 0) == nil {
		t.Fatal("an address equal to the key's id was opened")
	}
	if err := opening(partner).openingRefusal(victim, key, true, true, false, 0); err != nil {
		t.Fatalf("the key with its address partner was refused: %v", err)
	}
	if err := opening(key).openingRefusal(victim, partner, false, false, false, 0); err != nil {
		t.Fatalf("the partner key with the first key as its partner was refused: %v", err)
	}
	if opening(partner).openingRefusal(victim, key, false, true, false, 0) == nil {
		t.Fatal("an opening signed in another slot than its key was accepted")
	}
	// A paused scheme's key carries the partner only (fix round 1).
	withC := &Transaction{}
	withC.TxData.Recipient, withC.TxData.OptData = CommitmentRegistration(partner, bytes.Repeat([]byte{0x70}, common.AddressLength))
	if withC.openingRefusal(victim, key, true, true, true, 0) == nil {
		t.Fatal("an opening by a paused scheme's key carried a recovery commitment")
	}
	if err := withC.openingRefusal(victim, key, true, true, false, 0); err != nil {
		t.Fatalf("an opening by a live key with C was refused: %v", err)
	}
	if err := opening(partner).openingRefusal(victim, key, true, true, true, 0); err != nil {
		t.Fatalf("an opening by a paused scheme's key with the partner only was refused: %v", err)
	}
	// A key bound to another identity never opens.
	keyBoundElsewhere = func(_, _ common.Address, _ int64) (bool, error) { return true, nil }
	if opening(partner).openingRefusal(victim, key, true, true, false, 0) == nil {
		t.Fatal("an opening took a key bound to another identity")
	}
}

// Separate from who may register the key: which identity the key claims.
// ProcessBlockPubKey stores that claim verbatim, so it needs checking on every
// path, not only on the bootstrap one.
func TestKeyMustNameItsSender(t *testing.T) {
	sender := addr(t, 0x10)
	other := addr(t, 0x40)

	if keyNamesSender(other, sender) {
		t.Fatal("a key naming a different identity than its sender was accepted")
	}
	if !keyNamesSender(sender, sender) {
		t.Fatal("a key naming its own sender was refused")
	}
	// An unset claim must not pass either: zero is not the sender.
	if keyNamesSender(common.Address{}, sender) {
		t.Fatal("a key with no stated identity was accepted")
	}
}
