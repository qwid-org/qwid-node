package wallet

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
)

// A wallet file is someone's only copy of post-quantum secret keys. The
// helpers here keep every key a file holds: through the salt migration of a
// pre-Argon2id file, and through any write that replaces the file with
// different keys.

// reencryptLegacyArchive re-encrypts, under the wallet's current (Argon2id)
// key, every archived key that is not live in memory and whose ciphertext
// opens under the legacy scheme. Called while legacyKeys is still true, on
// the first load of a file without kdf_salt; StoreJSON then writes them out.
// An entry that does not open is left exactly as it is, and named.
func (w *Wallet) reencryptLegacyArchive() {
	for name, acc := range w.Accounts {
		if len(acc.secretKey.GetBytes()) > 0 || len(acc.EncryptedSecretKey) == 0 {
			continue // live: StoreJSON re-encrypts it from memory
		}
		pt, err := w.decrypt(acc.EncryptedSecretKey)
		if err != nil {
			logger.GetLogger().Printf("WARNING: archived %s key %s does not open with this password; it is kept in the file as it was",
				name, acc.Address.GetHex())
			continue
		}
		se, err := w.encrypt(pt)
		ZeroBytes(pt)
		if err != nil {
			logger.GetLogger().Printf("WARNING: archived %s key could not be re-encrypted (%v); it is kept as it was", name, err)
			continue
		}
		acc.EncryptedSecretKey = se
		w.Accounts[name] = acc
	}
}

// ArchivedAccount is the archived key of scheme sigName, unlocked: its
// secret key decrypted and its signer ready, in the role primary. An error
// when the archive has no entry for the scheme or its key does not open.
func (w *Wallet) ArchivedAccount(sigName string, primary bool) (Account, error) {
	acc, ok := w.Accounts[sigName]
	if !ok || len(acc.EncryptedSecretKey) == 0 {
		return Account{}, fmt.Errorf("the wallet's key archive holds no %s key", sigName)
	}
	ds, err := w.decrypt(acc.EncryptedSecretKey)
	if err != nil {
		return Account{}, fmt.Errorf("the archived %s key does not open with this password: %w", sigName, err)
	}
	var signer oqs.Signature
	if err := signer.Init(sigName, ds); err != nil {
		ZeroBytes(ds)
		return Account{}, fmt.Errorf("the archived %s key is not a %s key: %w", sigName, sigName, err)
	}
	if n := signer.Details().LengthSecretKey; len(ds) > n {
		ds = ds[:n]
		signer.Clean()
		if err := signer.Init(sigName, ds); err != nil {
			return Account{}, err
		}
	}
	if err := acc.secretKey.Init(ds, acc.Address, primary); err != nil {
		signer.Clean()
		return Account{}, err
	}
	acc.signer = signer
	return acc, nil
}

// fileKeys is what a wallet file holds that must never be dropped silently:
// its public keys (live and archived) and whether it has a recovery phrase.
type fileKeys struct {
	EncryptedRecoveryRoot []byte `json:"encrypted_recovery_root"`
	EncryptedMnemonic     []byte `json:"encrypted_mnemonic"`
	Account1              struct {
		PublicKey struct {
			ByteValue []byte `json:"byte_value"`
		} `json:"public_key"`
	} `json:"account_1"`
	Account2 struct {
		PublicKey struct {
			ByteValue []byte `json:"byte_value"`
		} `json:"public_key"`
	} `json:"account_2"`
	Accounts map[string]struct {
		PublicKey struct {
			ByteValue []byte `json:"byte_value"`
		} `json:"public_key"`
	} `json:"accounts"`
}

// dropsKeys reports whether writing w over a file holding old loses a key
// or the phrase. It compares PUBLIC keys only (live and archived): it does
// not look at secret keys, kdf parameters or any other field. Content that is
// not a wallet JSON counts as losing something, so it is copied first.
func dropsKeys(old []byte, w *Wallet) bool {
	var f fileKeys
	if err := json.Unmarshal(old, &f); err != nil {
		return true
	}
	have := map[string]bool{}
	add := func(b []byte) {
		if len(b) > 0 {
			have[hex.EncodeToString(b)] = true
		}
	}
	add(w.Account1.PublicKey.GetBytes())
	add(w.Account2.PublicKey.GetBytes())
	for _, a := range w.Accounts {
		add(a.PublicKey.GetBytes())
	}
	missing := func(b []byte) bool { return len(b) > 0 && !have[hex.EncodeToString(b)] }
	if missing(f.Account1.PublicKey.ByteValue) || missing(f.Account2.PublicKey.ByteValue) {
		return true
	}
	for _, a := range f.Accounts {
		if missing(a.PublicKey.ByteValue) {
			return true
		}
	}
	return len(f.EncryptedMnemonic) > 0 && len(w.EncryptedMnemonic) == 0 || len(f.EncryptedRecoveryRoot) > 0 && len(w.EncryptedRecoveryRoot) == 0
}

// backupBeforeReplacing keeps a copy of the file at path before w replaces
// it: always when always is set, otherwise when the file holds a key or a
// phrase w lacks. It returns the copy's path, "" when none was needed. A file
// that exists but cannot be READ blocks the write (error, nothing written):
// without seeing it nobody can say it is safe to replace.
func backupBeforeReplacing(path string, w *Wallet, label string, always bool) (string, error) {
	old, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("reading the wallet file it would replace: %w", err)
	}
	if !always && !dropsKeys(old, w) {
		return "", nil
	}
	b, err := backupWalletFile(path, label)
	if err != nil {
		return "", fmt.Errorf("the wallet file holds keys the new content does not, and no copy of it could be kept; nothing was written: %w", err)
	}
	logger.GetLogger().Println("kept a copy of the replaced wallet file at", b)
	return b, nil
}
