package wallet

import (
	"encoding/json"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/blake2b"
	"maps"
	"os"
	"strings"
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
	// What another file holds, as its file holds it.
	sameKeyFile, otherSaltFile := walletFileAsStored(t, sameKey), walletFileAsStored(t, file)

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
			f.EncryptedMnemonic = sameKeyFile.EncryptedMnemonic
		}},
		{"archived key of another wallet file under the same key", phrase, func(f *Wallet) {
			a := f.Accounts["ML-DSA-44"]
			a.EncryptedSecretKey = sameKeyFile.Accounts["ML-DSA-44"].EncryptedSecretKey
			f.Accounts["ML-DSA-44"] = a
		}},
		{"archived key of another wallet file with the same password", phrase, func(f *Wallet) {
			a := f.Accounts["ML-DSA-44"]
			a.EncryptedSecretKey = otherSaltFile.Accounts["ML-DSA-44"].EncryptedSecretKey
			f.Accounts["ML-DSA-44"] = a
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			orig, err := os.ReadFile(walletFileOf(c.w))
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := os.WriteFile(walletFileOf(c.w), orig, 0600); err != nil {
					t.Fatal(err)
				}
			}()
			rewriteWalletFile(t, c.w, c.move)
			loaded, err, panicked := loadNoPanic(c.w)
			if panicked != nil {
				t.Fatalf("panic: %v", panicked)
			}
			if err == nil {
				t.Errorf("the file loads (%s)", readBack(loaded))
				return
			}
			if !strings.Contains(err.Error(), "edited or damaged") {
				t.Errorf("refused, but not as an edited file: %v", err)
				return
			}
			t.Logf("refused: %v", err)
		})
	}
}

// walletFileAsStored is w's file as it is on disk.
func walletFileAsStored(t *testing.T, w *Wallet) Wallet {
	t.Helper()
	raw, err := os.ReadFile(walletFileOf(w))
	if err != nil {
		t.Fatal(err)
	}
	var f Wallet
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// writeV1File writes w as a wallet program before file version 2 did: no
// version field, every ciphertext without associated data (w's in-memory
// form), edit applied first.
func writeV1File(t *testing.T, w *Wallet, edit func(f *Wallet)) []byte {
	t.Helper()
	f := *w
	f.Version = 0
	f.Accounts = maps.Clone(w.Accounts)
	asBefore3G1(&f)
	if edit != nil {
		edit(&f)
	}
	raw, err := json.MarshalIndent(&f, "", "    ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(walletFileOf(w), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return raw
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

// asBefore3G1 gives f the key ids and address a wallet file had before
// protocol 3G-1: a key id is the BLAKE2b-160 of the key's bytes (today the
// file's key tag), no key names its scheme, and the address is the
// "QWID-identity-v1" identity of the two identity keys' old ids.
func asBefore3G1(f *Wallet) {
	old := map[[common.AddressLength]byte][common.AddressLength]byte{}
	strip := func(a *Account) {
		pub := a.PublicKey.GetBytes()
		if len(pub) == 0 {
			return
		}
		tag := fileKeyTag(pub)
		old[a.Address.ByteValue] = tag
		a.Address.ByteValue, a.PublicKey.Address.ByteValue, a.PublicKey.Scheme = tag, tag, ""
	}
	strip(&f.Account1)
	strip(&f.Account2)
	for name, a := range f.Accounts {
		strip(&a)
		f.Accounts[name] = a
	}
	if zeroIdentityKeys(f.IdentityKeys) {
		return
	}
	for i := range f.IdentityKeys {
		if tag, ok := old[f.IdentityKeys[i].ByteValue]; ok {
			f.IdentityKeys[i].ByteValue = tag
		}
	}
	h, _ := blake2b.New160(nil)
	h.Write(common.BytesToLenAndBytes([]byte("QWID-identity-v1")))
	h.Write(f.IdentityKeys[0].ByteValue[:])
	h.Write(f.IdentityKeys[1].ByteValue[:])
	copy(f.MainAddress.ByteValue[:], h.Sum(nil))
	f.Account1.PublicKey.MainAddress, f.Account2.PublicKey.MainAddress = f.MainAddress, f.MainAddress
}

// writeV2File writes w as a version 2 file of before protocol 3G-1: old key
// ids and address, every ciphertext sealed to its place under version 2's
// domain.
func writeV2File(t *testing.T, w *Wallet) []byte {
	t.Helper()
	f := *w
	f.Accounts = maps.Clone(w.Accounts)
	asBefore3G1(&f)
	f.Version = fileVersionWithPlaces
	if err := f.eachCiphertext(func(p place, ct []byte) ([]byte, error) {
		plain, err := w.decrypt(ct)
		if err != nil {
			return nil, err
		}
		defer ZeroBytes(plain)
		return sealGCM(w.passwordBytes, plain, f.fieldAD(p))
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := json.MarshalIndent(&f, "", "    ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(walletFileOf(w), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return raw
}
