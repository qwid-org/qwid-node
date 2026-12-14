package wallet

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/qwid-org/qwid-node/crypto/blake2b"
	"maps"
	"slices"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// Wallet file version 2. Every ciphertext of the file - a secret key, the
// recovery phrase, the recovery root - is sealed with AES-GCM under
// associated data naming its place (fieldAD), so a ciphertext moved to
// another place of the file, or into it from another file under the same
// password key, does not open there and the load refuses the file. In memory
// a wallet keeps its ciphertexts in the earlier form (no associated data):
// storeJSON seals them as it writes (sealedFile) and the load of a version 2
// file opens them (openFile). The loader picks its path by the version field
// alone and never tries both: a version 2 ciphertext does not open without
// its associated data, so a version 2 file relabelled as an earlier one is
// refused. An earlier file moves to version 2 on its first load with the
// password, keeping a pre-v2 copy (loadWalletFromStruct).
//
// Version 3 (protocol 3G-1) holds key ids and an address made by the rule
// that names a key's scheme (common.KeyID, QWID-identity-v2); its
// ciphertexts are sealed under their own domain. A version 2 file opens under
// version 2's domain, is given its new key ids and address (reidentify) and
// is written as version 3, keeping a pre-v3 copy.
const walletFileVersion = 3

// fileVersionWithPlaces is the first version whose ciphertexts are sealed to
// their places.
const fileVersionWithPlaces = 2

const (
	fieldADDomainV2 = "QWID-wallet-field-v2"
	fieldADDomain   = "QWID-wallet-field-v3"
)

// fileKeyTag binds a ciphertext to its public key inside a wallet file:
// BLAKE2b-160 of the key bytes. It is a tag of the file format, not a key id
// of the chain (before protocol 3G-1 the two were the same value, which is
// how a version 2 file's identity keys are found again: reidentify).
func fileKeyTag(pub []byte) (id [common.AddressLength]byte) {
	h, err := blake2b.New160(nil)
	if err != nil {
		return id // only for an over-long MAC key; nil is none
	}
	h.Write(pub)
	copy(id[:], h.Sum(nil))
	return id
}

// place is where a ciphertext sits in a wallet file.
type place struct {
	field  string // account_1, account_2, accounts, encrypted_mnemonic or encrypted_recovery_root
	scheme string // a key's scheme; "" for the phrase and the root
	pub    []byte // a key's public key; nil for the phrase and the root
}

func (p place) String() string {
	if p.scheme == "" {
		return p.field
	}
	return p.field + " " + p.scheme + " key"
}

// fieldAD = LB(domain) ‖ LB(field) ‖ LB(scheme) ‖ key id (20) ‖ identity (20):
// the key id of the place's public key (the same in either slot; zero for the
// phrase and the root) and the wallet's main address.
func (w *Wallet) fieldAD(p place) []byte {
	var id [common.AddressLength]byte
	if len(p.pub) > 0 {
		id = fileKeyTag(p.pub)
	}
	domain := fieldADDomain
	if w.Version == fileVersionWithPlaces {
		domain = fieldADDomainV2
	}
	ad := common.BytesToLenAndBytes([]byte(domain))
	ad = append(ad, common.BytesToLenAndBytes([]byte(p.field))...)
	ad = append(ad, common.BytesToLenAndBytes([]byte(p.scheme))...)
	ad = append(ad, id[:]...)
	return append(ad, w.MainAddress.ByteValue[:]...)
}

// eachCiphertext replaces every non-empty ciphertext of w by what f makes of
// it at its place.
func (w *Wallet) eachCiphertext(f func(p place, ct []byte) ([]byte, error)) error {
	set := func(p place, ct *[]byte) error {
		if len(*ct) == 0 {
			return nil
		}
		out, err := f(p, *ct)
		if err == nil {
			*ct = out
		}
		return err
	}
	if err := set(place{field: "encrypted_mnemonic"}, &w.EncryptedMnemonic); err != nil {
		return err
	}
	if err := set(place{field: "encrypted_recovery_root"}, &w.EncryptedRecoveryRoot); err != nil {
		return err
	}
	if err := set(place{"account_1", w.SigName, w.Account1.PublicKey.GetBytes()}, &w.Account1.EncryptedSecretKey); err != nil {
		return err
	}
	if err := set(place{"account_2", w.SigName2, w.Account2.PublicKey.GetBytes()}, &w.Account2.EncryptedSecretKey); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(w.Accounts)) {
		a := w.Accounts[name]
		if err := set(place{"accounts", name, a.PublicKey.GetBytes()}, &a.EncryptedSecretKey); err != nil {
			return err
		}
		w.Accounts[name] = a
	}
	return nil
}

// sealedFile is w as its file holds it: version 2, every ciphertext opened
// under the wallet key and sealed to its place. One that does not open stops
// the write: the file never holds a ciphertext nothing can open.
func (w *Wallet) sealedFile() (*Wallet, error) {
	f := *w
	f.Version = walletFileVersion
	f.Accounts = maps.Clone(w.Accounts)
	err := f.eachCiphertext(func(p place, ct []byte) ([]byte, error) {
		plain, err := w.decrypt(ct)
		if err != nil {
			return nil, fmt.Errorf("wallet %d: its %s does not open under the wallet key; nothing was written", w.WalletNumber, p)
		}
		defer ZeroBytes(plain)
		return sealGCM(w.passwordBytes, plain, f.fieldAD(p))
	})
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// openFile turns the sealed ciphertexts of a version 2 file into the
// in-memory form. Every one must open at its place: when none opens the
// password is wrong; when one does not while another does, the file was
// edited or damaged.
func (w *Wallet) openFile() error {
	opened := 0
	var bad *place
	err := w.eachCiphertext(func(p place, ct []byte) ([]byte, error) {
		plain, err := openGCM(w.passwordBytes, ct, w.fieldAD(p))
		if err != nil {
			if bad == nil {
				bad = &p
			}
			return ct, nil
		}
		opened++
		defer ZeroBytes(plain)
		return w.encrypt(plain)
	})
	switch {
	case err != nil:
		return err
	case bad == nil:
		return nil
	case opened == 0:
		return fmt.Errorf("wallet %d: wrong password", w.WalletNumber)
	}
	return fmt.Errorf("wallet %d: its %s does not open at its place; the file was edited or damaged - restore it from a backup or its recovery phrase", w.WalletNumber, bad)
}

// ErrPhraseRestoresEarlierKeys: the stored phrase does not derive the keys the
// wallet signs with. resetWallet recreate gave a phrase wallet random keys and
// kept the phrase (until it was refused): that phrase restores the archived
// keys of the identity before, never the current ones. The text is what a
// phrase view shows instead of the words.
var ErrPhraseRestoresEarlierKeys = errors.New("The recovery phrase stored in this wallet restores an earlier key set, not the keys this wallet uses now. Back up the wallet file instead; it is the only backup of the current keys.")

// BackupMnemonicWords is the recovery phrase shown as the wallet's backup:
// only when it derives both live keys in their roles (Account1 under SigName
// as the primary, Account2 under SigName2 as the secondary). A phrase that
// derives only archived keys is ErrPhraseRestoresEarlierKeys; while liboqs is
// refused the derivation cannot be trusted, so nothing is shown either.
func (w *Wallet) BackupMnemonicWords() (string, error) {
	words, err := w.GetMnemonicWords(true)
	if err != nil {
		return "", err
	}
	if err := oqs.KnownAnswerRefusal(); err != nil {
		return "", fmt.Errorf("the recovery phrase is not shown: this liboqs cannot check that it derives the wallet's keys (%w)", err)
	}
	m := []byte(words)
	seed, err := SeedFromMnemonic(m)
	ZeroBytes(m)
	if err != nil {
		return "", err
	}
	defer ZeroBytes(seed)
	for _, live := range []struct {
		name    string
		primary bool
		pub     []byte
	}{{w.SigName, true, w.Account1.PublicKey.GetBytes()}, {w.SigName2, false, w.Account2.PublicKey.GetBytes()}} {
		derived, err := derivedPublicKey(seed, live.name, live.primary)
		if err != nil {
			return "", fmt.Errorf("the recovery phrase is not shown: its %s key cannot be derived to check it (%w)", live.name, err)
		}
		if !bytes.Equal(derived, live.pub) {
			return "", ErrPhraseRestoresEarlierKeys
		}
	}
	return words, nil
}

// MnemonicWordsOfFile is the recovery phrase of wallet file data, opened with
// password without loading the wallet: nothing is moved or written. A file of
// version 2 must open whole, as its load requires. The phrase is given only
// as BackupMnemonicWords gives it.
func MnemonicWordsOfFile(data []byte, number uint8, password string) (string, error) {
	w := EmptyWallet(number, "", "")
	if err := json.Unmarshal(data, &w); err != nil {
		return "", err
	}
	w.WalletNumber = number
	defer w.Wipe()
	if w.Version > walletFileVersion {
		return "", fmt.Errorf("wallet %d: its file is of version %d, which a newer wallet program wrote - upgrade this one", number, w.Version)
	}
	w.SetPassword(password)
	if w.Version >= fileVersionWithPlaces {
		if err := w.openFile(); err != nil {
			return "", err
		}
	}
	// The view checks the phrase against the live keys by their bytes, so a
	// version 2 file needs only its keys named.
	w.nameHeldKeys()
	return w.BackupMnemonicWords()
}

// storedSeed is the seed of the stored recovery phrase. In a file of the
// earlier format (v1) the phrase is bound to no place, so it must also derive
// a key the file holds: another wallet's phrase moved in would otherwise
// derive that wallet's keys at the next scheme change. Not judged while
// liboqs is refused (its keys could differ), as checkHeldKeys is not.
func (w *Wallet) storedSeed(v1 bool) ([]byte, error) {
	mnemonic, err := w.decrypt(w.EncryptedMnemonic)
	if err != nil {
		return nil, fmt.Errorf("cannot decrypt the recovery phrase: %w", err)
	}
	seed, err := SeedFromMnemonic(mnemonic)
	ZeroBytes(mnemonic)
	if err != nil {
		return nil, err
	}
	if v1 && oqs.KnownAnswerRefusal() == nil && !w.seedDerivesHeldKey(seed) {
		ZeroBytes(seed)
		return nil, errors.New("the phrase derives none of the keys the wallet holds")
	}
	return seed, nil
}

// derivedPublicKey is the public key seed derives (DeriveKeySeed) for scheme
// name in the given role.
func derivedPublicKey(seed []byte, name string, primary bool) ([]byte, error) {
	var s oqs.Signature
	if err := s.Init(name, nil); err != nil {
		return nil, err
	}
	defer s.Clean()
	ks := DeriveKeySeed(seed, name, primary)
	defer ZeroBytes(ks)
	derived, _, err := s.GenerateKeyPairFromSeed(ks)
	return derived, err
}

// seedDerivesHeldKey: seed derives (DeriveKeySeed) a key the file holds - a
// live key in its role, an archived one in either role. Every path that
// stores a phrase derives the wallet's keys from it; a phrase that derives
// only archived keys (ErrPhraseRestoresEarlierKeys) still restores those, so
// it stands here. A key of a scheme this liboqs cannot generate is not
// judged; with none judged the phrase stands.
func (w *Wallet) seedDerivesHeldKey(seed []byte) bool {
	judged := false
	derives := func(name string, primary bool, pub []byte) bool {
		if name == "" || len(pub) == 0 {
			return false
		}
		derived, err := derivedPublicKey(seed, name, primary)
		if err != nil {
			return false
		}
		judged = true
		return bytes.Equal(derived, pub)
	}
	if derives(w.SigName, true, w.Account1.PublicKey.GetBytes()) || derives(w.SigName2, false, w.Account2.PublicKey.GetBytes()) {
		return true
	}
	for name, a := range w.Accounts {
		if derives(name, true, a.PublicKey.GetBytes()) || derives(name, false, a.PublicKey.GetBytes()) {
			return true
		}
	}
	return !judged
}

// carryV1 leaves out of a wallet moving from the earlier file format to
// version 2 the root and the archived keys that do not open or do not read as
// their place: the root must be 32 bytes, an archived key must make its own
// public key (skipped while liboqs is refused, as checkHeldKeys is; a key of a
// scheme this liboqs does not know cannot be judged and is carried if it
// opens, as seedDerivesHeldKey does not judge it). The phrase was judged where
// the load opened it (storedSeed). What is left out leaves memory too - a
// later write could not seal it - and stays only in the pre-v2 copy.
func (w *Wallet) carryV1() {
	if len(w.EncryptedRecoveryRoot) > 0 {
		root, err := w.fileRecoveryRoot()
		ZeroBytes(root)
		if err != nil {
			w.EncryptedRecoveryRoot = nil
			w.leaveOut("recovery root", err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(w.Accounts)) {
		ct := w.Accounts[name].EncryptedSecretKey
		if len(ct) == 0 {
			continue
		}
		var err error
		var s oqs.Signature
		if s.Init(name, nil) != nil {
			var pt []byte
			pt, err = w.decrypt(ct)
			ZeroBytes(pt)
		} else {
			s.Clean()
			var acc Account
			if acc, err = w.ArchivedAccount(name, true); err == nil {
				if oqs.KnownAnswerRefusal() == nil {
					err = keyMakesItsOwnFile(acc, name, true)
				}
				acc.signer.Clean()
				acc.secretKey.Cleanse()
			}
		}
		if err != nil {
			delete(w.Accounts, name)
			w.leaveOut("archived "+name+" key", err)
		}
	}
}

// leaveOut records what the move to file version 2 does not carry; the load
// logs it once the move is written (a load that fails moves nothing).
func (w *Wallet) leaveOut(what string, why error) {
	w.leftOut = append(w.leftOut, what)
	w.leftOutLog = append(w.leftOutLog, fmt.Sprintf("WARNING: wallet %d: its %s is not carried into the version 2 file: %v", w.WalletNumber, what, why))
}
