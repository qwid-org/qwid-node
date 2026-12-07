package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/wallet"
)

// Stage 3E section 6, fix round 2 (I3): the website stays up after a
// known-answer refusal. Its paying wallet is loaded under the schemes stored
// in its own file - never under empty names, which took the scheme-change
// branch and stopped the process with "the network switched primary
// signature scheme to \"\"" - and its schemes, keys and identity stay.
func TestWebsiteStartupSchemesAfterKnownAnswerRefusal(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const num = 3
	w := wallet.EmptyWallet(num, common.SigName(), common.SigName2())
	w.SetPassword("website-kat-password")
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(w.HomePath, "wallet"+strconv.Itoa(num)+".json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	// The node named its schemes and they passed: those.
	s1, s2, err := nodeWalletSchemes(common.SigName(), common.SigName2(), num)
	if err != nil || s1 != common.SigName() || s2 != common.SigName2() {
		t.Fatalf("node's schemes: %q %q %v", s1, s2, err)
	}

	// The node named a scheme this liboqs fails: refusal, nothing installed.
	oqs.ResetKnownAnswersForTest()
	t.Cleanup(oqs.ResetKnownAnswersForTest)
	t.Cleanup(oqs.FailKnownAnswerForTest("ML-DSA-44"))
	if err := oqs.EnsureSchemesInForce(common.SigName(), "ML-DSA-44"); err == nil {
		t.Fatal("setup: the failing vector passed")
	}
	s1, s2, err = nodeWalletSchemes("", "", num)
	if err != nil {
		t.Fatalf("the website would stop: %v", err)
	}
	if s1 != common.SigName() || s2 != common.SigName2() {
		t.Fatalf("not the wallet file's own schemes: %q %q", s1, s2)
	}
	loaded, err := wallet.LoadJSON(num, "website-kat-password", s1, s2)
	if err != nil {
		t.Fatalf("the paying wallet does not load in the refusing state: %v", err)
	}
	if loaded.MainAddress != w.MainAddress {
		t.Fatal("the paying wallet changed identity")
	}
	// Every load re-encrypts the file under a fresh nonce (StoreJSON); what
	// must not move is what it holds: schemes, keys, identity - and no
	// pre-* copy, which only a scheme change or migration makes.
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var b, a wallet.Wallet
	if json.Unmarshal(before, &b) != nil || json.Unmarshal(after, &a) != nil {
		t.Fatal("wallet file does not decode")
	}
	if a.SigName != b.SigName || a.SigName2 != b.SigName2 || a.MainAddress != b.MainAddress ||
		!bytes.Equal(a.Account1.PublicKey.GetBytes(), b.Account1.PublicKey.GetBytes()) ||
		!bytes.Equal(a.Account2.PublicKey.GetBytes(), b.Account2.PublicKey.GetBytes()) {
		t.Fatal("the wallet file changed its schemes, keys or identity in the refusing state")
	}
	if copies, _ := filepath.Glob(path + ".pre-*"); len(copies) != 0 {
		t.Fatalf("a scheme-change or migration copy was made: %v", copies)
	}
	if oqs.KnownAnswerRefusal() == nil {
		t.Fatal("the refusal was lifted")
	}
}
