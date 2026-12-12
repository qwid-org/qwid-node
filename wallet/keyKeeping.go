package wallet

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/qwid-org/qwid-node/common"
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
// An entry that does not open is left exactly as it is, and named; the move
// to file version 2 then leaves it out of the file (carryV1).
func (w *Wallet) reencryptLegacyArchive() {
	for name, acc := range w.Accounts {
		if len(acc.secretKey.GetBytes()) > 0 || len(acc.EncryptedSecretKey) == 0 {
			continue // live: StoreJSON re-encrypts it from memory
		}
		pt, err := w.decrypt(acc.EncryptedSecretKey)
		if err != nil {
			logger.GetLogger().Printf("WARNING: archived %s key %s does not open with this password; the move to file version 2 leaves it out, its pre-v2 copy keeps it",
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
	ds, err := w.decryptSecretKey(acc.EncryptedSecretKey, sigName)
	if err != nil {
		return Account{}, fmt.Errorf("the archived %s key does not open with this password: %w", sigName, err)
	}
	var signer oqs.Signature
	if err := signer.Init(sigName, ds); err != nil {
		ZeroBytes(ds)
		return Account{}, fmt.Errorf("the archived %s key is not a %s key: %w", sigName, sigName, err)
	}
	if err := acc.secretKey.Init(ds, acc.Address, primary); err != nil {
		signer.Clean()
		return Account{}, err
	}
	acc.signer = signer
	return acc, nil
}

// decryptSecretKey opens a secret-key blob of the wallet file for scheme
// sigName (CRYPTOIMPL-07, LEDGER-23): every secret-key load from a file goes
// through it. A plaintext shorter than the scheme's secret key is a damaged
// (or edited) file - an error, never a slice past its end; a longer one is
// cut to the key, as the load always did.
func (w *Wallet) decryptSecretKey(blob []byte, sigName string) ([]byte, error) {
	ds, err := w.decrypt(blob)
	if err != nil {
		return nil, err
	}
	var s oqs.Signature
	if err := s.Init(sigName, nil); err != nil {
		ZeroBytes(ds)
		return nil, err
	}
	n := s.Details().LengthSecretKey
	s.Clean()
	if len(ds) < n {
		ZeroBytes(ds)
		return nil, fmt.Errorf("wallet file damaged: its %s secret key has %d bytes, not %d", sigName, len(ds), n)
	}
	ZeroBytes(ds[n:])
	return ds[:n:n], nil
}

// heldKeyMessage is what checkHeldKeys signs; never sent anywhere.
var heldKeyMessage = []byte("QWID wallet file key check")

// keyMakesItsOwnFile: acc's address is its public key's id, and its secret
// key signs what its public key verifies (raw liboqs, no pause or slot
// rules: a paused scheme's key is still the wallet's).
func keyMakesItsOwnFile(acc Account, sigName string, primary bool) error {
	if id, err := common.PubKeyToAddress(acc.PublicKey.GetBytes(), primary); err != nil || id.ByteValue != acc.Address.ByteValue {
		return fmt.Errorf("its %s key's address %s is not the id of its public key", sigName, acc.Address.GetHex())
	}
	sig, err := acc.signer.Sign(heldKeyMessage)
	if err != nil {
		return fmt.Errorf("its %s key does not sign: %w", sigName, err)
	}
	var v oqs.Signature
	if err := v.Init(sigName, nil); err != nil {
		return err
	}
	ok, _ := v.Verify(heldKeyMessage, sig, acc.PublicKey.GetBytes())
	v.Clean()
	if !ok {
		return fmt.Errorf("its %s secret key does not belong to the public key %s the file shows", sigName, common.HexPrefix(acc.PublicKey.GetHex(), 16))
	}
	return nil
}

// checkHeldKeys (CRYPTOIMPL-08): every live key makes its own file entry,
// and each identity key is a live or archived key that does. The address
// and public keys of a wallet file are plain JSON beside the ciphertexts:
// without this, a file rewritten with another identity's public side loads
// under the right password and presents that identity as its own. live1 is
// whether Account1 was unlocked (it may not be while the primary is paused).
func (w *Wallet) checkHeldKeys(live1 bool) error {
	refuse := func(err error) error {
		return fmt.Errorf("wallet %d: %v; the file was edited or damaged - restore it from a backup or its recovery phrase", w.WalletNumber, err)
	}
	type held struct {
		acc     Account
		name    string
		primary bool
	}
	var live []held
	if live1 {
		live = append(live, held{w.Account1, w.SigName, true})
	}
	live = append(live, held{w.Account2, w.SigName2, false})
	for _, h := range live {
		if err := keyMakesItsOwnFile(h.acc, h.name, h.primary); err != nil {
			return refuse(err)
		}
	}
	for i, id := range w.IdentityKeys {
		if id.ByteValue == ([common.AddressLength]byte{}) {
			continue // a legacy file before its migration; the live keys decide
		}
		found := false
		for _, h := range live {
			found = found || h.acc.Address.ByteValue == id.ByteValue
		}
		for name, a := range w.Accounts {
			if found {
				break
			}
			if a.Address.ByteValue != id.ByteValue {
				continue
			}
			acc, err := w.ArchivedAccount(name, i == 0)
			if err != nil {
				continue
			}
			found = keyMakesItsOwnFile(acc, name, i == 0) == nil
			acc.signer.Clean()
			acc.secretKey.Cleanse()
		}
		if !found {
			return refuse(fmt.Errorf("it holds no key of its identity key %s", id.GetHex()))
		}
	}
	return nil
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
