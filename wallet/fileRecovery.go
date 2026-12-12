package wallet

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/gofrs/flock"
)

// fileSchemeAccount retains archived identity keys when their scheme returns.
// Future schemes derive reproducibly from an independent signing domain so a
// pre-rotation file backup recovers the same replacement key.
func (w *Wallet) fileSchemeAccount(name string, primary bool) (Account, error) {
	if _, ok := w.Accounts[name]; ok {
		return w.ArchivedAccount(name, primary)
	}
	root, err := w.fileRecoveryRoot()
	if err != nil {
		return Account{}, err
	}
	defer ZeroBytes(root)
	mac := hmac.New(sha512.New, root)
	mac.Write([]byte("qwid-file-wallet-signing-seed-v1"))
	scratch := *w
	scratch.seed = mac.Sum(nil)
	defer ZeroBytes(scratch.seed)
	return GenerateNewAccountFromSeed(scratch, name, primary)
}

// MigrateFileRecovery operates offline, with all users of the wallet stopped.
// It writes and syncs a new, exclusively created backup before replacing the
// source. All existing wallet fields, including unknown fields, are retained.
func MigrateFileRecovery(path, backup, password string) error {
	// Resolve before locking: the lock belongs to the existing wallet inode.
	// A concurrent migration seeing the replacement will find its root already set.
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if err = checkWrite(path); err != nil {
		return err
	}
	if err = checkWrite(backup); err != nil {
		return err
	}
	lock := flock.New(path)
	locked, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !locked {
		return fmt.Errorf("another migration is using the wallet")
	}
	defer lock.Unlock()
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var w Wallet
	if err = json.Unmarshal(data, &w); err != nil {
		return err
	}
	// Only a file of version 2 is patched here: the root is sealed to its
	// place (fileFormat.go), and an earlier file is moved to version 2 by
	// loading it with the current wallet software.
	if len(w.KdfSalt) == 0 || w.Version != walletFileVersion {
		return fmt.Errorf("unlock and save this legacy wallet with the current wallet software first")
	}
	w.SetPassword(password)
	defer w.Wipe()
	// Authenticate the password against an existing signing key before
	// encrypting the root. A mistyped password must never create a new backup.
	spare := place{"account_2", w.SigName2, w.Account2.PublicKey.GetBytes()}
	secret, err := openGCM(w.passwordBytes, w.Account2.EncryptedSecretKey, w.fieldAD(spare))
	if err != nil || len(secret) == 0 {
		return fmt.Errorf("cannot unlock the wallet's spare key")
	}
	ZeroBytes(secret)
	if err = w.EnableFileRecovery(); err != nil {
		return err
	}
	root, err := w.fileRecoveryRoot()
	if err != nil {
		return err
	}
	sealed, err := sealGCM(w.passwordBytes, root, w.fieldAD(place{field: "encrypted_recovery_root"}))
	ZeroBytes(root)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(data, &fields); err != nil {
		return err
	}
	fields["encrypted_recovery_root"], err = json.Marshal(sealed)
	if err != nil {
		return err
	}
	updated, err := json.MarshalIndent(fields, "", "    ")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(backup, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(updated)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr != nil {
		_ = os.Remove(backup)
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	dir, err := os.Open(filepath.Dir(backup))
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = dir.Sync(); err != nil {
		return err
	}
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, current) {
		return fmt.Errorf("wallet changed during migration; original was left in place")
	}
	return atomicWriteFile(path, updated, 0600)
}
