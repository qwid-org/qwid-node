package wallet

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// (d): what a password change or a new scheme's key makes and does not keep
// is zeroed or released on every exit; the wallet's own keys stay as they were.

// storedTestWallet stores a wallet of two random keys under $HOME and loads
// it back, as a node or the web UI holds it.
func storedTestWallet(t *testing.T, number uint8) *Wallet {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	w := EmptyWallet(number, common.SigName(), common.SigName2())
	w.SetPassword("test-password-123")
	w.Iv = GenerateNewIv()
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatal(err)
	}
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadJSON(number, "test-password-123", w.SigName, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

func signsWithBothKeys(t *testing.T, w *Wallet) {
	t.Helper()
	for _, primary := range []bool{true, false} {
		if _, err := w.Sign([]byte("key lifetime"), primary); err != nil {
			t.Fatalf("the wallet no longer signs (primary %v): %v", primary, err)
		}
	}
}

func TestFailedPasswordChangeZeroesTheNewKey(t *testing.T) {
	w := storedTestWallet(t, 244)
	var derived [][]byte
	saved := argon2Key
	argon2Key = func(p, s []byte) []byte {
		k := saved(p, s)
		if string(p) == "new-password-456" {
			derived = append(derived, k)
		}
		return k
	}
	t.Cleanup(func() { argon2Key = saved })
	zeroed := func(what string) {
		t.Helper()
		if len(derived) == 0 {
			t.Fatalf("%s: no key was derived for the new password", what)
		}
		for _, k := range derived {
			for _, b := range k {
				if b != 0 {
					t.Fatalf("%s: the new password's key outlived the failed change", what)
				}
			}
		}
		derived = nil
	}

	// ChangePassword: the new file cannot be written.
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	home := w.HomePath
	w.HomePath = filepath.Join(blocker, "wallet")
	if err := w.ChangePassword("test-password-123", "new-password-456"); err == nil {
		t.Fatal("password change into an unwritable directory succeeded")
	}
	w.HomePath = home
	zeroed("ChangePassword")

	// ChangePasswordInPlace: the live key's ciphertext does not open.
	good := w.Account1.EncryptedSecretKey
	bad := append([]byte(nil), good...)
	bad[len(bad)-1] ^= 1
	w.Account1.EncryptedSecretKey = bad
	if err := w.ChangePasswordInPlace("test-password-123", "new-password-456"); err == nil {
		t.Fatal("password change over a damaged key succeeded")
	}
	w.Account1.EncryptedSecretKey = good
	zeroed("ChangePasswordInPlace")

	signsWithBothKeys(t, w)
	if !w.VerifyPassword("test-password-123") {
		t.Fatal("a failed change touched the wallet's password")
	}
}

func TestPasswordChangeReleasesTheReloadedKeys(t *testing.T) {
	w := storedTestWallet(t, 245)
	released := 0
	saved := releaseSigner
	releaseSigner = func(s *oqs.Signature) { released++; saved(s) }
	t.Cleanup(func() { releaseSigner = saved })
	if err := w.ChangePassword("test-password-123", "new-password-456"); err != nil {
		t.Fatal(err)
	}
	if released != 2 {
		t.Fatalf("%d signers of the reloaded wallet released, want its 2", released)
	}
	signsWithBothKeys(t, w)
	// The archive w took from the reloaded copy holds ciphertext only, so
	// cleansing that copy's keys left nothing for the next write to lose.
	for name, a := range w.Accounts {
		if len(a.secretKey.GetBytes()) > 0 {
			t.Fatalf("archived %s entry shares a live key with the reloaded copy", name)
		}
	}
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	again, err := LoadJSON(245, "new-password-456", w.SigName, w.SigName2)
	if err != nil {
		t.Fatalf("the changed wallet does not open: %v", err)
	}
	signsWithBothKeys(t, again)
	for i, name := range []string{again.SigName, again.SigName2} {
		acc, err := again.ArchivedAccount(name, i == 0)
		if err != nil {
			t.Fatalf("archived %s key does not open after the change: %v", name, err)
		}
		err = keyMakesItsOwnFile(acc, name, i == 0)
		acc.signer.Clean()
		acc.secretKey.Cleanse()
		if err != nil {
			t.Fatalf("archived %s key after the change: %v", name, err)
		}
	}
}

func TestRefusedSchemeKeyReleasesItsSigner(t *testing.T) {
	w := newSeedTestWallet(t, 212) // no phrase, no recovery root
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatal(err)
	}
	released := 0
	saved := releaseSigner
	releaseSigner = func(s *oqs.Signature) { released++; saved(s) }
	t.Cleanup(func() { releaseSigner = saved })
	if err := w.AddNewEncryptionToActiveWallet(common.SigName2(), true); err == nil {
		t.Fatal("a wallet without a phrase made a key for a new scheme")
	}
	if released != 1 {
		t.Fatalf("the refused key's signer released %d times, want 1", released)
	}
	signsWithBothKeys(t, w)
}
