//go:build !windows

package core_test

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/mobile/core"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

const newPrimary, newSecondary = "ML-DSA-44", "ML-DSA-65"

func netOf(t *testing.T, primary, secondary string, primaryPaused bool) *core.Network {
	t.Helper()
	n, err := core.NewNetwork(testTag[:], int64(common.GetChainID()), primary, secondary, primaryPaused, 100000)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// nodeKey is the key the node's wallet derives from the phrase for a scheme
// and role (wallet.DeriveKeySeed, then the scheme's seeded key generation).
func nodeKey(t *testing.T, phrase, scheme string, primary bool) (pub []byte, id [20]byte) {
	t.Helper()
	seed, err := wallet.SeedFromMnemonic([]byte(phrase))
	if err != nil {
		t.Fatal(err)
	}
	var s oqs.Signature
	if err := s.Init(scheme, nil); err != nil {
		t.Fatal(err)
	}
	defer s.Clean()
	pub, _, err = s.GenerateKeyPairFromSeed(wallet.DeriveKeySeed(seed, scheme, primary))
	if err != nil {
		t.Fatal(err)
	}
	a, err := common.KeyID(scheme, pub)
	if err != nil {
		t.Fatal(err)
	}
	return append([]byte(nil), pub...), a.ByteValue
}

func verifies(t *testing.T, scheme string, pub, msg, sig []byte) bool {
	t.Helper()
	var s oqs.Signature
	if err := s.Init(scheme, nil); err != nil {
		t.Fatal(err)
	}
	defer s.Clean()
	ok, err := s.Verify(msg, sig, pub)
	return err == nil && ok
}

func TestIdentityNamesDefaultToTheNetworks(t *testing.T) {
	a, err := core.OpenWallet(testNet(t, false), []byte(phrases[0]))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := core.OpenIdentity(testNet(t, false), []byte(phrases[0]), common.SigName(), common.SigName2())
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if a.Address() != b.Address() {
		t.Fatal("address differs")
	}
	p, s := a.CurrentKeyIDs()
	ip, is := a.KeyIDs()
	if p != ip || s != is {
		t.Fatal("on an unchanged network the current keys are the identity's")
	}
	if x, y := a.IdentitySchemes(); x != common.SigName() || y != common.SigName2() {
		t.Fatal(x, y)
	}
}

func TestIdentityKeptAcrossPrimaryReplacement(t *testing.T) {
	common.SetChainTagForTest(t, testTag)
	old, err := core.OpenWallet(testNet(t, false), []byte(phrases[0]))
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	w, err := core.OpenIdentity(netOf(t, newPrimary, common.SigName2(), false), []byte(phrases[0]), common.SigName(), common.SigName2())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if w.Address() != old.Address() {
		t.Fatalf("the address moved with the scheme: %x, was %x", w.Address(), old.Address())
	}
	ip, is := w.KeyIDs()
	op, os := old.KeyIDs()
	if ip != op || is != os {
		t.Fatal("identity key ids moved")
	}
	pub, id := nodeKey(t, phrases[0], newPrimary, true)
	cp, cs := w.CurrentKeyIDs()
	if cp != id {
		t.Fatalf("current primary key id %x, the node wallet derives %x", cp, id)
	}
	if cs != is {
		t.Fatal("the secondary scheme did not change: its current key is the identity's")
	}
	// A transfer is signed by the current primary key, under the new scheme.
	tx, err := w.Transfer([20]byte{9, 9, 9, 9}, 5, 10, 77, 9, 3)
	if err != nil {
		t.Fatal(err)
	}
	dec, left, err := (&transactionsDefinition.Transaction{}).GetFromBytes(tx.Bytes)
	if err != nil || len(left) != 0 {
		t.Fatal(err, len(left))
	}
	sig := dec.Signature.GetBytes()
	msg, _ := common.SigningMessage(common.KindTx, tx.Hash[:])
	if sig[0] != 0 || !verifies(t, newPrimary, pub, msg, sig[1:]) {
		t.Fatal("not signed by the current primary key in slot 1")
	}
	if dec.TxParam.Sender.ByteValue != old.Address() {
		t.Fatal("sender is not the identity")
	}
}

func TestOpeningAfterReplacement(t *testing.T) {
	common.SetChainTagForTest(t, testTag)
	// The live slot's scheme was replaced: its identity key cannot open.
	w, err := core.OpenIdentity(netOf(t, newPrimary, common.SigName2(), false), []byte(phrases[0]), common.SigName(), common.SigName2())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if _, err := w.Opening(10, 5, 9, 3); codeOf(err) != core.CodeSchemeReplaced {
		t.Fatalf("opening with a replaced live scheme: %v", err)
	}
	// Only the other slot's scheme was replaced: the opening is the one the
	// identity always had - its primary key, the identity's secondary id.
	w2, err := core.OpenIdentity(netOf(t, common.SigName(), newSecondary, false), []byte(phrases[0]), common.SigName(), common.SigName2())
	if err != nil {
		t.Fatal(err)
	}
	defer w2.Close()
	plain, _ := core.OpenWallet(testNet(t, false), []byte(phrases[0]))
	defer plain.Close()
	got, err := w2.Opening(10, 5, 9, 3)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := plain.Opening(10, 5, 9, 3)
	if got.Hash != want.Hash {
		t.Fatal("the opening changed with the other slot's scheme")
	}
	if w2.OpeningGas() != plain.OpeningGas() {
		t.Fatal("opening gas")
	}
}

func TestFindIdentitySchemes(t *testing.T) {
	w, _ := core.OpenWallet(testNet(t, false), []byte(phrases[0]))
	defer w.Close()
	p, s := w.KeyIDs()
	a, b, err := core.FindIdentitySchemes([]byte(phrases[0]), p, s)
	if err != nil || a != common.SigName() || b != common.SigName2() {
		t.Fatal(a, b, err)
	}
	if _, _, err := core.FindIdentitySchemes([]byte(phrases[1]), p, s); codeOf(err) != core.CodeWalletMismatch {
		t.Fatalf("another phrase: %v", err)
	}
}

func TestCloseWipesEveryKey(t *testing.T) {
	w, err := core.OpenIdentity(netOf(t, newPrimary, common.SigName2(), true), []byte(phrases[0]), common.SigName(), common.SigName2())
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	if _, err := w.Transfer([20]byte{9, 9, 9, 9}, 5, 10, 77, 9, 3); codeOf(err) != core.CodeWalletClosed {
		t.Fatal(err)
	}
	if _, err := w.RecoveryCommitment(); codeOf(err) != core.CodeWalletClosed {
		t.Fatal(err)
	}
	_ = bytes.Equal
}
