package main

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/genesis"
)

// keys prints the fields of a staking entry, and only for a wallet whose
// address is the identity of its two keys: a wallet still on an address of
// one key would put an identity into the config that its keys do not make.
func TestKeysOfPrintsTheIdentityOfTheTwoKeys(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	newOperatorWallet(t, 3, "keys-test-password")
	w := loadOperatorWallet(t, 3, "keys-test-password")
	k, err := keysOf(w)
	if err != nil {
		t.Fatal(err)
	}
	if k.PubKey != hex.EncodeToString(w.Account1.PublicKey.GetBytes()) || k.PubKey2 != hex.EncodeToString(w.Account2.PublicKey.GetBytes()) {
		t.Fatal("keys does not print the wallet's two public keys in hex")
	}
	if id, err := genesis.IdentityFromKeys(k.PubKey, k.PubKey2); err != nil || id.GetHex() != k.Account {
		t.Fatalf("account %s is not the identity of the printed keys (%v)", k.Account, err)
	}

	w.MainAddress = w.Account1.Address
	if _, err := keysOf(w); err == nil || !strings.Contains(err.Error(), "not the identity") {
		t.Fatalf("a wallet whose address is one key's id was accepted: %v", err)
	}
}
