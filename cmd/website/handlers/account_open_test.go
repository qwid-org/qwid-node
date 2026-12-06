package handlers

import (
	"bytes"
	"errors"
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
	w.SetIdentityFromAccounts()
	return &w
}

// A website wallet with nothing on the chain must open its account with ONE
// key registration to the commitment address, carrying one of the two keys
// its address commits to and the other key's address as the spare -
// otherwise the spare rule refuses every other transaction it sends (token
// deploy, transfer, stake, DEX).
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
		t.Fatal("must carry the live slot's key (Account1)")
	}
	var partner common.Address
	_ = partner.Init(txd.OptData[:common.AddressLength])
	if !common.ProvesIdentity(wl.MainAddress, txd.Pubkey.Address, partner) {
		t.Fatal("the key and the partner do not make the wallet's address")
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
	keys := wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true,
		Keys: []wallet.RegisteredKey{{Address: wl.Account1.Address.ByteValue, Primary: true}}}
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

// While the primary is paused a fresh account opens with its second key
// (stage 2B: the opening's authority is the address, either key opens). A
// commitment change by a registered key of the paused scheme is refused: a
// paused scheme may not set commitments.
func TestOpeningRegistrationWhenPrimaryPaused(t *testing.T) {
	wl := newOpeningTestWallet(t)
	txd, signPrimary, err := openingRegistrationData(wl, wallet.RegisteredKeys{}, true, false)
	if err != nil {
		t.Fatalf("a fresh account could not open while the primary is paused: %v", err)
	}
	if signPrimary || !bytes.Equal(txd.Pubkey.GetBytes(), wl.Account2.PublicKey.GetBytes()) ||
		!bytes.Equal(txd.OptData[:common.AddressLength], wl.Account1.Address.GetBytes()) {
		t.Fatal("must carry and be signed by the second key, naming the first as its partner")
	}
	keys := wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true,
		Keys: []wallet.RegisteredKey{{Address: wl.Account1.Address.ByteValue, Primary: true}}}
	if _, _, err := openingRegistrationData(wl, keys, true, false); err == nil {
		t.Fatal("expected an error when the registered key belongs to a paused scheme")
	}
}

// Stage 2A (GENESIS-02): a wallet with a recovery phrase whose recovery
// commitment cannot be derived - the ChainTag not known yet - must not open
// its account at all. Opened without C_0, it would stay without recovery for
// good. Only a phrase-less wallet opens without one.
func TestOpeningNotBuiltWhenRecoveryDerivationFails(t *testing.T) {
	wl := newOpeningTestWallet(t)
	phrase, err := wallet.NewMnemonic24()
	if err != nil {
		t.Fatal(err)
	}
	if err := wl.SetMnemonic(phrase); err != nil {
		t.Fatal(err)
	}
	common.ClearChainTagForTest(t)
	txd, _, err := openingRegistrationData(wl, wallet.RegisteredKeys{}, false, false)
	if !errors.Is(err, common.ErrChainTagUnset) {
		t.Fatalf("opening built without the tag: err %v, recipient %s", err, txd.Recipient.GetHex())
	}
	if len(txd.OptData) != 0 || txd.Pubkey.GetBytes() != nil {
		t.Fatal("transaction data returned together with the error")
	}

	// The website's own (phrase-less) wallets still open, without C_0.
	nophrase := newOpeningTestWallet(t)
	txd, _, err = openingRegistrationData(nophrase, wallet.RegisteredKeys{}, false, false)
	if err != nil || len(txd.OptData) != common.AddressLength {
		t.Fatalf("phrase-less opening: err %v, OptData %d bytes", err, len(txd.OptData))
	}
}

// Restored (fix round 1): an identity with any commitment - in force or
// pending, spare or recovery - gets no opening from the website.
func TestOpeningRegistrationRefusedWithAnyCommitment(t *testing.T) {
	wl := newOpeningTestWallet(t)
	var c common.Address
	c.ByteValue[0] = 5
	for name, keys := range map[string]wallet.RegisteredKeys{
		"recovery in force": {RecoveryCommit: c},
		"recovery pending":  {RecoveryPending: c},
		"spare in force":    {SpareCommit: c},
		"spare pending":     {SparePending: c},
	} {
		if txd, _, err := openingRegistrationData(wl, keys, false, true); err == nil {
			t.Errorf("%s: an opening was built (OptData %x)", name, txd.OptData)
		}
	}
}

// Fix round 1: an opening by a paused slot's key carries P only.
func TestOpeningRegistrationByPausedKeyCarriesOnlyTheSpare(t *testing.T) {
	wl := newOpeningTestWallet(t)
	phrase, err := wallet.NewMnemonic24()
	if err != nil {
		t.Fatal(err)
	}
	if err := wl.SetMnemonic(phrase); err != nil {
		t.Fatal(err)
	}
	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57})
	txd, _, err := openingRegistrationData(wl, wallet.RegisteredKeys{}, false, true)
	if err != nil || len(txd.OptData) != 2*common.AddressLength {
		t.Fatalf("live primary: OptData %d bytes err %v", len(txd.OptData), err)
	}
	// both paused: the secondary key (tried first when the primary is paused) carries P only
	txd, signPrimary, err := openingRegistrationData(wl, wallet.RegisteredKeys{}, true, true)
	if err != nil || signPrimary || len(txd.OptData) != common.AddressLength {
		t.Fatalf("paused key: primary %v OptData %d bytes err %v", signPrimary, len(txd.OptData), err)
	}
}
