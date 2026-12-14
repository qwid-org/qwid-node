package wallet

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// heldSecrets is what a loaded wallet holds, by place: its address, live
// secret keys, every archived key, phrase and recovery root.
func heldSecrets(t *testing.T, w *Wallet) map[string]string {
	t.Helper()
	m := map[string]string{
		"address":   w.MainAddress.GetHex(),
		"account_1": hex.EncodeToString(w.Account1.secretKey.GetBytes()),
		"account_2": hex.EncodeToString(w.Account2.secretKey.GetBytes()),
	}
	for name, a := range w.Accounts {
		pt, err := w.decrypt(a.EncryptedSecretKey)
		if err != nil {
			t.Fatalf("archived %s key does not open: %v", name, err)
		}
		m["accounts "+name] = hex.EncodeToString(pt)
	}
	if len(w.EncryptedMnemonic) > 0 {
		words, err := w.GetMnemonicWords(true)
		if err != nil {
			t.Fatal(err)
		}
		m["phrase"] = words
	}
	if len(w.EncryptedRecoveryRoot) > 0 {
		root, err := w.fileRecoveryRoot()
		if err != nil {
			t.Fatal(err)
		}
		m["root"] = hex.EncodeToString(root)
	}
	return m
}

func preV2Copies(t *testing.T, w *Wallet) []string {
	t.Helper()
	m, err := filepath.Glob(walletFileOf(w) + ".pre-v3-*")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// A wallet file of the earlier format moves to version 2 on its first load
// with the password, once, keeping a copy of it as it was, and loads the same
// keys, phrase and root.
func TestV1WalletFileMovesToVersion2Once(t *testing.T) {
	for _, c := range []struct {
		name   string
		number uint8
		phrase bool
	}{{"phrase wallet", 240, true}, {"wallet with a recovery root", 241, false}} {
		t.Run(c.name, func(t *testing.T) {
			w := fieldBindingWallet(t, c.number, c.phrase, nil)
			before := heldSecrets(t, w)
			v1 := writeV1File(t, w, nil)
			if bytes.Contains(v1, []byte(`"version"`)) {
				t.Fatal("the fixture names a version (test is vacuous)")
			}
			loaded, err, panicked := loadNoPanic(w)
			if err != nil || panicked != nil {
				t.Fatalf("the version 1 file did not load: %v %v", err, panicked)
			}
			// Protocol 3G-1: the same two keys have new ids, so the address
			// moves, and the move is reported with the copy of the old file.
			m := loaded.AddressMigration()
			if m == nil || !m.KeyRule || m.New != w.MainAddress || m.New != loaded.MainAddress || m.Old == m.New || len(m.LeftOut) != 0 {
				t.Fatalf("the move to the new key ids is reported as %+v", m)
			}
			want := common.IdentityAddress(loaded.Account1.Address, loaded.Account2.Address)
			if loaded.MainAddress.ByteValue != want.ByteValue {
				t.Fatalf("address %s is not the identity %s of the two keys' new ids", loaded.MainAddress.GetHex(), want.GetHex())
			}
			if k, err := common.KeyID(loaded.SigName, loaded.Account1.PublicKey.GetBytes()); err != nil || k.ByteValue != loaded.Account1.Address.ByteValue {
				t.Fatalf("the primary key's id is not KeyID of its scheme and bytes: %v", err)
			}
			if f := walletFileAsStored(t, w); f.Version != walletFileVersion {
				t.Fatalf("the file is of version %d after the load", f.Version)
			}
			copies := preV2Copies(t, w)
			if len(copies) != 1 {
				t.Fatalf("want one pre-v3 copy, got %v", copies)
			}
			if kept, _ := os.ReadFile(copies[0]); !bytes.Equal(kept, v1) {
				t.Fatal("the pre-v3 copy is not the version 1 file")
			}
			if after := heldSecrets(t, loaded); !reflect.DeepEqual(after, before) {
				t.Fatalf("the move changed what the wallet holds:\n before %v\n after  %v", before, after)
			}
			again, err, panicked := loadNoPanic(w)
			if err != nil || panicked != nil {
				t.Fatalf("the version 2 file did not reload: %v %v", err, panicked)
			}
			if n := len(preV2Copies(t, w)); n != 1 {
				t.Fatalf("a second load made another pre-v3 copy (%d)", n)
			}
			if after := heldSecrets(t, again); !reflect.DeepEqual(after, before) {
				t.Fatal("the reload changed what the wallet holds")
			}
		})
	}
}

// The loader picks its path by the version field alone: a version 2 file
// relabelled as an earlier one, or stripped of its version, does not load
// (its ciphertexts open only at their places), and a version from a newer
// program is refused. Nothing is written.
func TestWalletFileVersionPicksThePath(t *testing.T) {
	w := fieldBindingWallet(t, 242, true, nil)
	orig, err := os.ReadFile(walletFileOf(w))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name    string
		version json.RawMessage // nil: no version field
		want    string
	}{
		{"relabelled as version 1", json.RawMessage("1"), ""},
		{"relabelled as version 0", json.RawMessage("0"), ""},
		{"version field removed", nil, ""},
		{"relabelled as version 2", json.RawMessage("2"), ""},
		{"version of a newer program", json.RawMessage("4"), "newer wallet program"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var doc map[string]json.RawMessage
			if err := json.Unmarshal(orig, &doc); err != nil {
				t.Fatal(err)
			}
			if string(doc["version"]) != "3" {
				t.Fatalf("the stored file has version %s", doc["version"])
			}
			delete(doc, "version")
			if c.version != nil {
				doc["version"] = c.version
			}
			edited, err := json.MarshalIndent(doc, "", "    ")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(walletFileOf(w), edited, 0600); err != nil {
				t.Fatal(err)
			}
			defer os.WriteFile(walletFileOf(w), orig, 0600)
			_, err, panicked := loadNoPanic(w)
			if panicked != nil {
				t.Fatalf("panic: %v", panicked)
			}
			if err == nil {
				t.Fatal("the file loads")
			}
			if c.want != "" && !strings.Contains(err.Error(), c.want) {
				t.Fatalf("refused, but not for its version: %v", err)
			}
			if now, _ := os.ReadFile(walletFileOf(w)); !bytes.Equal(now, edited) {
				t.Fatal("the refused load wrote the file")
			}
			if n := len(preV2Copies(t, w)); n != 0 {
				t.Fatalf("the refused load made %d pre-v3 copies", n)
			}
			t.Logf("refused: %v", err)
		})
	}
}

// What reads a wallet file without its password reads the same from the
// file before and after its move to version 2.
func TestPasswordlessReadersAgreeOnV1AndV2(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ew := EmptyWallet(243, common.SigName(), common.SigName2())
	w := &ew
	w.SetPassword("test-password-123")
	w.Iv = GenerateNewIv()
	mnemonic, err := NewMnemonic24()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SetMnemonic(mnemonic); err != nil {
		t.Fatal(err)
	}
	fillAccountsFromSeed(t, w)
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadJSON(243, "test-password-123", w.SigName, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	writeV1File(t, loaded, nil)
	type view struct {
		ID        WalletFileIdentity
		Sig, Sig2 string
		Local     []WalletPublicKeys
	}
	read := func() view {
		t.Helper()
		var v view
		if v.ID, err = IdentityAddressOfWalletFile(walletFileOf(w)); err != nil {
			t.Fatal(err)
		}
		if v.Sig, v.Sig2, err = StoredSchemesOfWallet(243); err != nil {
			t.Fatal(err)
		}
		if v.Local, err = LocalWalletPublicKeys(); err != nil || len(v.Local) != 1 {
			t.Fatalf("local wallets: %v %v", v.Local, err)
		}
		return v
	}
	v1 := read()
	if _, err := LoadJSON(243, "test-password-123", w.SigName, w.SigName2); err != nil {
		t.Fatal(err)
	}
	if f := walletFileAsStored(t, w); f.Version != walletFileVersion {
		t.Fatalf("the file is of version %d", f.Version)
	}
	if v2 := read(); !reflect.DeepEqual(v1, v2) {
		t.Fatalf("version 1 reads %+v, version 2 reads %+v", v1, v2)
	}
	if v1.ID.Address != w.MainAddress {
		t.Fatalf("the file reads as %s, the wallet is %s", v1.ID.Address.GetHex(), w.MainAddress.GetHex())
	}
}

// The move to version 2 carries no ciphertext the wallet key does not open:
// a phrase that does not open and an archived key under another key are left
// out - of the file and of the wallet in memory, so later writes succeed -
// kept in the pre-v3 copy, and reported with the address move.
func TestV1MoveLeavesOutWhatDoesNotOpen(t *testing.T) {
	w := fieldBindingWallet(t, 244, true, nil)
	otherKey := make([]byte, 32)
	if _, err := rand.Read(otherKey); err != nil {
		t.Fatal(err)
	}
	plain, err := w.decrypt(w.Accounts["MAYO-1"].EncryptedSecretKey)
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := sealGCM(otherKey, plain, nil)
	if err != nil {
		t.Fatal(err)
	}
	v1 := writeV1File(t, w, func(f *Wallet) {
		a := f.Accounts["MAYO-1"]
		a.EncryptedSecretKey = foreign
		f.Accounts["MAYO-1"] = a
		f.EncryptedMnemonic = []byte("this is not a valid AES-GCM ciphertext at all, on purpose")
	})
	loaded, err, panicked := loadNoPanic(w)
	if err != nil || panicked != nil {
		t.Fatalf("the version 1 file did not load: %v %v", err, panicked)
	}
	m := loaded.AddressMigration()
	if m == nil {
		t.Fatal("the move reports nothing it left out")
	}
	if want := []string{"recovery phrase", "archived MAYO-1 key"}; !slices.Equal(m.LeftOut, want) {
		t.Fatalf("left out %v, want %v", m.LeftOut, want)
	}
	// Protocol 3G-1: the address moves with the key ids, in the same report.
	if !m.KeyRule || m.Old == m.New || m.New != loaded.MainAddress || m.Backup != m.V2Backup {
		t.Fatalf("the address move is reported as %s -> %s (%q)", m.Old.GetHex(), m.New.GetHex(), m.Backup)
	}
	if kept, _ := os.ReadFile(m.V2Backup); !bytes.Equal(kept, v1) {
		t.Fatalf("the copy %q is not the version 1 file", m.V2Backup)
	}
	notice := m.Notice()
	if !strings.Contains(notice, "WALLET FILE UPDATED") || !strings.Contains(notice, m.V2Backup) ||
		!strings.Contains(notice, "archived MAYO-1 key") || !strings.Contains(notice, "ADDRESS CHANGED") {
		t.Fatalf("notice: %s", notice)
	}
	if loaded.HasSeed() || len(loaded.EncryptedMnemonic) != 0 {
		t.Fatal("the phrase that does not open is still in the wallet")
	}
	if _, ok := loaded.Accounts["MAYO-1"]; ok {
		t.Fatal("the archived key that does not open is still in the wallet")
	}
	if f := walletFileAsStored(t, w); len(f.EncryptedMnemonic) != 0 || f.Accounts["MAYO-1"].EncryptedSecretKey != nil {
		t.Fatal("the version 2 file carries what was left out")
	}
	acc, err := loaded.ArchivedAccount("ML-DSA-44", true)
	if err != nil || keyMakesItsOwnFile(acc, "ML-DSA-44", true) != nil {
		t.Fatalf("the archived key that opens was not carried: %v", err)
	}
	acc.signer.Clean()
	// Later writes of the wallet in memory.
	if err := loaded.ChangePasswordInPlace("test-password-123", "new-password-456"); err != nil {
		t.Fatalf("a write after the move failed: %v", err)
	}
	if err := loaded.StoreJSON(); err != nil {
		t.Fatalf("a second write after the move failed: %v", err)
	}
	if _, err := LoadJSONFromDir(w.HomePath, 244, "new-password-456", w.SigName, w.SigName2); err != nil {
		t.Fatalf("the rewritten file did not load: %v", err)
	}
}

// In a version 1 file a ciphertext is bound to nothing: one moved to another
// place opens there. The move to version 2 does not carry what does not read
// as its place, and a version 1 file whose live keys were exchanged is still
// refused.
func TestV1MoveLeavesOutMovedCiphertexts(t *testing.T) {
	phrase := fieldBindingWallet(t, 245, true, nil)
	file := fieldBindingWallet(t, 246, false, nil)
	sameKey := fieldBindingWallet(t, 247, true, phrase.KdfSalt)
	cases := []struct {
		name    string
		w       *Wallet
		move    func(f *Wallet)
		leftOut []string // nil: the load is refused
	}{
		{"phrase of another wallet under the same key", phrase, func(f *Wallet) {
			f.EncryptedMnemonic = sameKey.EncryptedMnemonic
		}, []string{"recovery phrase"}},
		{"phrase replaced by the spare key", phrase, func(f *Wallet) {
			f.EncryptedMnemonic = f.Account2.EncryptedSecretKey
		}, []string{"recovery phrase"}},
		{"two archived keys exchanged", phrase, func(f *Wallet) {
			a, b := f.Accounts["ML-DSA-44"], f.Accounts["MAYO-1"]
			a.EncryptedSecretKey, b.EncryptedSecretKey = b.EncryptedSecretKey, a.EncryptedSecretKey
			f.Accounts["ML-DSA-44"], f.Accounts["MAYO-1"] = a, b
		}, []string{"archived MAYO-1 key", "archived ML-DSA-44 key"}},
		{"archived key of another wallet under the same key", phrase, func(f *Wallet) {
			a := f.Accounts["ML-DSA-44"]
			a.EncryptedSecretKey = sameKey.Accounts["ML-DSA-44"].EncryptedSecretKey
			f.Accounts["ML-DSA-44"] = a
		}, []string{"archived ML-DSA-44 key"}},
		{"recovery root replaced by an archived key", file, func(f *Wallet) {
			f.EncryptedRecoveryRoot = f.Accounts["MAYO-1"].EncryptedSecretKey
		}, []string{"recovery root"}},
		{"primary and spare key exchanged", phrase, func(f *Wallet) {
			f.Account1.EncryptedSecretKey, f.Account2.EncryptedSecretKey = f.Account2.EncryptedSecretKey, f.Account1.EncryptedSecretKey
		}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			writeV1File(t, c.w, c.move)
			loaded, err, panicked := loadNoPanic(c.w)
			if panicked != nil {
				t.Fatalf("panic: %v", panicked)
			}
			if c.leftOut == nil {
				if err == nil {
					t.Fatal("the file loads")
				}
				t.Logf("refused: %v", err)
				return
			}
			if err != nil {
				t.Fatalf("the file did not load: %v", err)
			}
			m := loaded.AddressMigration()
			if m == nil || !slices.Equal(m.LeftOut, c.leftOut) {
				t.Fatalf("left out %+v, want %v", m, c.leftOut)
			}
			if _, err, _ := loadNoPanic(c.w); err != nil {
				t.Fatalf("the version 2 file did not reload: %v", err)
			}
			f := walletFileAsStored(t, c.w)
			for _, what := range c.leftOut {
				archived := strings.TrimSuffix(strings.TrimPrefix(what, "archived "), " key")
				if what == "recovery phrase" && len(f.EncryptedMnemonic) > 0 ||
					what == "recovery root" && len(f.EncryptedRecoveryRoot) > 0 ||
					archived != what && len(f.Accounts[archived].EncryptedSecretKey) > 0 {
					t.Fatalf("the version 2 file carries the %s it left out", what)
				}
			}
		})
	}
}

// A file from before the Argon2id salt and before identity addresses, with
// AES-CTR archived keys, moves through all three in one load: a copy before
// the identity move and one before version 2, both the file as it was, and
// the same keys after.
func TestSaltlessLegacyFileMovesToVersion2InOneLoad(t *testing.T) {
	const other = "Falcon-1024"
	w := newSeedTestWallet(t, 248)
	secrets := map[string][]byte{}
	accs := map[string]Account{}
	for _, name := range []string{w.SigName, w.SigName2, other} {
		acc, err := GenerateNewAccount(*w, name)
		if err != nil {
			t.Fatal(err)
		}
		secrets[name] = append([]byte(nil), acc.secretKey.GetBytes()...)
		acc.EncryptedSecretKey = legacyCiphertext(t, migrationPassword, w.Iv, secrets[name])
		accs[name] = acc
	}
	w.Account1, w.Account2 = accs[w.SigName], accs[w.SigName2]
	w.Accounts = maps.Clone(accs)
	w.MainAddress = w.Account1.Address
	w.KdfSalt = nil
	original := writeSingleKeyFile(t, w)
	if bytes.Contains(original, []byte(`"kdf_salt": "`)) || bytes.Contains(original, []byte(`"version"`)) {
		t.Fatal("the fixture has a kdf_salt or a version (test is vacuous)")
	}

	loaded, err := LoadJSONFromDir(w.HomePath, 248, migrationPassword, w.SigName, w.SigName2)
	if err != nil {
		t.Fatalf("the file did not load: %v", err)
	}
	m := loaded.AddressMigration()
	if m == nil || m.Old == m.New {
		t.Fatalf("no identity move reported: %+v", m)
	}
	copies := append(backupsOf(t, w), preV2Copies(t, w)...)
	if len(copies) != 2 {
		t.Fatalf("want a pre-identity and a pre-v3 copy, got %v", copies)
	}
	for _, c := range copies {
		if kept, _ := os.ReadFile(c); !bytes.Equal(kept, original) {
			t.Fatalf("the copy %s is not the original file", c)
		}
	}
	f := walletFileAsStored(t, w)
	if f.Version != walletFileVersion || len(f.KdfSalt) == 0 || zeroIdentityKeys(f.IdentityKeys) {
		t.Fatalf("the file is not a version 2 file with a salt and identity keys: version %d", f.Version)
	}
	again, err := LoadJSONFromDir(w.HomePath, 248, migrationPassword, w.SigName, w.SigName2)
	if err != nil {
		t.Fatalf("the moved file did not reload: %v", err)
	}
	if again.MainAddress != m.New {
		t.Fatal("the reload has another address")
	}
	for name, sk := range secrets {
		acc, err := again.ArchivedAccount(name, name == w.SigName)
		if err != nil {
			t.Fatalf("archived %s key lost: %v", name, err)
		}
		if !bytes.Equal(acc.secretKey.GetBytes(), sk) {
			t.Fatalf("archived %s key changed", name)
		}
		acc.signer.Clean()
	}
	if !bytes.Equal(again.Account1.secretKey.GetBytes(), secrets[w.SigName]) || !bytes.Equal(again.Account2.secretKey.GetBytes(), secrets[w.SigName2]) {
		t.Fatal("a live key changed")
	}
}

// The offline recovery-root patch writes only a version 2 file; an earlier
// file is moved by loading it first.
func TestMigrateFileRecoveryRefusesV1File(t *testing.T) {
	w := newSeedTestWallet(t, 249)
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatal(err)
	}
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	loaded, err, _ := loadNoPanic(w)
	if err != nil {
		t.Fatal(err)
	}
	v1 := writeV1File(t, loaded, nil)
	backup := filepath.Join(t.TempDir(), "wallet249.json")
	err = MigrateFileRecovery(walletFileOf(w), backup, "test-password-123")
	if err == nil || !strings.Contains(err.Error(), "current wallet software first") {
		t.Fatalf("a version 1 file was patched: %v", err)
	}
	if now, _ := os.ReadFile(walletFileOf(w)); !bytes.Equal(now, v1) {
		t.Fatal("the refused patch wrote the file")
	}
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Fatal("the refused patch made a backup")
	}
	if _, err, _ := loadNoPanic(w); err != nil {
		t.Fatal(err)
	}
	if err := MigrateFileRecovery(walletFileOf(w), backup, "test-password-123"); err != nil {
		t.Fatalf("the version 2 file was not patched: %v", err)
	}
	patched, err, _ := loadNoPanic(w)
	if err != nil {
		t.Fatalf("the patched file did not load: %v", err)
	}
	if _, err := patched.fileRecoveryRoot(); err != nil {
		t.Fatalf("the patched file has no root: %v", err)
	}
}

// A failed pre-v3 copy or a failed write of the moved file leaves the version
// 1 file as it was. A pre-v3 copy restored over the file moves again with a
// copy of its own, the first copy untouched.
func TestV1MoveFailsWholeAndRepeats(t *testing.T) {
	w := fieldBindingWallet(t, 239, true, nil)
	v1 := writeV1File(t, w, nil)
	for _, c := range []struct {
		name string
		hit  func(path string) bool
	}{
		{"the pre-v3 copy", func(path string) bool { return strings.Contains(filepath.Base(path), ".pre-v3-") }},
		{"the version 2 file", func(path string) bool { return path == walletFileOf(w) }},
	} {
		restore := setWriteHookForTest(func(path string) error {
			if c.hit(path) {
				return errors.New("disk full")
			}
			return nil
		})
		_, err, panicked := loadNoPanic(w)
		restore()
		if err == nil || panicked != nil {
			t.Fatalf("%s failed, yet the load went through: %v %v", c.name, err, panicked)
		}
		if now, _ := os.ReadFile(walletFileOf(w)); !bytes.Equal(now, v1) {
			t.Fatalf("%s failed and the version 1 file changed", c.name)
		}
	}
	for _, c := range preV2Copies(t, w) {
		os.Remove(c) // a copy the failed write left beside the file
	}
	if _, err, _ := loadNoPanic(w); err != nil {
		t.Fatal(err)
	}
	first := preV2Copies(t, w)
	if len(first) != 1 {
		t.Fatalf("want one pre-v3 copy, got %v", first)
	}
	if err := os.WriteFile(walletFileOf(w), v1, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err, _ := loadNoPanic(w); err != nil {
		t.Fatal(err)
	}
	copies := preV2Copies(t, w)
	if len(copies) != 2 {
		t.Fatalf("the second move kept no copy of its own: %v", copies)
	}
	for _, c := range copies {
		if kept, _ := os.ReadFile(c); !bytes.Equal(kept, v1) {
			t.Fatalf("the copy %s is not the version 1 file", c)
		}
	}
}

// A password change that meets an archived key the wallet key does not open
// leaves it out of the rewritten file; the pre-replace copy keeps it (the
// in-place variant: archive_persistence_test.go).
func TestChangePasswordLeavesUndecryptableArchiveEntryInCopy(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ew := EmptyWallet(238, common.SigName(), common.SigName2())
	w := &ew
	w.SetPassword("test-password-123")
	w.Iv = GenerateNewIv()
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatal(err)
	}
	retired, err := GenerateNewAccount(*w, "ML-DSA-44")
	if err != nil {
		t.Fatal(err)
	}
	w.setArchivedAccount("ML-DSA-44", retired)
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadJSON(238, "test-password-123", w.SigName, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	entry := loaded.Accounts["ML-DSA-44"]
	entry.EncryptedSecretKey = []byte("this is not a valid AES-GCM ciphertext at all, on purpose")
	loaded.Accounts["ML-DSA-44"] = entry
	if err := loaded.ChangePassword("test-password-123", "new-password-456"); err != nil {
		t.Fatalf("password change must not abort on one undecryptable archive entry: %v", err)
	}
	reopened, err := LoadJSON(238, "new-password-456", w.SigName, w.SigName2)
	if err != nil {
		t.Fatalf("wallet did not open with the new password: %v", err)
	}
	if _, ok := reopened.Accounts["ML-DSA-44"]; ok {
		t.Fatal("the undecryptable archive entry is still in the rewritten file")
	}
	copies, _ := filepath.Glob(walletFileOf(w) + ".pre-replace-*")
	if len(copies) != 1 {
		t.Fatalf("want one pre-replace copy, got %v", copies)
	}
	raw, _ := os.ReadFile(copies[0])
	var kept Wallet
	if err := json.Unmarshal(raw, &kept); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(kept.Accounts["ML-DSA-44"].PublicKey.GetBytes(), retired.PublicKey.GetBytes()) {
		t.Fatal("the pre-replace copy does not hold the archived ML-DSA-44 key")
	}
}

// Two password changes in one session, each made with the password the one
// before set: both succeed and the file opens with the last password. The
// same for a wallet changed in place (a website account).
func TestTwoPasswordChangesInOneSession(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ew := EmptyWallet(239, common.SigName(), common.SigName2())
	w := &ew
	w.SetPassword("test-password-123")
	w.Iv = GenerateNewIv()
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatal(err)
	}
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	inPlace := newSeedTestWallet(t, 240)
	if err := inPlace.GenerateIdentityAccounts(); err != nil {
		t.Fatal(err)
	}
	if err := inPlace.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	rotations := [][2]string{{"test-password-123", "second-password-456"}, {"second-password-456", "third-password-789"}}
	for _, r := range rotations {
		if err := w.ChangePassword(r[0], r[1]); err != nil {
			t.Fatalf("ChangePassword to %q: %v", r[1], err)
		}
		if err := inPlace.ChangePasswordInPlace(r[0], r[1]); err != nil {
			t.Fatalf("ChangePasswordInPlace to %q: %v", r[1], err)
		}
	}
	reopened, err := LoadJSON(239, "third-password-789", w.SigName, w.SigName2)
	if err != nil {
		t.Fatalf("the file does not open with the last password: %v", err)
	}
	reopenedInPlace, err := LoadJSONFromDir(inPlace.HomePath, 240, "third-password-789", inPlace.SigName, inPlace.SigName2)
	if err != nil {
		t.Fatalf("the file changed in place does not open with the last password: %v", err)
	}
	for _, pair := range [][2]*Wallet{{w, reopened}, {inPlace, reopenedInPlace}} {
		if !bytes.Equal(pair[0].Account1.PublicKey.GetBytes(), pair[1].Account1.PublicKey.GetBytes()) ||
			!bytes.Equal(pair[0].Account2.PublicKey.GetBytes(), pair[1].Account2.PublicKey.GetBytes()) {
			t.Fatal("the reopened file holds other keys")
		}
	}
}

// The phrase of a wallet file is read with its password and without a load,
// from either version, and nothing is written.
func TestMnemonicWordsOfFile(t *testing.T) {
	w := fieldBindingWallet(t, 237, true, nil)
	want, err := w.GetMnemonicWords(true)
	if err != nil {
		t.Fatal(err)
	}
	v2, _ := os.ReadFile(walletFileOf(w))
	v1 := writeV1File(t, w, nil)
	for name, data := range map[string][]byte{"version 1": v1, "version 2": v2} {
		got, err := MnemonicWordsOfFile(data, 237, "test-password-123")
		if err != nil || got != want {
			t.Fatalf("%s: phrase %q, %v", name, got, err)
		}
		if _, err := MnemonicWordsOfFile(data, 237, "wrong-password-1"); err == nil {
			t.Fatalf("%s: a wrong password read the phrase", name)
		}
	}
	if now, _ := os.ReadFile(walletFileOf(w)); !bytes.Equal(now, v1) {
		t.Fatal("reading the phrase wrote the file")
	}
	// While liboqs is refused the phrase cannot be checked: it is not shown.
	t.Cleanup(oqs.SetKnownAnswerFailureHookForTest(func(error) {}))
	restore := oqs.FailKnownAnswerForTest(common.SigName())
	defer restore()
	if err := oqs.EnsureSchemesInForce(common.SigName()); err == nil {
		t.Fatal("setup: liboqs is not refused")
	}
	for name, data := range map[string][]byte{"version 1": v1, "version 2": v2} {
		if got, err := MnemonicWordsOfFile(data, 237, "test-password-123"); err == nil || got != "" || !strings.Contains(err.Error(), "cannot check") {
			t.Fatalf("%s: shown while liboqs is refused: %q, %v", name, got, err)
		}
	}
}

// A wallet whose live keys were replaced by random ones beside its phrase, as
// resetWallet recreate did to a phrase wallet: the phrase derives only the
// archived keys. Neither file version shows it as the wallet's backup, and the
// move to version 2 still carries it - it restores those archived keys.
func TestPhraseOfReplacedKeysIsNotShown(t *testing.T) {
	w := fieldBindingWallet(t, 234, true, nil)
	phrase, err := w.GetMnemonicWords(true)
	if err != nil {
		t.Fatal(err)
	}
	acc1, err := GenerateNewAccount(*w, w.SigName)
	if err != nil {
		t.Fatal(err)
	}
	acc2, err := GenerateNewAccount(*w, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	w.Account1, w.Account2 = acc1, acc2
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	v2, _ := os.ReadFile(walletFileOf(w))
	v1 := writeV1File(t, w, nil)
	for name, data := range map[string][]byte{"version 1": v1, "version 2": v2} {
		if got, err := MnemonicWordsOfFile(data, 234, "test-password-123"); !errors.Is(err, ErrPhraseRestoresEarlierKeys) || got != "" {
			t.Fatalf("%s: the phrase of replaced keys was shown (%v)", name, err)
		}
	}
	moved, err, panicked := loadNoPanic(w)
	if err != nil || panicked != nil {
		t.Fatalf("load: %v %v", err, panicked)
	}
	if moved.Version != walletFileVersion {
		t.Fatalf("the file was not moved to version 2: %d", moved.Version)
	}
	if words, err := moved.GetMnemonicWords(true); err != nil || words != phrase {
		t.Fatalf("the move did not carry the phrase: %v", err)
	}
	if _, err := moved.BackupMnemonicWords(); !errors.Is(err, ErrPhraseRestoresEarlierKeys) {
		t.Fatalf("the loaded wallet shows the phrase of replaced keys (%v)", err)
	}
	if !bytes.Equal(moved.Account1.PublicKey.GetBytes(), acc1.PublicKey.GetBytes()) ||
		!bytes.Equal(moved.Account2.PublicKey.GetBytes(), acc2.PublicKey.GetBytes()) {
		t.Fatal("the move changed the live keys")
	}
	// The phrase must derive both live keys: one replaced is enough to refuse.
	for _, primary := range []bool{true, false} {
		one := fieldBindingWallet(t, 234, true, nil)
		name := one.SigName2
		if primary {
			name = one.SigName
		}
		acc, err := GenerateNewAccount(*one, name)
		if err != nil {
			t.Fatal(err)
		}
		if primary {
			one.Account1 = acc
		} else {
			one.Account2 = acc
		}
		if err := one.StoreJSON(); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(walletFileOf(one))
		if _, err := MnemonicWordsOfFile(data, 234, "test-password-123"); !errors.Is(err, ErrPhraseRestoresEarlierKeys) {
			t.Fatalf("%s key replaced: the phrase was shown (%v)", name, err)
		}
	}
}

// A write never puts a ciphertext the wallet key does not open into a
// version 2 file: it fails and the file stays as it was.
func TestStoreRefusesACiphertextThatDoesNotOpen(t *testing.T) {
	w := fieldBindingWallet(t, 236, true, nil)
	before, _ := os.ReadFile(walletFileOf(w))
	w.EncryptedMnemonic = []byte("this is not a valid AES-GCM ciphertext at all, on purpose")
	if err := w.StoreJSON(); err == nil {
		t.Fatal("a phrase the wallet key does not open was written")
	}
	if now, _ := os.ReadFile(walletFileOf(w)); !bytes.Equal(now, before) {
		t.Fatal("the refused write changed the file")
	}
}

// An archived key of a scheme this liboqs does not know (one the library
// dropped) cannot be judged: the move carries it while it opens, and the
// version 2 file loads and is written again with it.
func TestV1MoveCarriesAnArchivedKeyOfAnUnknownScheme(t *testing.T) {
	w := fieldBindingWallet(t, 235, true, nil)
	secret := make([]byte, 64)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	ct, err := w.encrypt(secret)
	if err != nil {
		t.Fatal(err)
	}
	const unknown = "Retired-Scheme-7"
	entry := w.Accounts["ML-DSA-44"]
	entry.EncryptedSecretKey = ct
	writeV1File(t, w, func(f *Wallet) { f.Accounts[unknown] = entry })
	loaded, err, panicked := loadNoPanic(w)
	if err != nil || panicked != nil {
		t.Fatalf("the version 1 file did not load: %v %v", err, panicked)
	}
	if m := loaded.AddressMigration(); m != nil && slices.Contains(m.LeftOut, "archived "+unknown+" key") {
		t.Fatalf("the key of an unknown scheme was left out: %v", m.LeftOut)
	}
	if f := walletFileAsStored(t, w); len(f.Accounts[unknown].EncryptedSecretKey) == 0 {
		t.Fatal("the version 2 file does not carry the key of an unknown scheme")
	}
	for range 2 {
		again, err, panicked := loadNoPanic(w)
		if err != nil || panicked != nil {
			t.Fatalf("the version 2 file did not load: %v %v", err, panicked)
		}
		got, err := again.decrypt(again.Accounts[unknown].EncryptedSecretKey)
		if err != nil || !bytes.Equal(got, secret) {
			t.Fatalf("the key of an unknown scheme reads %x, %v", got, err)
		}
		if err := again.StoreJSON(); err != nil {
			t.Fatalf("a write with the key of an unknown scheme failed: %v", err)
		}
	}
}

// Protocol 3G-1: a version 2 wallet file - old key ids, old address - opens
// under version 2's domain, moves to version 3 once with a pre-v3 copy, and
// holds the same secrets under the new ids and address. A version 2 file
// relabelled 3 does not open: its ciphertexts are sealed under another domain.
func TestV2WalletFileMovesToVersion3Once(t *testing.T) {
	w := fieldBindingWallet(t, 232, true, nil)
	before := heldSecrets(t, w)
	v2 := writeV2File(t, w)
	var asStored Wallet
	if err := json.Unmarshal(v2, &asStored); err != nil {
		t.Fatal(err)
	}
	if asStored.Version != 2 || asStored.MainAddress == w.MainAddress || asStored.Account1.PublicKey.Scheme != "" {
		t.Fatalf("the fixture is not a version 2 file of before 3G-1 (version %d)", asStored.Version)
	}
	// The password-less reader already gives the address the load will give.
	id, err := IdentityAddressOfWalletFile(walletFileOf(w))
	if err != nil || id.Address.ByteValue != w.MainAddress.ByteValue {
		t.Fatalf("password-less address of the version 2 file: %v %v, want %s", id.Address.GetHex(), err, w.MainAddress.GetHex())
	}
	loaded, err, panicked := loadNoPanic(w)
	if err != nil || panicked != nil {
		t.Fatalf("the version 2 file did not load: %v %v", err, panicked)
	}
	m := loaded.AddressMigration()
	if m == nil || !m.KeyRule || m.Old != asStored.MainAddress || m.New != w.MainAddress {
		t.Fatalf("the move is reported as %+v", m)
	}
	copies := preV2Copies(t, w)
	if len(copies) != 1 || m.Backup != copies[0] {
		t.Fatalf("want one pre-v3 copy named in the report, got %v and %q", copies, m.Backup)
	}
	if kept, _ := os.ReadFile(copies[0]); !bytes.Equal(kept, v2) {
		t.Fatal("the pre-v3 copy is not the version 2 file")
	}
	if f := walletFileAsStored(t, w); f.Version != 3 || f.Account1.PublicKey.Scheme != w.SigName || f.IdentityKeys != w.IdentityKeys {
		t.Fatalf("the stored file is version %d with scheme %q", f.Version, f.Account1.PublicKey.Scheme)
	}
	if after := heldSecrets(t, loaded); !reflect.DeepEqual(after, before) {
		t.Fatalf("the move changed what the wallet holds:\n before %v\n after  %v", before, after)
	}
	again, err, panicked := loadNoPanic(w)
	if err != nil || panicked != nil {
		t.Fatalf("the version 3 file did not reload: %v %v", err, panicked)
	}
	if again.AddressMigration() != nil || len(preV2Copies(t, w)) != 1 {
		t.Fatal("a second load moved the file again")
	}

	// Relabelled as version 3, the version 2 file is refused and untouched.
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(v2, &doc); err != nil {
		t.Fatal(err)
	}
	doc["version"] = json.RawMessage("3")
	relabelled, _ := json.MarshalIndent(doc, "", "    ")
	if err := os.WriteFile(walletFileOf(w), relabelled, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err, panicked := loadNoPanic(w); err == nil || panicked != nil {
		t.Fatalf("a version 2 file relabelled 3 loads: %v %v", err, panicked)
	}
	if now, _ := os.ReadFile(walletFileOf(w)); !bytes.Equal(now, relabelled) {
		t.Fatal("the refused load changed the file")
	}
}

// A version 2 file whose identity key is no key the file holds is refused,
// and nothing is written.
func TestV2FileWithAForeignIdentityKeyIsRefused(t *testing.T) {
	w := fieldBindingWallet(t, 231, true, nil)
	v2 := writeV2File(t, w)
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(v2, &doc); err != nil {
		t.Fatal(err)
	}
	var f Wallet
	if err := json.Unmarshal(v2, &f); err != nil {
		t.Fatal(err)
	}
	keys := f.IdentityKeys
	keys[1].ByteValue[0] ^= 1
	doc["identity_keys"], _ = json.Marshal(keys)
	edited, _ := json.MarshalIndent(doc, "", "    ")
	if err := os.WriteFile(walletFileOf(w), edited, 0600); err != nil {
		t.Fatal(err)
	}
	_, err, panicked := loadNoPanic(w)
	if err == nil || panicked != nil || !strings.Contains(err.Error(), "no key of its identity key") {
		t.Fatalf("want a refusal naming the identity key, got %v %v", err, panicked)
	}
	if now, _ := os.ReadFile(walletFileOf(w)); !bytes.Equal(now, edited) || len(preV2Copies(t, w)) != 0 {
		t.Fatal("the refused load wrote something")
	}
}

// A version 2 file's move to version 3 fails whole: when the pre-v3 copy or
// the write of the moved file fails, the load fails and the version 2 file
// is as it was - old key ids, old address - and the next load moves it.
func TestV2MoveFailsWholeAndRepeats(t *testing.T) {
	w := fieldBindingWallet(t, 230, true, nil)
	v2 := writeV2File(t, w)
	for _, c := range []struct {
		name string
		hit  func(path string) bool
	}{
		{"the pre-v3 copy", func(path string) bool { return strings.Contains(filepath.Base(path), ".pre-v3-") }},
		{"the version 3 file", func(path string) bool { return path == walletFileOf(w) }},
	} {
		restore := setWriteHookForTest(func(path string) error {
			if c.hit(path) {
				return errors.New("disk full")
			}
			return nil
		})
		_, err, panicked := loadNoPanic(w)
		restore()
		if err == nil || panicked != nil {
			t.Fatalf("%s failed, yet the load went through: %v %v", c.name, err, panicked)
		}
		if now, _ := os.ReadFile(walletFileOf(w)); !bytes.Equal(now, v2) {
			t.Fatalf("%s failed and the version 2 file changed", c.name)
		}
	}
	for _, c := range preV2Copies(t, w) {
		os.Remove(c)
	}
	loaded, err, _ := loadNoPanic(w)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.MainAddress != w.MainAddress || walletFileAsStored(t, w).Version != 3 {
		t.Fatal("the repeated load did not move the file to version 3 under its new address")
	}
}
