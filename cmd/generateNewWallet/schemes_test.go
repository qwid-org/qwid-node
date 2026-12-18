package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

// TestMain points HOME at a temporary directory: wallet.EmptyWallet derives
// paths from it, and no test may touch the real ~/.qwid.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "qwid-generator-test-home-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

func candidate(b byte) identityCandidate {
	var k1, k2 common.Address
	k1.ByteValue[0], k2.ByteValue[0] = b, b+100
	return identityCandidate{keys: [2]common.Address{k1, k2}}
}

// Restoring from a phrase must land on the identity the phrase already owns on
// chain - the identity of the keys of the schemes in force at its creation -
// not on whatever pair the generator happens to derive first.
func TestRestorePicksTheIdentityKnownOnChain(t *testing.T) {
	cands := []identityCandidate{candidate(1), candidate(2), candidate(3)}
	want := candidate(3).addr()
	known := func(a common.Address) bool { return a.ByteValue == want.ByteValue }
	got, ok := chooseRestoredIdentity(cands, known)
	if !ok || got.addr().ByteValue != want.ByteValue {
		t.Fatalf("picked %+v (%v), want the on-chain identity 3", got, ok)
	}
	if _, ok := chooseRestoredIdentity(cands, func(common.Address) bool { return false }); ok {
		t.Fatal("reported an on-chain identity although none is known")
	}
}

func TestCandidatesAreDeduplicated(t *testing.T) {
	c := identityCandidates([]identityCandidate{candidate(1), candidate(1), candidate(2)})
	if len(c) != 2 {
		t.Fatalf("got %d candidates, want 2", len(c))
	}
}

// generatorPassword is the password of every wallet these tests make.
const generatorPassword = "generator-test-password"

func generatorWallet(t *testing.T, sigName, sigName2 string) (*wallet.Wallet, []byte) {
	t.Helper()
	w := wallet.EmptyWallet(9, sigName, sigName2)
	w.HomePath = t.TempDir()
	w.SetPassword(generatorPassword)
	w.Iv = wallet.GenerateNewIv()
	m, err := wallet.NewMnemonic24()
	if err != nil {
		t.Fatal(err)
	}
	return &w, m
}

var defaults = schemeContext{common.SigName(), common.SigName2()}

// The generator prints the wallet's address without a node: the identity of
// its two keys.
func TestNewWalletPrintsItsIdentityWithoutANode(t *testing.T) {
	w, m := generatorWallet(t, common.SigName(), common.SigName2())
	var out bytes.Buffer
	if err := buildWallet(&out, w, m, false, defaults, nil); err != nil {
		t.Fatal(err)
	}
	want := common.IdentityAddress(w.Account1.Address, w.Account2.Address)
	if w.MainAddress.ByteValue != want.ByteValue || w.IdentityKeys[0].ByteValue != w.Account1.Address.ByteValue {
		t.Fatal("a new wallet is not on the identity of its two keys")
	}
	if !strings.Contains(out.String(), "Wallet address (identity): "+want.Text()+" (0x"+want.GetHex()+")") {
		t.Fatalf("the address was not printed: %q", out.String())
	}
}

// Both keys, whatever is paused.
func TestNewWalletHasBothKeysWithPrimaryPaused(t *testing.T) {
	sig, pub, priv, sl := common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength()
	common.SetEncryption(sig, pub, priv, sl, true, true)
	t.Cleanup(func() { common.SetEncryption(sig, pub, priv, sl, false, true) })
	w, m := generatorWallet(t, common.SigName(), common.SigName2())
	if err := buildWallet(&bytes.Buffer{}, w, m, false, defaults, nil); err != nil {
		t.Fatal(err)
	}
	if !w.Check() || !w.Check2() || len(w.Account1.PublicKey.GetBytes()) == 0 {
		t.Fatal("a key is missing")
	}
	if w.MainAddress.ByteValue != common.IdentityAddress(w.Account1.Address, w.Account2.Address).ByteValue {
		t.Fatal("not on the identity of its two keys")
	}
}

// The same phrase restores the same address without a node, and says it
// looked nothing up.
func TestRestoreWithoutNodeGivesTheSameAddress(t *testing.T) {
	w, m := generatorWallet(t, common.SigName(), common.SigName2())
	if err := buildWallet(&bytes.Buffer{}, w, m, false, defaults, nil); err != nil {
		t.Fatal(err)
	}
	r, _ := generatorWallet(t, common.SigName(), common.SigName2())
	var out bytes.Buffer
	if err := buildWallet(&out, r, m, true, defaults, nil); err != nil {
		t.Fatal(err)
	}
	if r.MainAddress.ByteValue != w.MainAddress.ByteValue {
		t.Fatal("a restore without a node gave another address")
	}
	if !strings.Contains(out.String(), "no node") {
		t.Fatalf("the restore did not say it had no node: %q", out.String())
	}
}

// After a scheme replacement the phrase derives other keys: the restore finds
// the identity of the creation schemes on chain, or says plainly that the
// address it prints is not the old one.
func TestRestoreUnderReplacedSchemes(t *testing.T) {
	const replaced = "Falcon-1024"
	orig, m := generatorWallet(t, common.SigName(), common.SigName2())
	if err := buildWallet(&bytes.Buffer{}, orig, m, false, defaults, nil); err != nil {
		t.Fatal(err)
	}

	// The chain knows the identity created under the defaults.
	r, _ := generatorWallet(t, replaced, common.SigName2())
	known := func(a common.Address) bool { return a.ByteValue == orig.MainAddress.ByteValue }
	var out bytes.Buffer
	if err := buildWallet(&out, r, m, true, defaults, known); err != nil {
		t.Fatal(err)
	}
	if r.MainAddress.ByteValue != orig.MainAddress.ByteValue || r.IdentityKeys != orig.IdentityKeys {
		t.Fatalf("the restore did not find the on-chain identity: %s", out.String())
	}
	if r.Account1.Address.ByteValue == orig.Account1.Address.ByteValue {
		t.Fatal("the restored wallet does not sign with the current scheme's key (test is vacuous)")
	}
	// Review 2026-12-18 K2: the restored file must load - the node, recoverKey
	// and every front end refuse a wallet that holds no key of its identity.
	if err := r.StoreJSON(); err != nil {
		t.Fatal("store:", err)
	}
	back, err := wallet.LoadJSONFromDir(r.HomePath, 9, generatorPassword, replaced, common.SigName2())
	if err != nil {
		t.Fatalf("the restored wallet does not load: %v", err)
	}
	if back.MainAddress.ByteValue != orig.MainAddress.ByteValue {
		t.Fatalf("reloaded under another address")
	}
	if back.Account1.Address.ByteValue != r.Account1.Address.ByteValue {
		t.Fatal("reloaded wallet does not sign with the current scheme's key")
	}

	// Not on chain (never opened): another address, and the CLI says so.
	r2, _ := generatorWallet(t, replaced, common.SigName2())
	out.Reset()
	if err := buildWallet(&out, r2, m, true, defaults, func(common.Address) bool { return false }); err != nil {
		t.Fatal(err)
	}
	if r2.MainAddress.ByteValue == orig.MainAddress.ByteValue {
		t.Fatal("vacuous: the replaced scheme gave the same address")
	}
	if !strings.Contains(out.String(), "are not the defaults") || !strings.Contains(out.String(), "ANOTHER address") {
		t.Fatalf("the restore under changed schemes did not warn: %q", out.String())
	}
}

// Fix round 1, Important 2: a confirmed overwrite keeps the old file.
func TestConfirmedOverwriteKeepsTheOldFile(t *testing.T) {
	old, m := generatorWallet(t, common.SigName(), common.SigName2())
	if err := buildWallet(&bytes.Buffer{}, old, m, false, defaults, nil); err != nil {
		t.Fatal(err)
	}
	if err := old.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	file := walletFilePath(old.HomePath, 9)
	original, _ := os.ReadFile(file)

	nw, m2 := generatorWallet(t, common.SigName(), common.SigName2())
	nw.HomePath = old.HomePath
	if err := buildWallet(&bytes.Buffer{}, nw, m2, false, defaults, nil); err != nil {
		t.Fatal(err)
	}
	// Not confirmed: the old file stays.
	if err := saveNewWallet(&bytes.Buffer{}, nw, file, false); err == nil {
		t.Fatal("an unconfirmed overwrite went through")
	}
	var out bytes.Buffer
	if err := saveNewWallet(&out, nw, file, true); err != nil {
		t.Fatal(err)
	}
	copies, _ := filepath.Glob(file + ".pre-generate-*")
	if len(copies) != 1 {
		t.Fatalf("copies %v", copies)
	}
	if kept, _ := os.ReadFile(copies[0]); !bytes.Equal(kept, original) {
		t.Fatal("the copy is not the old wallet file")
	}
	if !strings.Contains(out.String(), copies[0]) {
		t.Fatalf("the copy's path was not printed: %q", out.String())
	}
}

// A copy that cannot be made aborts and leaves the old file.
func TestConfirmedOverwriteAbortsWithoutACopy(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	old, m := generatorWallet(t, common.SigName(), common.SigName2())
	if err := buildWallet(&bytes.Buffer{}, old, m, false, defaults, nil); err != nil {
		t.Fatal(err)
	}
	if err := old.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	file := walletFilePath(old.HomePath, 9)
	original, _ := os.ReadFile(file)
	nw, m2 := generatorWallet(t, common.SigName(), common.SigName2())
	nw.HomePath = old.HomePath
	if err := buildWallet(&bytes.Buffer{}, nw, m2, false, defaults, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(old.HomePath, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(old.HomePath, 0700) })
	if err := saveNewWallet(&bytes.Buffer{}, nw, file, true); err == nil {
		t.Fatal("the overwrite went through without a copy")
	}
	if now, _ := os.ReadFile(file); !bytes.Equal(now, original) {
		t.Fatal("the old wallet file changed")
	}
}

// Final review I3: -genesis asks no node (a node of the previous chain would
// answer with its schemes) and cannot be combined with a node address.
func TestParseArgsGenesisFlag(t *testing.T) {
	for _, c := range []struct {
		args    []string
		ip      string
		genesis bool
		bad     bool
	}{
		{nil, "127.0.0.1", false, false},
		{[]string{"10.0.0.5"}, "10.0.0.5", false, false},
		{[]string{"-genesis"}, "127.0.0.1", true, false},
		{[]string{"--genesis"}, "127.0.0.1", true, false},
		{[]string{"-genesis", "10.0.0.5"}, "", false, true},
		{[]string{"-x"}, "", false, true},
		{[]string{"1.1.1.1", "2.2.2.2"}, "", false, true},
	} {
		ip, g, err := parseArgs(c.args)
		if (err != nil) != c.bad || (!c.bad && (ip != c.ip || g != c.genesis)) {
			t.Fatalf("parseArgs(%v) = %q %v %v", c.args, ip, g, err)
		}
	}
}

// Review 2026-12-18 K2, the secondary slot: a phrase restored after the
// spare was replaced loads too, under its old address.
func TestRestoreAfterSpareReplacementLoads(t *testing.T) {
	const replaced = "ML-DSA-44"
	orig, m := generatorWallet(t, common.SigName(), common.SigName2())
	if err := buildWallet(&bytes.Buffer{}, orig, m, false, defaults, nil); err != nil {
		t.Fatal(err)
	}
	r, _ := generatorWallet(t, common.SigName(), replaced)
	known := func(a common.Address) bool { return a.ByteValue == orig.MainAddress.ByteValue }
	var out bytes.Buffer
	if err := buildWallet(&out, r, m, true, defaults, known); err != nil {
		t.Fatal(err)
	}
	if r.MainAddress.ByteValue != orig.MainAddress.ByteValue {
		t.Fatalf("the restore did not find the on-chain identity: %s", out.String())
	}
	if err := r.StoreJSON(); err != nil {
		t.Fatal("store:", err)
	}
	back, err := wallet.LoadJSONFromDir(r.HomePath, 9, generatorPassword, common.SigName(), replaced)
	if err != nil {
		t.Fatalf("the restored wallet does not load: %v", err)
	}
	if back.MainAddress.ByteValue != orig.MainAddress.ByteValue || back.Account2.Address.ByteValue != r.Account2.Address.ByteValue {
		t.Fatal("reloaded under another address or another signing key")
	}
}
