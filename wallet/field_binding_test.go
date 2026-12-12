package wallet

import (
	"testing"
)

// The ciphertexts of a wallet file are bound to nothing but the password
// key: one that someone with write access moves to another place of the
// file - or into it from another file under the same key, as any copy of
// the file is - opens there and is read as what that place holds. A load
// must refuse such a file, never read a key as another key, phrase or root.

// fieldBindingWallet stores a wallet of the given kind and returns it,
// loaded back from its file.
func fieldBindingWallet(t *testing.T, number uint8, phrase bool, salt []byte) *Wallet {
	t.Helper()
	w := newSeedTestWallet(t, number)
	if salt != nil {
		w.KdfSalt = salt
		w.SetPassword("test-password-123")
	}
	if phrase {
		mnemonic, err := NewMnemonic24()
		if err != nil {
			t.Fatal(err)
		}
		if err := w.SetMnemonic(mnemonic); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatal(err)
	}
	if !phrase {
		if err := w.EnableFileRecovery(); err != nil {
			t.Fatal(err)
		}
	}
	// Two keys of schemes the chain retired, kept in the key archive.
	for _, name := range []string{"ML-DSA-44", "MAYO-1"} {
		acc, err := GenerateNewAccountFromSeed(*w, name, true)
		if err != nil {
			t.Fatal(err)
		}
		w.setArchivedAccount(name, acc)
	}
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	loaded, err, panicked := loadNoPanic(w)
	if err != nil || panicked != nil {
		t.Fatalf("control load: %v %v", err, panicked)
	}
	return loaded
}

func TestWalletFileCiphertextMovesAreRefused(t *testing.T) {
	phrase := fieldBindingWallet(t, 230, true, nil)
	file := fieldBindingWallet(t, 231, false, nil)
	sameKey := fieldBindingWallet(t, 232, true, phrase.KdfSalt)

	cases := []struct {
		name string
		w    *Wallet
		move func(f *Wallet)
	}{
		{"primary and spare key exchanged", phrase, func(f *Wallet) {
			f.Account1.EncryptedSecretKey, f.Account2.EncryptedSecretKey = f.Account2.EncryptedSecretKey, f.Account1.EncryptedSecretKey
		}},
		{"two archived keys exchanged", phrase, func(f *Wallet) {
			a, b := f.Accounts["ML-DSA-44"], f.Accounts["MAYO-1"]
			a.EncryptedSecretKey, b.EncryptedSecretKey = b.EncryptedSecretKey, a.EncryptedSecretKey
			f.Accounts["ML-DSA-44"], f.Accounts["MAYO-1"] = a, b
		}},
		{"phrase replaced by the spare key", phrase, func(f *Wallet) {
			f.EncryptedMnemonic = f.Account2.EncryptedSecretKey
		}},
		{"recovery root replaced by an archived key", file, func(f *Wallet) {
			f.EncryptedRecoveryRoot = f.Accounts["MAYO-1"].EncryptedSecretKey
		}},
		{"phrase of another wallet file under the same key", phrase, func(f *Wallet) {
			f.EncryptedMnemonic = sameKey.EncryptedMnemonic
		}},
		{"archived key of another wallet file under the same key", phrase, func(f *Wallet) {
			a := f.Accounts["ML-DSA-44"]
			a.EncryptedSecretKey = sameKey.Accounts["ML-DSA-44"].EncryptedSecretKey
			f.Accounts["ML-DSA-44"] = a
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rewriteWalletFile(t, c.w, c.move)
			defer rewriteWalletFile(t, c.w, func(f *Wallet) { restoreCiphertexts(f, c.w) })
			loaded, err, panicked := loadNoPanic(c.w)
			if panicked != nil {
				t.Fatalf("panic: %v", panicked)
			}
			if err == nil {
				t.Errorf("the file loads (%s)", readBack(loaded))
				return
			}
			t.Logf("refused: %v", err)
		})
	}
}

// restoreCiphertexts puts back the ciphertexts of w, loaded before a case
// changed its file.
func restoreCiphertexts(f, w *Wallet) {
	f.Account1.EncryptedSecretKey, f.Account2.EncryptedSecretKey = w.Account1.EncryptedSecretKey, w.Account2.EncryptedSecretKey
	f.EncryptedMnemonic, f.EncryptedRecoveryRoot = w.EncryptedMnemonic, w.EncryptedRecoveryRoot
	for name, a := range w.Accounts {
		f.Accounts[name] = a
	}
}

// readBack says what a loaded wallet now reads in the moved places.
func readBack(w *Wallet) string {
	s := ""
	if len(w.EncryptedMnemonic) > 0 {
		words, err := w.GetMnemonicWords(true)
		if _, serr := SeedFromMnemonic([]byte(words)); err != nil || serr != nil {
			s += "its phrase reads as no phrase; "
		} else {
			s += "its phrase reads as a valid phrase; "
		}
	}
	if len(w.EncryptedRecoveryRoot) > 0 {
		if _, err := w.fileRecoveryRoot(); err != nil {
			s += "its recovery root reads as no root; "
		} else {
			s += "its recovery root reads as a root; "
		}
	}
	for _, name := range []string{"ML-DSA-44", "MAYO-1"} {
		acc, err := w.ArchivedAccount(name, true)
		if err != nil {
			s += "archived " + name + ": " + err.Error() + "; "
			continue
		}
		if keyMakesItsOwnFile(acc, name, true) != nil {
			s += "archived " + name + " opens as a key that is not its own; "
		} else {
			s += "archived " + name + " is its own; "
		}
		acc.signer.Clean()
	}
	return s
}
