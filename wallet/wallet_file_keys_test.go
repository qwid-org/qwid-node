package wallet

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// rewriteWalletFile loads the stored wallet file, lets change edit it and
// writes it back, as someone with write access to the file but without the
// password could (adopted from the 2026-12-04 secrets research).
func rewriteWalletFile(t *testing.T, w *Wallet, change func(f *Wallet)) {
	t.Helper()
	path := filepath.Join(w.HomePath, fmt.Sprintf("wallet%d.json", w.WalletNumber))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f Wallet
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	change(&f)
	out, err := json.MarshalIndent(&f, "", "    ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, out, 0600); err != nil {
		t.Fatal(err)
	}
}

func loadNoPanic(w *Wallet) (loaded *Wallet, err error, panicked any) {
	defer func() { panicked = recover() }()
	loaded, err = LoadJSONFromDir(w.HomePath, w.WalletNumber, "test-password-123", w.SigName, w.SigName2)
	return
}

// CRYPTOIMPL-07 (adopted TestResearchSecretsWalletFileSwappedBlobs): the
// blobs of one file are under one key with no associated data, so they can
// be exchanged; a blob shorter than the scheme's secret key reached
// ds[:LengthSecretKey]. Now an error, never a panic.
func TestResearchSecretsWalletFileSwappedBlobs(t *testing.T) {
	w := legacyArchiveWallet(t, 211)
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	rewriteWalletFile(t, w, func(f *Wallet) {
		f.Account1.EncryptedSecretKey, f.Account2.EncryptedSecretKey = f.Account2.EncryptedSecretKey, f.Account1.EncryptedSecretKey
	})
	_, err, panicked := loadNoPanic(w)
	if panicked != nil {
		t.Fatalf("loading a wallet file whose two key blobs were exchanged PANICS instead of returning an error: %v", panicked)
	}
	if err == nil {
		t.Fatal("a wallet file whose two key blobs were exchanged loaded without error")
	}
	t.Logf("refused: %v", err)
}

// CRYPTOIMPL-08 (adopted TestR3Sweep_WalletFileForeignIdentity, inverted):
// the whole public side of the file rewritten consistently to another
// identity - and, separately, only the identity keys and address - is
// refused at load, and the refused load writes nothing.
func TestR3Sweep_WalletFileForeignIdentity(t *testing.T) {
	cases := []struct {
		name                     string
		identityKeys, publicSide bool
	}{
		{"public side, legacy file", false, true},
		{"public side and identity keys", true, true},
		{"identity keys and address only", true, false},
	}
	for i, c := range cases {
		victim := legacyArchiveWallet(t, uint8(220+2*i))
		if c.identityKeys {
			victim.SetIdentityFromAccounts()
		}
		if err := victim.StoreJSON(); err != nil {
			t.Fatal(err)
		}
		if _, err, panicked := loadNoPanic(victim); err != nil || panicked != nil {
			t.Fatalf("%s: control load: %v %v", c.name, err, panicked)
		}
		other := legacyArchiveWallet(t, uint8(221+2*i))
		other.SetIdentityFromAccounts()
		if err := other.StoreJSON(); err != nil {
			t.Fatal(err)
		}
		otherLoaded, err, _ := loadNoPanic(other)
		if err != nil {
			t.Fatal(err)
		}
		rewriteWalletFile(t, victim, func(f *Wallet) {
			f.MainAddress = otherLoaded.MainAddress
			if c.identityKeys {
				f.IdentityKeys = otherLoaded.IdentityKeys
			}
			if !c.publicSide {
				return
			}
			f.Account1.Address, f.Account1.PublicKey = otherLoaded.Account1.Address, otherLoaded.Account1.PublicKey
			f.Account2.Address, f.Account2.PublicKey = otherLoaded.Account2.Address, otherLoaded.Account2.PublicKey
			for name, a := range f.Accounts {
				switch name {
				case f.SigName:
					a.Address, a.PublicKey = otherLoaded.Account1.Address, otherLoaded.Account1.PublicKey
				case f.SigName2:
					a.Address, a.PublicKey = otherLoaded.Account2.Address, otherLoaded.Account2.PublicKey
				}
				f.Accounts[name] = a
			}
		})
		path := filepath.Join(victim.HomePath, fmt.Sprintf("wallet%d.json", victim.WalletNumber))
		before, _ := os.ReadFile(path)
		copiesBefore, _ := filepath.Glob(path + ".pre-*")
		loaded, err, panicked := loadNoPanic(victim)
		if panicked != nil {
			t.Fatalf("%s: panic %v", c.name, panicked)
		}
		if err == nil {
			t.Fatalf("%s: the wallet loads with its password as %s (the foreign identity is %s)", c.name, loaded.MainAddress.GetHex(), otherLoaded.MainAddress.GetHex())
		}
		after, _ := os.ReadFile(path)
		copies, _ := filepath.Glob(path + ".pre-*")
		if !bytes.Equal(before, after) || len(copies) != len(copiesBefore) {
			t.Fatalf("%s: the refused load wrote the file (changed %v, copies %v)", c.name, !bytes.Equal(before, after), copies)
		}
		t.Logf("%s: refused: %v", c.name, err)
	}
}

// G12: InitActiveWallet zeroes the caller's password buffer, and the wallet
// keeps a copy of its own - the start-up reload (GetCurrentWallet, which
// activateWalletFromBlock runs) still opens the file with it, and the wipe of
// the replaced wallet leaves the reloaded one intact.
func TestInitActiveWalletZeroesTheCallersPassword(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	w := EmptyWallet(7, common.SigName(), common.SigName2())
	w.SetPassword("g12-test-password")
	w.Iv = GenerateNewIv()
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatal(err)
	}
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	saved := GetActiveWallet()
	t.Cleanup(func() { SetActiveWallet(saved) })
	pw := []byte("g12-test-password")
	InitActiveWallet(7, pw, common.SigName(), common.SigName2())
	if !bytes.Equal(pw, make([]byte, len(pw))) {
		t.Fatalf("the caller's password buffer was not zeroed: %q", pw)
	}
	if !GetActiveWallet().VerifyPassword("g12-test-password") {
		t.Fatal("the loaded wallet does not know its password")
	}
	cw, err := GetCurrentWallet(common.SigName(), common.SigName2())
	if err != nil {
		t.Fatalf("the wallet's own copy of the password no longer opens its file: %v", err)
	}
	// What activateWalletFromBlock does (CRYPTOIMPL-09): wiping the replaced
	// wallet must not reach the one that replaces it.
	GetActiveWallet().Wipe()
	if !cw.VerifyPassword("g12-test-password") {
		t.Fatal("wiping the replaced wallet wiped the new one's password")
	}
	if _, err := cw.Sign(make([]byte, 32), true); err != nil {
		t.Fatalf("the new wallet does not sign after the old one was wiped: %v", err)
	}
	SetActiveWallet(cw) // a later scheme change reloads with cw's password
	if _, err := GetCurrentWallet(common.SigName(), common.SigName2()); err != nil {
		t.Fatalf("after the old wallet's wipe the new one no longer reopens its file: %v", err)
	}
}
