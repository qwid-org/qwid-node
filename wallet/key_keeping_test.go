package wallet

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Fix round 1, Important 1: a file from before the Argon2id salt keeps every
// archived key decryptable after its first load, the live schemes' archive
// entries and another scheme's alike.
func TestSaltlessLegacyArchiveKeysStayDecryptable(t *testing.T) {
	const other = "Falcon-1024"
	w := newSeedTestWallet(t, 250)
	acc1, err := GenerateNewAccount(*w, w.SigName)
	if err != nil {
		t.Fatal(err)
	}
	acc2, err := GenerateNewAccount(*w, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	acc3, err := GenerateNewAccount(*w, other)
	if err != nil {
		t.Fatal(err)
	}
	secrets := map[string][]byte{
		w.SigName:  append([]byte(nil), acc1.secretKey.GetBytes()...),
		w.SigName2: append([]byte(nil), acc2.secretKey.GetBytes()...),
		other:      append([]byte(nil), acc3.secretKey.GetBytes()...),
	}
	ctr := func(a Account, name string) Account {
		a.EncryptedSecretKey = legacyCiphertext(t, migrationPassword, w.Iv, secrets[name])
		return a
	}
	w.Account1, w.Account2 = ctr(acc1, w.SigName), ctr(acc2, w.SigName2)
	w.Accounts = map[string]Account{w.SigName: ctr(acc1, w.SigName), w.SigName2: ctr(acc2, w.SigName2), other: ctr(acc3, other)}
	w.MainAddress = acc1.Address
	w.KdfSalt = nil // a file from before the Argon2id migration
	original := writeSingleKeyFile(t, w)
	if bytes.Contains(original, []byte(`"kdf_salt": "`)) {
		t.Fatal("the fixture has a kdf_salt (test is vacuous)")
	}

	loaded, err := LoadJSONFromDir(w.HomePath, 250, migrationPassword, w.SigName, w.SigName2)
	if err != nil {
		t.Fatalf("the salt-less file did not load: %v", err)
	}
	if kept, _ := os.ReadFile(loaded.AddressMigration().Backup); !bytes.Equal(kept, original) {
		t.Fatal("the pre-migration copy is not the original file")
	}
	again, err := LoadJSONFromDir(w.HomePath, 250, migrationPassword, w.SigName, w.SigName2)
	if err != nil {
		t.Fatalf("the migrated file did not reload: %v", err)
	}
	for name, sk := range secrets {
		acc, err := again.ArchivedAccount(name, name == w.SigName)
		if err != nil {
			t.Fatalf("archived %s key lost after the salt migration: %v", name, err)
		}
		if !bytes.Equal(acc.secretKey.GetBytes(), sk) {
			t.Fatalf("archived %s key changed", name)
		}
	}
}

// An archive entry that does not open is not re-encrypted: it stays as it was
// in memory, and the move to file version 2 (carryV1) then leaves it out of
// the file, its pre-v2 copy keeping it.
func TestUndecryptableLegacyArchiveEntryIsNotReencrypted(t *testing.T) {
	w := &Wallet{Iv: bytes.Repeat([]byte{7}, 16), legacyKeys: true}
	w.SetPassword(migrationPassword)
	junk := bytes.Repeat([]byte{9}, 64)
	w.Accounts = map[string]Account{"X": {EncryptedSecretKey: junk}}
	w.reencryptLegacyArchive()
	if !bytes.Equal(w.Accounts["X"].EncryptedSecretKey, junk) {
		t.Fatal("an entry that does not open was changed")
	}
}

// Important 2 and the sweep: a write that replaces a file holding other keys
// keeps a copy first; a re-save of the same keys does not.
func TestStoreJSONKeepsACopyOfAFileWithOtherKeys(t *testing.T) {
	a := identityTestWallet(t, 251)
	if err := a.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	if a.ReplacedFileBackup() != "" {
		t.Fatal("a first write kept a copy of nothing")
	}
	if err := a.StoreJSON(); err != nil || a.ReplacedFileBackup() != "" {
		t.Fatalf("a re-save of the same keys kept a copy (%v)", err)
	}
	original, _ := os.ReadFile(walletFileOf(a))

	b := identityTestWallet(t, 251)
	b.HomePath = a.HomePath
	if err := b.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	kept, err := os.ReadFile(b.ReplacedFileBackup())
	if err != nil || !bytes.Equal(kept, original) {
		t.Fatalf("the replaced wallet's keys were not kept (%v)", err)
	}

	// The copy cannot be made: nothing is written.
	c := identityTestWallet(t, 251)
	c.HomePath = a.HomePath
	before, _ := os.ReadFile(walletFileOf(a))
	restore := setWriteHookForTest(func(path string) error {
		if strings.Contains(path, ".pre-replace-") {
			return errors.New("no room for the copy")
		}
		return nil
	})
	err = c.StoreJSON()
	restore()
	if err == nil {
		t.Fatal("replaced a wallet file without a copy")
	}
	if now, _ := os.ReadFile(walletFileOf(a)); !bytes.Equal(now, before) {
		t.Fatal("the wallet file changed although no copy was kept")
	}
}

// A restore from another phrase replaces the keys: the old file is kept.
func TestRestoreFromPhraseKeepsTheReplacedFile(t *testing.T) {
	w := identityTestWallet(t, 252)
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	original, _ := os.ReadFile(walletFileOf(w))
	m, err := NewMnemonic24()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.RestoreSecretKeyFromMnemonic(string(m), true); err != nil {
		t.Fatal(err)
	}
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	if kept, _ := os.ReadFile(w.ReplacedFileBackup()); !bytes.Equal(kept, original) {
		t.Fatal("the restore replaced the wallet file without a copy")
	}
}

// StoreJSONReplacing always keeps a copy of an existing file.
func TestStoreJSONReplacingAlwaysCopies(t *testing.T) {
	w := identityTestWallet(t, 253)
	if b, err := w.StoreJSONReplacing("pre-test"); err != nil || b != "" {
		t.Fatalf("copy of a missing file: %q %v", b, err)
	}
	original, _ := os.ReadFile(walletFileOf(w))
	b, err := w.StoreJSONReplacing("pre-test")
	if err != nil || !strings.Contains(b, ".pre-test-") {
		t.Fatalf("copy %q err %v", b, err)
	}
	if kept, _ := os.ReadFile(b); !bytes.Equal(kept, original) {
		t.Fatal("the copy is not the file it replaced")
	}
}

// Minor 4: LoadJSON writes back the file it read, whatever wallet_number the
// file states, and migrates it once.
func TestLoadJSONWritesTheFileItRead(t *testing.T) {
	w, _ := legacyPhraseWallet(t, 5)
	w.HomePath = EmptyWallet(5, w.SigName, w.SigName2).HomePath
	w.WalletNumber = 5
	writeLegacyFile(t, w)
	raw, _ := os.ReadFile(walletFileOf(w))
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["wallet_number"] = json.RawMessage("7")
	raw, _ = json.Marshal(doc)
	if err := os.WriteFile(walletFileOf(w), raw, 0600); err != nil {
		t.Fatal(err)
	}
	first, err := LoadJSON(5, migrationPassword, w.SigName, w.SigName2)
	if err != nil || first.AddressMigration() == nil {
		t.Fatalf("first load: %v", err)
	}
	if _, err := os.Stat(filepath.Join(w.HomePath, "wallet7.json")); err == nil {
		t.Fatal("the wallet was written to another file than the one read")
	}
	second, err := LoadJSON(5, migrationPassword, w.SigName, w.SigName2)
	if err != nil || second.AddressMigration() != nil {
		t.Fatalf("the migration ran again (%v)", err)
	}
}

// Minor 7: an archived key of the missing slot's scheme is the wallet's: it
// is used, never replaced; one that does not open stops the completion.
func TestCompleteIdentityKeysUsesTheArchivedKey(t *testing.T) {
	w, _ := legacyPhraseWallet(t, 254)
	archived := w.Account1
	spare := w.Account2.Address
	w.Account1 = EmptyAccount()
	w.Accounts = map[string]Account{w.SigName: archived, w.SigName2: w.Account2}
	w.EncryptedMnemonic = nil // the phrase would derive the same key: take it away
	w.MainAddress = spare
	writeSingleKeyFile(t, w)
	done, err := CompleteIdentityKeys(w.HomePath, 254, migrationPassword, w.SigName, w.SigName2, true)
	if err != nil {
		t.Fatal(err)
	}
	if done.Account1.Address.ByteValue != archived.Address.ByteValue {
		t.Fatal("a new key replaced the archived one")
	}

	v, _ := legacyPhraseWallet(t, 249)
	broken := v.Account1
	broken.EncryptedSecretKey = bytes.Repeat([]byte{9}, 64)
	v.Account1 = EmptyAccount()
	v.Accounts = map[string]Account{v.SigName: broken, v.SigName2: v.Account2}
	v.MainAddress = v.Account2.Address
	original := writeSingleKeyFile(t, v)
	if _, err := CompleteIdentityKeys(v.HomePath, 249, migrationPassword, v.SigName, v.SigName2, true); err == nil ||
		!strings.Contains(err.Error(), "does not open") {
		t.Fatalf("an undecryptable archived key was replaced: %v", err)
	}
	if now, _ := os.ReadFile(walletFileOf(v)); !bytes.Equal(now, original) {
		t.Fatal("a refused completion changed the file")
	}
}

// Minor 6: a refused write creates nothing, not even the wallet directory.
func TestRefusedStoreCreatesNoDirectory(t *testing.T) {
	w := identityTestWallet(t, 248)
	w.HomePath = "/nonexistent-qwid-guard-check/.qwid/wallet/248"
	before := len(guardViolations())
	if err := w.StoreJSON(); err == nil {
		t.Fatal("a write outside the temporary directory went through")
	}
	guardMu.Lock()
	guardOutside = guardOutside[:before]
	guardMu.Unlock()
	if _, err := os.Stat("/nonexistent-qwid-guard-check"); err == nil {
		t.Fatal("a refused write created a directory")
	}
}
