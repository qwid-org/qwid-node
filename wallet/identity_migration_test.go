package wallet

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Stage 2B, design section 8: a wallet file from before identity addresses
// (no identity_keys) takes them from its two stored keys on its first load
// with the password, keeps a copy of the file it replaces, and tells the
// caller once that its address changed. Nothing it holds is dropped.

const migrationPassword = "test-password-123"

func walletFileOf(w *Wallet) string {
	return filepath.Join(w.HomePath, "wallet"+strconv.Itoa(int(w.WalletNumber))+".json")
}

// writeLegacyFile stores w and strips identity_keys from the file, as a
// wallet written before stage 2B looks; MainAddress stays whatever w had.
func writeLegacyFile(t *testing.T, w *Wallet) []byte {
	t.Helper()
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(walletFileOf(w))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc, "identity_keys")
	legacy, err := json.MarshalIndent(doc, "", "    ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(walletFileOf(w), legacy, 0600); err != nil {
		t.Fatal(err)
	}
	return legacy
}

// legacyPhraseWallet is a wallet as the generator wrote it before stage 2B:
// both keys from a phrase, the address the primary key's id.
func legacyPhraseWallet(t *testing.T, number uint8) (*Wallet, []byte) {
	t.Helper()
	w := newSeedTestWallet(t, number)
	mnemonic, err := NewMnemonic24()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SetMnemonic(mnemonic); err != nil {
		t.Fatal(err)
	}
	fillAccountsFromSeed(t, w)
	w.MainAddress = w.Account1.Address
	return w, mnemonic
}

func backupsOf(t *testing.T, w *Wallet) []string {
	t.Helper()
	m, err := filepath.Glob(walletFileOf(w) + ".pre-identity-*")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestLegacyWalletFileMigratesToIdentityAddress(t *testing.T) {
	w, mnemonic := legacyPhraseWallet(t, 230)
	oldAddr := w.MainAddress
	id1, id2 := w.Account1.Address, w.Account2.Address
	original := writeLegacyFile(t, w)
	var before Wallet
	if err := json.Unmarshal(original, &before); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadJSONFromDir(w.HomePath, 230, migrationPassword, w.SigName, w.SigName2)
	if err != nil {
		t.Fatalf("a legacy wallet file did not load: %v", err)
	}
	want := common.IdentityAddress(id1, id2)
	if loaded.IdentityKeys[0].ByteValue != id1.ByteValue || loaded.IdentityKeys[1].ByteValue != id2.ByteValue {
		t.Fatalf("identity keys %v, want the stored keys' ids", loaded.IdentityKeys)
	}
	if loaded.MainAddress.ByteValue != want.ByteValue {
		t.Fatalf("address %s, want the identity of the stored keys %s", loaded.MainAddress.GetHex(), want.GetHex())
	}
	if loaded.Account1.PublicKey.MainAddress.ByteValue != want.ByteValue || loaded.Account2.PublicKey.MainAddress.ByteValue != want.ByteValue {
		t.Fatal("the keys do not name the new identity")
	}

	m := loaded.AddressMigration()
	if m == nil || m.Old.ByteValue != oldAddr.ByteValue || m.New.ByteValue != want.ByteValue {
		t.Fatalf("migration report %+v, want %s -> %s", m, oldAddr.GetHex(), want.GetHex())
	}
	// The pre-migration file is kept, byte for byte, next to the wallet.
	if m.Backup == "" || filepath.Dir(m.Backup) != w.HomePath {
		t.Fatalf("backup %q not next to the wallet file", m.Backup)
	}
	kept, err := os.ReadFile(m.Backup)
	if err != nil || !bytes.Equal(kept, original) {
		t.Fatalf("the backup is not the pre-migration file (err %v)", err)
	}

	// Nothing dropped: both secret keys, the phrase and the archive survive.
	if !loaded.Check() || !loaded.Check2() {
		t.Fatal("a secret key was lost in the migration")
	}
	words, err := loaded.GetMnemonicWords(true)
	if err != nil || words != string(mnemonic) {
		t.Fatalf("the phrase was lost in the migration: %v", err)
	}
	for name := range before.Accounts {
		if _, ok := loaded.Accounts[name]; !ok {
			t.Fatalf("archived key %q was dropped", name)
		}
	}

	// The file on disk is migrated: the next load reports nothing.
	again, err := LoadJSONFromDir(w.HomePath, 230, migrationPassword, w.SigName, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	if again.AddressMigration() != nil {
		t.Fatal("the migration was reported a second time")
	}
	if again.MainAddress.ByteValue != want.ByteValue || again.IdentityKeys != loaded.IdentityKeys {
		t.Fatal("the reloaded wallet lost its identity")
	}
	if n := len(backupsOf(t, w)); n != 1 {
		t.Fatalf("%d backups after two loads, want 1", n)
	}
}

// A wallet file that never had a MainAddress (an old phrase-less file) takes
// the identity of its keys too.
func TestLegacyWalletWithoutAddressMigrates(t *testing.T) {
	w := newSeedTestWallet(t, 231)
	fillAccountsFromSeed(t, w)
	w.MainAddress = common.Address{}
	writeLegacyFile(t, w)
	loaded, err := LoadJSONFromDir(w.HomePath, 231, migrationPassword, w.SigName, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.MainAddress.ByteValue != common.IdentityAddress(w.Account1.Address, w.Account2.Address).ByteValue {
		t.Fatal("an address-less legacy wallet did not take its identity address")
	}
	if loaded.AddressMigration() == nil {
		t.Fatal("no migration reported")
	}
}

// Repeated migrations of the same file never overwrite an earlier copy.
func TestLegacyMigrationBackupsNeverOverwrite(t *testing.T) {
	w, _ := legacyPhraseWallet(t, 232)
	first := writeLegacyFile(t, w)
	if _, err := LoadJSONFromDir(w.HomePath, 232, migrationPassword, w.SigName, w.SigName2); err != nil {
		t.Fatal(err)
	}
	// The operator puts the old file back (from the backup) and starts again.
	second := writeLegacyFile(t, w)
	if _, err := LoadJSONFromDir(w.HomePath, 232, migrationPassword, w.SigName, w.SigName2); err != nil {
		t.Fatal(err)
	}
	bk := backupsOf(t, w)
	if len(bk) != 2 {
		t.Fatalf("backups %v, want two distinct copies", bk)
	}
	seen := map[string]bool{}
	for _, p := range bk {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		seen[string(b)] = true
	}
	if !seen[string(first)] || !seen[string(second)] {
		t.Fatal("a backup was overwritten")
	}
}

// A failed write leaves the original file as it was and fails the load.
func TestLegacyMigrationWriteFailureLeavesFileIntact(t *testing.T) {
	w, _ := legacyPhraseWallet(t, 233)
	original := writeLegacyFile(t, w)
	target := walletFileOf(w)
	restore := setWriteHookForTest(func(path string) error {
		if filepath.Base(path) == filepath.Base(target) {
			return errors.New("disk full")
		}
		return nil
	})
	_, err := LoadJSONFromDir(w.HomePath, 233, migrationPassword, w.SigName, w.SigName2)
	restore()
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("a failed migration write loaded: %v", err)
	}
	now, rerr := os.ReadFile(target)
	if rerr != nil || !bytes.Equal(now, original) {
		t.Fatal("a failed migration changed the wallet file")
	}

	// A backup that cannot be written stops the migration before the wallet
	// file is touched.
	restore = setWriteHookForTest(func(path string) error {
		if strings.Contains(path, ".pre-identity-") {
			return errors.New("backup refused")
		}
		return nil
	})
	_, err = LoadJSONFromDir(w.HomePath, 233, migrationPassword, w.SigName, w.SigName2)
	restore()
	if err == nil || !strings.Contains(err.Error(), "backup refused") {
		t.Fatalf("a migration without a backup loaded: %v", err)
	}
	if now, _ := os.ReadFile(target); !bytes.Equal(now, original) {
		t.Fatal("the wallet file changed although no backup was written")
	}
}

// A wrong password migrates nothing and writes nothing.
func TestLegacyMigrationNeedsThePassword(t *testing.T) {
	w, _ := legacyPhraseWallet(t, 234)
	original := writeLegacyFile(t, w)
	if _, err := LoadJSONFromDir(w.HomePath, 234, "a-wrong-password", w.SigName, w.SigName2); err == nil {
		t.Fatal("loaded with a wrong password")
	}
	if now, _ := os.ReadFile(walletFileOf(w)); !bytes.Equal(now, original) {
		t.Fatal("a failed load changed the wallet file")
	}
	if len(backupsOf(t, w)) != 0 {
		t.Fatal("a failed load left a backup")
	}
}

// Carried from review (b): the opening of a migrated wallet works.
func TestOpeningDataAfterMigration(t *testing.T) {
	w, _ := legacyPhraseWallet(t, 235)
	writeLegacyFile(t, w)
	loaded, err := LoadJSONFromDir(w.HomePath, 235, migrationPassword, w.SigName, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	key, partner, rec, err := loaded.OpeningData(false, true)
	if err != nil || rec == nil {
		t.Fatalf("a migrated wallet cannot open: %v", err)
	}
	if !common.ProvesIdentity(loaded.MainAddress, key.Address, partner) {
		t.Fatal("the migrated wallet's opening does not prove its address")
	}
}

// A file whose address is not the identity of its identity keys (edited by
// hand, or damaged) is refused, not silently repaired.
func TestWalletWhoseAddressIsNotItsIdentityIsRefused(t *testing.T) {
	w := identityTestWallet(t, 236)
	w.MainAddress.ByteValue[0] ^= 0xFF
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	original, _ := os.ReadFile(walletFileOf(w))
	_, err := LoadJSONFromDir(w.HomePath, 236, migrationPassword, w.SigName, w.SigName2)
	if err == nil || !strings.Contains(err.Error(), "identity") {
		t.Fatalf("a wallet whose address is not its identity loaded: %v", err)
	}
	if now, _ := os.ReadFile(walletFileOf(w)); !bytes.Equal(now, original) {
		t.Fatal("the refused wallet file was changed")
	}
}

// MainAddress is never recomputed after creation or migration: a voted
// scheme change - live path and load path - leaves the identity as it was.
func TestIdentityKeptAcrossSchemeChangeLivePath(t *testing.T) {
	w := identityTestWallet(t, 237)
	keys, addr := w.IdentityKeys, w.MainAddress
	// A running wallet was loaded from its file, whose write archived its
	// keys; the reload below needs the identity key held (CRYPTOIMPL-08).
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	withSchemeChangeTarget(t)
	if err := w.AddNewEncryptionToActiveWallet(schemeChangeTarget, true); err != nil {
		t.Fatal(err)
	}
	if w.IdentityKeys != keys || w.MainAddress.ByteValue != addr.ByteValue {
		t.Fatal("a scheme change moved the identity")
	}
	if w.Account1.Address.ByteValue == keys[0].ByteValue {
		t.Fatal("the scheme change did not replace the primary key (test is vacuous)")
	}
	if w.Account1.PublicKey.MainAddress.ByteValue != addr.ByteValue {
		t.Fatal("the new key does not name the identity")
	}
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadJSONFromDir(w.HomePath, 237, migrationPassword, schemeChangeTarget, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.IdentityKeys != keys || loaded.MainAddress.ByteValue != addr.ByteValue || loaded.AddressMigration() != nil {
		t.Fatal("reloading after a scheme change moved the identity")
	}
}

func TestIdentityKeptAcrossSchemeChangeLoadPath(t *testing.T) {
	w := identityTestWallet(t, 238)
	keys, addr := w.IdentityKeys, w.MainAddress
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	withSchemeChangeTarget(t)
	loaded, err := LoadJSONFromDir(w.HomePath, 238, migrationPassword, schemeChangeTarget, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Account1.Address.ByteValue == keys[0].ByteValue {
		t.Fatal("the load did not follow the scheme change (test is vacuous)")
	}
	if loaded.IdentityKeys != keys || loaded.MainAddress.ByteValue != addr.ByteValue || loaded.AddressMigration() != nil {
		t.Fatal("a scheme change on load moved the identity")
	}
}

// A legacy file loaded under schemes other than the ones it stores takes its
// identity from the keys the load ENDS with - the keys it signs with on this
// chain - not from the stored ones, whose identity it could never open
// (final review client I1). The file as it was is copied first and no key is
// lost: the stored keys stay in the file's key archive.
func TestLegacyMigrationTakesTheIdentityOfTheKeysItEndsWith(t *testing.T) {
	w, _ := legacyPhraseWallet(t, 239)
	oldScheme := w.SigName
	storedPrimary := w.Account1.PublicKey.GetBytes()
	id2 := w.Account2.Address
	original := writeLegacyFile(t, w)
	withSchemeChangeTarget(t)
	loaded, err := LoadJSONFromDir(w.HomePath, 239, migrationPassword, schemeChangeTarget, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(loaded.Account1.PublicKey.GetBytes(), storedPrimary) {
		t.Fatal("the load did not follow the scheme change (test is vacuous)")
	}
	want := common.IdentityAddress(loaded.Account1.Address, id2)
	if loaded.MainAddress.ByteValue != want.ByteValue ||
		loaded.IdentityKeys[0].ByteValue != loaded.Account1.Address.ByteValue || loaded.IdentityKeys[1].ByteValue != id2.ByteValue {
		t.Fatal("the migration did not take the identity of the keys the load ends with")
	}
	m := loaded.AddressMigration()
	if m == nil || m.New.ByteValue != want.ByteValue {
		t.Fatalf("migration report %+v, want the new identity %s", m, want.GetHex())
	}
	// The copy exists and is the file as it was.
	kept, err := os.ReadFile(m.Backup)
	if err != nil || !bytes.Equal(kept, original) {
		t.Fatalf("no byte-identical pre-identity copy (err %v)", err)
	}
	// No key lost: the stored primary key stays in the archive, in memory and
	// in the file written, and still opens.
	if a, ok := loaded.Accounts[oldScheme]; !ok || !bytes.Equal(a.PublicKey.GetBytes(), storedPrimary) {
		t.Fatal("the stored primary key left the key archive")
	}
	if _, err := loaded.ArchivedAccount(oldScheme, true); err != nil {
		t.Fatalf("the archived stored key does not open: %v", err)
	}
	var onDisk Wallet
	raw, _ := os.ReadFile(walletFileOf(w))
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatal(err)
	}
	if a, ok := onDisk.Accounts[oldScheme]; !ok || !bytes.Equal(a.PublicKey.GetBytes(), storedPrimary) {
		t.Fatal("the written file no longer holds the stored primary key")
	}
}

// A phrase-less legacy file under schemes it holds no key of cannot produce
// both keys of the chain's schemes: it is neither migrated nor rewritten, and
// the error names the two ways forward.
func TestLegacyPhraselessWalletOfOtherSchemesIsLeftUntouched(t *testing.T) {
	w := newSeedTestWallet(t, 242)
	fillAccountsFromSeed(t, w) // no phrase: random keys
	if w.HasSeed() {
		t.Fatal("setup: the wallet has a phrase")
	}
	w.MainAddress = w.Account1.Address
	original := writeLegacyFile(t, w)
	withSchemeChangeTarget(t)
	_, err := LoadJSONFromDir(w.HomePath, 242, migrationPassword, schemeChangeTarget, w.SigName2)
	if err == nil {
		t.Fatal("a phrase-less legacy wallet loaded without a key of the chain's primary scheme")
	}
	for _, want := range []string{"generateNewWallet", "resetWallet recreate"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the error does not name %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "created with") {
		t.Fatalf("the error gives advice that cannot be followed on a new chain: %v", err)
	}
	if now, _ := os.ReadFile(walletFileOf(w)); !bytes.Equal(now, original) {
		t.Fatal("the refused wallet file was changed")
	}
	if b := backupsOf(t, w); len(b) != 0 {
		t.Fatalf("a refused load left copies: %v", b)
	}
}

// A legacy wallet with ONE key cannot form an identity: the load refuses
// with what to do, writes nothing, and invents no key.
func TestSingleKeyLegacyWalletIsRefused(t *testing.T) {
	w, _ := legacyPhraseWallet(t, 240)
	w.Account1 = EmptyAccount()
	delete(w.Accounts, w.SigName)
	w.MainAddress = w.Account2.Address
	// StoreJSON needs a primary secret key; write the file by hand.
	original := writeSingleKeyFile(t, w)
	_, err := LoadJSONFromDir(w.HomePath, 240, migrationPassword, w.SigName, w.SigName2)
	if !errors.Is(err, ErrWalletMissingKey) {
		t.Fatalf("a one-key wallet loaded or failed otherwise: %v", err)
	}
	if !strings.Contains(err.Error(), "resetWallet complete") {
		t.Fatalf("the refusal does not say what to do: %v", err)
	}
	if now, _ := os.ReadFile(walletFileOf(w)); !bytes.Equal(now, original) {
		t.Fatal("the refused wallet file was changed")
	}
}

func writeSingleKeyFile(t *testing.T, w *Wallet) []byte {
	t.Helper()
	raw, err := json.MarshalIndent(w, "", "    ")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc, "identity_keys")
	raw, err = json.MarshalIndent(doc, "", "    ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(w.HomePath, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(walletFileOf(w), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return raw
}

// The explicit step: a phrase wallet's missing key comes from its phrase.
func TestCompleteIdentityKeysFromPhrase(t *testing.T) {
	w, _ := legacyPhraseWallet(t, 241)
	wantPrimary := w.Account1.Address
	spare := w.Account2.Address
	w.Account1 = EmptyAccount()
	delete(w.Accounts, w.SigName)
	w.MainAddress = spare
	original := writeSingleKeyFile(t, w)

	// A wrong password writes nothing.
	if _, err := CompleteIdentityKeys(w.HomePath, 241, "a-wrong-password", w.SigName, w.SigName2, false); err == nil {
		t.Fatal("completed with a wrong password")
	}
	if now, _ := os.ReadFile(walletFileOf(w)); !bytes.Equal(now, original) {
		t.Fatal("a refused completion changed the file")
	}

	done, err := CompleteIdentityKeys(w.HomePath, 241, migrationPassword, w.SigName, w.SigName2, false)
	if err != nil {
		t.Fatal(err)
	}
	if done.Account1.Address.ByteValue != wantPrimary.ByteValue {
		t.Fatal("the missing key is not the one the phrase derives")
	}
	if done.MainAddress.ByteValue != common.IdentityAddress(wantPrimary, spare).ByteValue {
		t.Fatal("the completed wallet is not on the identity of its two keys")
	}
	m := done.AddressMigration()
	if m == nil || m.Old.ByteValue != spare.ByteValue {
		t.Fatalf("migration report %+v", m)
	}
	if kept, _ := os.ReadFile(m.Backup); !bytes.Equal(kept, original) {
		t.Fatal("the one-key file was not kept")
	}
	if _, err := LoadJSONFromDir(w.HomePath, 241, migrationPassword, w.SigName, w.SigName2); err != nil {
		t.Fatalf("the completed wallet does not load: %v", err)
	}
}

// A phrase-less wallet gets a random key only when the caller confirmed it.
func TestCompleteIdentityKeysWithoutPhraseNeedsConfirmation(t *testing.T) {
	w := newSeedTestWallet(t, 242)
	acc2, err := GenerateNewAccount(*w, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	w.Account2 = acc2
	w.MainAddress = acc2.Address
	original := writeSingleKeyFile(t, w)
	_, err = CompleteIdentityKeys(w.HomePath, 242, migrationPassword, w.SigName, w.SigName2, false)
	if err == nil || !strings.Contains(err.Error(), "no recovery phrase") {
		t.Fatalf("a random key without confirmation: %v", err)
	}
	if now, _ := os.ReadFile(walletFileOf(w)); !bytes.Equal(now, original) {
		t.Fatal("an unconfirmed completion changed the file")
	}
	done, err := CompleteIdentityKeys(w.HomePath, 242, migrationPassword, w.SigName, w.SigName2, true)
	if err != nil {
		t.Fatal(err)
	}
	if done.Account2.Address.ByteValue != acc2.Address.ByteValue || !done.Check() || !done.Check2() {
		t.Fatal("the completion lost or replaced the stored key")
	}
	if done.MainAddress.ByteValue != common.IdentityAddress(done.Account1.Address, acc2.Address).ByteValue {
		t.Fatal("not on the identity of its two keys")
	}
	if len(backupsOf(t, w)) != 1 {
		t.Fatal("no copy of the one-key file was kept")
	}
}

// Completing a wallet that has both keys is refused: there is nothing to add.
func TestCompleteIdentityKeysRefusesACompleteWallet(t *testing.T) {
	w := identityTestWallet(t, 243)
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	if _, err := CompleteIdentityKeys(w.HomePath, 243, migrationPassword, w.SigName, w.SigName2, true); err == nil {
		t.Fatal("completed a wallet that has both keys")
	}
}

// Every creation path generates both keys, whatever is paused.
func TestGenerateIdentityAccountsWithPrimaryPaused(t *testing.T) {
	sig, pub, priv, sl := common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength()
	common.SetEncryption(sig, pub, priv, sl, true, true)
	t.Cleanup(func() { common.SetEncryption(sig, pub, priv, sl, false, true) })
	if !common.IsPaused() {
		t.Fatal("the primary is not paused (test is vacuous)")
	}
	for _, phrase := range []bool{false, true} {
		w := newSeedTestWallet(t, 244)
		if phrase {
			m, err := NewMnemonic24()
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
		if len(w.Account1.PublicKey.GetBytes()) == 0 || len(w.Account2.PublicKey.GetBytes()) == 0 || !w.Check() || !w.Check2() {
			t.Fatalf("phrase %v: a key is missing", phrase)
		}
		if w.MainAddress.ByteValue != common.IdentityAddress(w.Account1.Address, w.Account2.Address).ByteValue {
			t.Fatalf("phrase %v: not on the identity of its keys", phrase)
		}
	}
}

// The node's RPC reads other local wallets' addresses without a password; a
// legacy file reports the address its migration will give it.
func TestLocalWalletAddressOfLegacyFileIsItsIdentity(t *testing.T) {
	root := t.TempDir()
	w, _ := legacyPhraseWallet(t, 7)
	w.HomePath = filepath.Join(root, "7")
	writeLegacyFile(t, w)
	keys, err := LocalWalletPublicKeysFromDir(root)
	if err != nil || len(keys) != 1 {
		t.Fatalf("keys %v err %v", keys, err)
	}
	if keys[0].MainAddress.ByteValue != common.IdentityAddress(w.Account1.Address, w.Account2.Address).ByteValue {
		t.Fatal("a legacy file's address is not reported as its identity")
	}
	id, err := IdentityAddressOfWalletFile(walletFileOf(w))
	if err != nil || id.Address.ByteValue != keys[0].MainAddress.ByteValue || !id.Legacy ||
		id.SigName != w.SigName || id.SigName2 != w.SigName2 {
		t.Fatalf("IdentityAddressOfWalletFile: %+v %v", id, err)
	}
	if id.AddressMayChangeUnder(w.SigName, w.SigName2) || !id.AddressMayChangeUnder("Falcon-512", w.SigName2) {
		t.Fatal("AddressMayChangeUnder does not follow the scheme names")
	}
}

// Stage 2C task 1, M-3: a wrong password on a legacy phrase wallet under
// changed schemes cannot decrypt its phrase. The load must say so - not that
// the wallet has no phrase, pointing at the destructive resetWallet - and
// write nothing.
func TestLegacyPhraseWalletWithAWrongPasswordSaysSo(t *testing.T) {
	w, _ := legacyPhraseWallet(t, 243)
	original := writeLegacyFile(t, w)
	withSchemeChangeTarget(t)
	_, err := LoadJSONFromDir(w.HomePath, 243, migrationPassword+"-wrong", schemeChangeTarget, w.SigName2)
	if err == nil {
		t.Fatal("a wrong password loaded the wallet")
	}
	if strings.Contains(err.Error(), "resetWallet") || !strings.Contains(err.Error(), "wrong password") {
		t.Fatalf("the error does not name the wrong password, or points at resetWallet: %v", err)
	}
	if now, _ := os.ReadFile(walletFileOf(w)); !bytes.Equal(now, original) {
		t.Fatal("the wallet file was changed")
	}
	if b := backupsOf(t, w); len(b) != 0 {
		t.Fatalf("a refused load left copies: %v", b)
	}
}
