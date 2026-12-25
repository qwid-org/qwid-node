//go:build !windows

package core_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/mobile/core"
	"github.com/qwid-org/qwid-node/wallet"
)

// Valid 24-word phrases (BIP39 test vectors).
var phrases = []string{
	"abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon art",
	"legal winner thank year wave sausage worth useful legal winner thank year wave sausage worth useful legal winner thank year wave sausage worth title",
	"letter advice cage absurd amount doctor acoustic avoid letter advice cage absurd amount doctor acoustic avoid letter advice cage absurd amount doctor acoustic bless",
}

func testNet(t *testing.T, primaryPaused bool) *core.Network {
	t.Helper()
	n, err := core.NewNetwork(testTag[:], int64(common.GetChainID()), common.SigName(), common.SigName2(), primaryPaused, 100000)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// nodeWallet is the node's wallet restored from a phrase, as
// cmd/generateNewWallet's restore builds it.
func nodeWallet(t *testing.T, phrase string) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("mobile-parity-test-password")
	if err := w.SetMnemonic([]byte(phrase)); err != nil {
		t.Fatal(err)
	}
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatal(err)
	}
	return &w
}

func TestPhraseParity(t *testing.T) {
	for _, p := range phrases {
		want, err := wallet.SeedFromMnemonic([]byte(p))
		if err != nil {
			t.Fatal(err)
		}
		got, err := core.SeedFromPhrase([]byte(p))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal("seed differs", err)
		}
		for _, c := range []struct {
			name    string
			primary bool
		}{{common.SigName(), true}, {common.SigName2(), false}, {common.SigName(), false}, {"ML-DSA-65", true}} {
			if !bytes.Equal(core.KeySeed(got, c.name, c.primary), wallet.DeriveKeySeed(want, c.name, c.primary)) {
				t.Fatalf("key seed differs for %s primary=%v", c.name, c.primary)
			}
		}
	}
}

func TestPhraseAsTyped(t *testing.T) {
	want, err := core.SeedFromPhrase([]byte(phrases[1]))
	if err != nil {
		t.Fatal(err)
	}
	words := strings.Fields(phrases[1])
	for name, typed := range map[string]string{
		"upper":    strings.ToUpper(phrases[1]),
		"title":    strings.Title(phrases[1]),
		"spaces":   "  " + strings.Join(words, "   ") + " ",
		"newlines": strings.Join(words, "\n"),
		"tabs":     strings.Join(words, "\t") + "\r\n",
	} {
		got, err := core.SeedFromPhrase([]byte(typed))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPhraseRefusals(t *testing.T) {
	words := strings.Fields(phrases[1])
	swapped := append([]string{}, words...)
	swapped[23] = "zoo" // a list word, wrong checksum
	unknown := append([]string{}, words...)
	unknown[5] = "qwidword"
	for name, c := range map[string]struct {
		phrase string
		code   core.Code
	}{
		"23 words": {strings.Join(words[:23], " "), core.CodePhraseWordCount},
		"25 words": {phrases[1] + " title", core.CodePhraseWordCount},
		"empty":    {"", core.CodePhraseWordCount},
		"12 words": {"abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about", core.CodePhraseWordCount},
		"unknown":  {strings.Join(unknown, " "), core.CodePhraseUnknownWord},
		"checksum": {strings.Join(swapped, " "), core.CodePhraseChecksum},
	} {
		_, err := core.SeedFromPhrase([]byte(c.phrase))
		if codeOf(err) != c.code {
			t.Errorf("%s: %v, want code %s", name, err, c.code)
			continue
		}
		for _, w := range strings.Fields(c.phrase) {
			if strings.Contains(err.Error(), w) {
				t.Errorf("%s: the error names the phrase word %q", name, w)
			}
		}
		if _, werr := wallet.SeedFromMnemonic([]byte(c.phrase)); werr == nil {
			t.Errorf("%s: the node accepts it", name)
		}
	}
}

func TestWalletParity(t *testing.T) {
	common.SetChainTagForTest(t, testTag)
	for _, p := range phrases[:2] {
		nw := nodeWallet(t, p)
		w, err := core.OpenWallet(testNet(t, false), []byte(p))
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		p1, p2 := w.PublicKeys()
		if !bytes.Equal(p1, nw.Account1.PublicKey.GetBytes()) || !bytes.Equal(p2, nw.Account2.PublicKey.GetBytes()) {
			t.Fatal("public keys differ from the node wallet's")
		}
		k1, k2 := w.KeyIDs()
		if k1 != nw.Account1.Address.ByteValue || k2 != nw.Account2.Address.ByteValue {
			t.Fatal("key ids differ")
		}
		if w.Address() != nw.MainAddress.ByteValue {
			t.Fatalf("address %x, the node wallet's %x", w.Address(), nw.MainAddress.ByteValue)
		}
		s, err := nw.RecoverySecret(0)
		if err != nil {
			t.Fatal(err)
		}
		want, err := common.RecoveryCommitment(s)
		if err != nil {
			t.Fatal(err)
		}
		got, err := w.RecoveryCommitment()
		if err != nil || got != want.ByteValue {
			t.Fatalf("recovery commitment %x, the node's %x (%v)", got, want.ByteValue, err)
		}
	}
}

func TestRecoveryCommitmentIsPerNetwork(t *testing.T) {
	other := testTag
	other[0] ^= 1
	n2, err := core.NewNetwork(other[:], 23, common.SigName(), common.SigName2(), false, 0)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := core.OpenWallet(testNet(t, false), []byte(phrases[0]))
	b, _ := core.OpenWallet(n2, []byte(phrases[0]))
	defer a.Close()
	defer b.Close()
	ca, _ := a.RecoveryCommitment()
	cb, _ := b.RecoveryCommitment()
	if ca == cb || a.Address() != b.Address() {
		t.Fatal("the address is the keys', the commitment the network's")
	}
}

func TestNewPhraseRoundTrips(t *testing.T) {
	a, err := core.NewPhrase()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := core.NewPhrase()
	if len(strings.Fields(string(a))) != 24 || bytes.Equal(a, b) {
		t.Fatal("not a fresh 24-word phrase")
	}
	if _, err := core.SeedFromPhrase(a); err != nil {
		t.Fatal(err)
	}
	if _, err := wallet.SeedFromMnemonic(a); err != nil {
		t.Fatal("the node refuses a phrase the core made:", err)
	}
}

func TestCloseWipes(t *testing.T) {
	w, err := core.OpenWallet(testNet(t, false), []byte(phrases[0]))
	if err != nil {
		t.Fatal(err)
	}
	addr := w.Address()
	w.Close()
	w.Close() // twice is fine
	if _, err := w.RecoveryCommitment(); codeOf(err) != core.CodeWalletClosed {
		t.Fatal("a closed wallet still derives:", err)
	}
	if w.Address() != addr {
		t.Fatal("the address is public and stays readable")
	}
}

func TestOpenWalletRefusesBadPhrase(t *testing.T) {
	if _, err := core.OpenWallet(testNet(t, false), []byte("abandon")); codeOf(err) != core.CodePhraseWordCount {
		t.Fatal(err)
	}
	if _, err := core.OpenWallet(nil, []byte(phrases[0])); codeOf(err) != core.CodeNetworkInvalid {
		t.Fatal(err)
	}
}
