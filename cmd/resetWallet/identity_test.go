package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

// TestMain points HOME at a temporary directory: no test may touch ~/.qwid.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "qwid-resetwallet-test-home-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

const testPassword = "reset-test-password"

func pw() ([]byte, error) { return []byte(testPassword), nil }

func noInput() *bufio.Reader { return bufio.NewReader(strings.NewReader("")) }

// storedWallet writes wallet n into a fresh directory, with or without a
// phrase, as the creation paths make it.
func storedWallet(t *testing.T, n uint8, phrase bool) (*wallet.Wallet, string) {
	t.Helper()
	w := wallet.EmptyWallet(n, common.SigName(), common.SigName2())
	w.HomePath = t.TempDir()
	w.SetPassword(testPassword)
	w.Iv = wallet.GenerateNewIv()
	if phrase {
		m, err := wallet.NewMnemonic24()
		if err != nil {
			t.Fatal(err)
		}
		if err := w.SetMnemonic(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatal(err)
	}
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	return &w, w.HomePath
}

func backups(t *testing.T, dir string, n uint8, label string) []string {
	t.Helper()
	m, _ := filepath.Glob(walletFileIn(dir, n) + "." + label + "-*")
	return m
}

func load(t *testing.T, dir string, n uint8, sig1, sig2 string) *wallet.Wallet {
	t.Helper()
	w, err := wallet.LoadJSONFromDir(dir, n, testPassword, sig1, sig2)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// B7: reset and realign change the keys a wallet signs with, never its
// identity, and keep a copy of the file.
func TestResetAndRealignKeepTheIdentity(t *testing.T) {
	w, dir := storedWallet(t, 3, true)
	var out bytes.Buffer
	if err := rewriteWallet(&out, noInput(), pw, "reset", dir, 3, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	if got := load(t, dir, 3, common.SigName(), common.SigName2()); got.MainAddress.ByteValue != w.MainAddress.ByteValue || got.IdentityKeys != w.IdentityKeys {
		t.Fatal("reset moved the identity")
	}
	if len(backups(t, dir, 3, "pre-reset")) != 1 {
		t.Fatal("reset kept no copy of the file")
	}

	const other = "Falcon-1024"
	out.Reset()
	if err := rewriteWallet(&out, noInput(), pw, "realign", dir, 3, other, common.SigName2()); err != nil {
		t.Fatal(err)
	}
	got := load(t, dir, 3, other, common.SigName2())
	if got.MainAddress.ByteValue != w.MainAddress.ByteValue || got.IdentityKeys != w.IdentityKeys {
		t.Fatal("realign moved the identity")
	}
	if got.Account1.Address.ByteValue == w.Account1.Address.ByteValue {
		t.Fatal("realign did not change the key (test is vacuous)")
	}
	if !strings.Contains(out.String(), "not the identity key") {
		t.Fatalf("realign did not say the key is not an identity key: %q", out.String())
	}
}

// recreate is refused for a phrase wallet and leaves the file as it was.
func TestRecreateRefusesAPhraseWallet(t *testing.T) {
	_, dir := storedWallet(t, 4, true)
	before, _ := os.ReadFile(walletFileIn(dir, 4))
	in := bufio.NewReader(strings.NewReader("recreate wallet 4\n"))
	err := rewriteWallet(&bytes.Buffer{}, in, pw, "recreate", dir, 4, common.SigName(), common.SigName2())
	if err == nil || !strings.Contains(err.Error(), "recovery phrase") {
		t.Fatalf("recreate of a phrase wallet: %v", err)
	}
	// The load before the refusal re-stores the file (as every load does);
	// its keys and identity are unchanged.
	var a, b wallet.Wallet
	after, _ := os.ReadFile(walletFileIn(dir, 4))
	if json.Unmarshal(before, &a) != nil || json.Unmarshal(after, &b) != nil ||
		a.MainAddress != b.MainAddress || !bytes.Equal(a.Account1.PublicKey.GetBytes(), b.Account1.PublicKey.GetBytes()) {
		t.Fatal("a refused recreate changed the wallet")
	}
}

// recreate of a phrase-less wallet: confirmation, a copy of the old file,
// and the identity of the NEW keys.
func TestRecreateMakesANewIdentityAndKeepsTheOldFile(t *testing.T) {
	w, dir := storedWallet(t, 5, false)
	if err := rewriteWallet(&bytes.Buffer{}, noInput(), pw, "recreate", dir, 5, common.SigName(), common.SigName2()); err == nil {
		t.Fatal("recreate without confirmation")
	}
	in := bufio.NewReader(strings.NewReader("recreate wallet 5\n"))
	if err := rewriteWallet(&bytes.Buffer{}, in, pw, "recreate", dir, 5, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	got := load(t, dir, 5, common.SigName(), common.SigName2())
	if got.MainAddress.ByteValue == w.MainAddress.ByteValue {
		t.Fatal("recreate kept the old identity")
	}
	if got.MainAddress.ByteValue != common.IdentityAddress(got.Account1.Address, got.Account2.Address).ByteValue {
		t.Fatal("the recreated wallet is not on the identity of its keys")
	}
	bk := backups(t, dir, 5, "pre-recreate")
	if len(bk) != 1 {
		t.Fatal("recreate kept no copy of the old file")
	}
	var kept wallet.Wallet
	raw, _ := os.ReadFile(bk[0])
	if json.Unmarshal(raw, &kept) != nil || kept.MainAddress.ByteValue != w.MainAddress.ByteValue ||
		!bytes.Equal(kept.Account1.PublicKey.GetBytes(), w.Account1.PublicKey.GetBytes()) {
		t.Fatal("the copy is not the old wallet")
	}
}

// writeOneKeyFile writes w as a pre-stage-2B file holding only its slot-2 key.
func writeOneKeyFile(t *testing.T, w *wallet.Wallet) {
	t.Helper()
	w.Account1 = wallet.EmptyAccount()
	w.Accounts = map[string]wallet.Account{w.SigName2: w.Account2}
	w.MainAddress = w.Account2.Address
	w.Version = 0 // of the file format of its time: ciphertexts bound to nothing
	raw, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc, "identity_keys")
	raw, _ = json.Marshal(doc)
	if err := os.WriteFile(walletFileIn(w.HomePath, w.WalletNumber), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCompleteOneKeyWallet(t *testing.T) {
	// Phrase-less: a random key only after the typed confirmation.
	w, dir := storedWallet(t, 6, false)
	spare := w.Account2.Address
	writeOneKeyFile(t, w)
	if _, err := wallet.LoadJSONFromDir(dir, 6, testPassword, common.SigName(), common.SigName2()); err == nil {
		t.Fatal("a one-key wallet loaded")
	}
	if err := complete(&bytes.Buffer{}, bufio.NewReader(strings.NewReader("yes\n")), pw, dir, 6, common.SigName(), common.SigName2()); err == nil {
		t.Fatal("completed without the confirmation")
	}
	var out bytes.Buffer
	in := bufio.NewReader(strings.NewReader("complete wallet 6 with a random key\n"))
	if err := complete(&out, in, pw, dir, 6, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	got := load(t, dir, 6, common.SigName(), common.SigName2())
	if got.Account2.Address.ByteValue != spare.ByteValue || !got.Check() || !got.Check2() {
		t.Fatal("the stored key was lost")
	}
	if got.MainAddress.ByteValue != common.IdentityAddress(got.Account1.Address, spare).ByteValue {
		t.Fatal("not on the identity of its two keys")
	}
	if !strings.Contains(out.String(), "WALLET ADDRESS CHANGED") {
		t.Fatalf("the change of address was not reported: %q", out.String())
	}

	// With a phrase: the missing key is derived, no prompt.
	p, pdir := storedWallet(t, 7, true)
	primary := p.Account1.Address
	writeOneKeyFile(t, p)
	if err := complete(&bytes.Buffer{}, noInput(), pw, pdir, 7, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	if got := load(t, pdir, 7, common.SigName(), common.SigName2()); got.Account1.Address.ByteValue != primary.ByteValue {
		t.Fatal("the missing key is not the phrase's")
	}
}

func TestCompleteArgs(t *testing.T) {
	dir, s1, s2, err := completeArgs(2, []string{"-dir", "/x/users/a@b.c"})
	if err != nil || dir != "/x/users/a@b.c" || s1 != common.SigName() || s2 != common.SigName2() {
		t.Fatalf("%q %q %q %v", dir, s1, s2, err)
	}
	if _, s1, s2, err = completeArgs(2, []string{"A", "B"}); err != nil || s1 != "A" || s2 != "B" {
		t.Fatal("scheme arguments")
	}
	if _, _, _, err = completeArgs(2, []string{"A"}); err == nil {
		t.Fatal("one scheme accepted")
	}
}

// Fix round 1, Minor 3: reset of a phrase-less wallet uses its archived keys,
// unlocked, and writes; success is said only after the write.
func TestResetOfAPhraseLessWalletWrites(t *testing.T) {
	w, dir := storedWallet(t, 8, false)
	var out bytes.Buffer
	if err := rewriteWallet(&out, noInput(), pw, "reset", dir, 8, common.SigName(), common.SigName2()); err != nil {
		t.Fatalf("reset of a phrase-less wallet: %v (%s)", err, out.String())
	}
	got := load(t, dir, 8, common.SigName(), common.SigName2())
	if got.Account1.Address != w.Account1.Address || got.MainAddress.ByteValue != w.MainAddress.ByteValue || !got.Check() {
		t.Fatal("reset changed the keys or the identity")
	}
	if len(backups(t, dir, 8, "pre-reset")) != 1 {
		t.Fatal("reset kept no copy")
	}
	if !strings.Contains(out.String(), "restored both keys") || !strings.Contains(out.String(), "wrote ") {
		t.Fatalf("unexpected output: %q", out.String())
	}
}

// A failed write says no success and changes nothing.
func TestResetSaysNothingBeforeTheWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	_, dir := storedWallet(t, 10, true)
	// A read-only directory: no write can land (the load's own re-store
	// fails first), and no success may be printed.
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0700) })
	var out bytes.Buffer
	if err := rewriteWallet(&out, noInput(), pw, "reset", dir, 10, common.SigName(), common.SigName2()); err == nil {
		t.Fatal("a write into a read-only directory succeeded")
	}
	if strings.Contains(out.String(), "restored both keys") {
		t.Fatalf("success printed before a failed write: %q", out.String())
	}
}

// Minor 8: the random-key confirmation says what the key means.
func TestCompleteRandomKeyWarning(t *testing.T) {
	w, dir := storedWallet(t, 11, false)
	writeOneKeyFile(t, w)
	var out bytes.Buffer
	_ = complete(&out, bufio.NewReader(strings.NewReader("no\n")), pw, dir, 11, common.SigName(), common.SigName2())
	for _, want := range []string{"FOREVER", "lose the wallet file", "no phrase to restore"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("the warning lacks %q: %q", want, out.String())
		}
	}
}
