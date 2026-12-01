package handlers

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

func newOpeningTestWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("opening-test-password")
	acc, err := wallet.GenerateNewAccount(w, common.SigName())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account1 = acc
	acc2, err := wallet.GenerateNewAccount(w, common.SigName2())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account2 = acc2
	w.SetMainAddressFromLiveScheme(false)
	return &w
}

// A website wallet with nothing on the chain must open its account with ONE
// key registration to the commitment address, carrying the key its address
// comes from and the spare key's address - otherwise the spare rule refuses
// every other transaction it sends (token deploy, transfer, stake, DEX).
func TestOpeningRegistrationForFreshWallet(t *testing.T) {
	wl := newOpeningTestWallet(t)
	txd, signPrimary, err := openingRegistrationData(wl, wallet.RegisteredKeys{}, false, false)
	if err != nil {
		t.Fatalf("openingRegistrationData: %v", err)
	}
	if !signPrimary {
		t.Fatal("the first key signs for itself: expected the primary slot")
	}
	if !bytes.Equal(txd.Recipient.GetBytes(), common.RecoveryCommitAddress.GetBytes()) {
		t.Fatalf("recipient = %s, want the commitment address", txd.Recipient.GetHex())
	}
	if txd.Amount != 0 || txd.LockedAmount != 0 {
		t.Fatalf("opening registration moves no coins, got amount=%d locked=%d", txd.Amount, txd.LockedAmount)
	}
	if !bytes.Equal(txd.Pubkey.GetBytes(), wl.Account1.PublicKey.GetBytes()) {
		t.Fatal("must carry the key the address derives from (Account1)")
	}
	if len(txd.OptData) < common.AddressLength ||
		!bytes.Equal(txd.OptData[:common.AddressLength], wl.Account2.Address.GetBytes()) {
		t.Fatal("OptData must start with the spare key's address (Account2)")
	}
	tx := transactionsDefinition.Transaction{TxData: txd,
		TxParam: transactionsDefinition.TxParam{Sender: wl.MainAddress}}
	if !tx.IsKeyRegistration() {
		t.Fatal("the opening transaction must be a key registration")
	}
}

// An identity that already has spare cover needs nothing.
func TestAccountNeedsOpening(t *testing.T) {
	var spare common.Address
	spare.ByteValue[0] = 1
	cases := []struct {
		name string
		keys wallet.RegisteredKeys
		want bool
	}{
		{"fresh", wallet.RegisteredKeys{}, true},
		{"primary only", wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true}, true},
		{"spare committed", wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true, SpareCommit: spare}, false},
		{"spare pending", wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true, SparePending: spare}, false},
		{"both keys", wallet.RegisteredKeys{HasPrimary: true, HasSecondary: true, AnyPrimary: true, AnySecondary: true}, false},
	}
	for _, c := range cases {
		if got := accountNeedsOpening(c.keys); got != c.want {
			t.Errorf("%s: accountNeedsOpening = %v, want %v", c.name, got, c.want)
		}
	}
}

// An identity whose primary key is registered but which never committed to a
// spare re-sends that registered key to the commitment address, signed by it.
func TestOpeningRegistrationWithRegisteredPrimary(t *testing.T) {
	wl := newOpeningTestWallet(t)
	keys := wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true}
	txd, signPrimary, err := openingRegistrationData(wl, keys, false, false)
	if err != nil {
		t.Fatalf("openingRegistrationData: %v", err)
	}
	if !signPrimary || !bytes.Equal(txd.Pubkey.GetBytes(), wl.Account1.PublicKey.GetBytes()) {
		t.Fatal("must carry and be signed by the registered primary key")
	}
	if !bytes.Equal(txd.Recipient.GetBytes(), common.RecoveryCommitAddress.GetBytes()) {
		t.Fatal("must go to the commitment address")
	}
}

// A paused scheme may not set commitments: no opening can be signed then.
func TestOpeningRegistrationRefusedWhenSigningSchemePaused(t *testing.T) {
	wl := newOpeningTestWallet(t)
	if _, _, err := openingRegistrationData(wl, wallet.RegisteredKeys{}, true, false); err == nil {
		t.Fatal("expected an error when the key that must sign belongs to a paused scheme")
	}
}
