package wallet

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// Wallet files and identity addresses (stage 2B, design section 8).
//
// A wallet's address is common.IdentityAddress of the key ids it was created
// with (IdentityKeys). A file written before identity addresses has no
// IdentityKeys: its first successful load with the password takes them from
// the two keys the load ends with - the file's keys, or, where the chain's
// schemes differ from the file's, the keys of the chain's schemes from its
// phrase or key archive - keeps a copy of the file next to it, and rewrites it
// through StoreJSON's atomic write. This move drops no secret key, phrase or
// archived key (a replaced stored key stays in the archive; the move to file
// version 2 in the same load leaves out only what does not open or does not
// read as its place, fileFormat.go), and the change of address is reported
// once (AddressMigration). A file that cannot get both
// keys of the chain's schemes is not migrated and not written.

// ErrWalletMissingKey: a wallet file without IdentityKeys that holds only one
// of its two keys (created while a scheme was paused, or older). It cannot
// form an identity, and the load path invents no key: the operator completes
// it with CompleteIdentityKeys (`go run ./cmd/resetWallet complete <n>`).
var ErrWalletMissingKey = errors.New("wallet holds only one of its two keys")

// AddressMigration reports the one-time move of a legacy wallet file to its
// identity address: the address it had, the address it has now, and the copy
// of the file as it was before. It also reports what the move of an earlier
// file to version 2 did not carry (LeftOut, kept in the copy V2Backup); Old
// equals New when the address did not move.
type AddressMigration struct {
	Old    common.Address
	New    common.Address
	Backup string
	// KeyRule: the address moved because the file is from before protocol
	// 3G-1, whose key ids name the key's scheme (reidentify) - not because
	// the file had no identity keys. Backup is then the pre-v3 copy.
	KeyRule  bool
	LeftOut  []string
	V2Backup string
}

// AddressMigration is the migration this load performed, nil when the file
// already carried its identity keys and the move to version 2 left nothing
// out. Front ends show it to the user once.
func (w *Wallet) AddressMigration() *AddressMigration {
	return w.migration
}

// walletWriteHook, set only by tests, is consulted before the package writes
// any file (the wallet itself and its backups).
var walletWriteHook func(path string) error

func checkWrite(path string) error {
	if walletWriteHook == nil {
		return nil
	}
	return walletWriteHook(path)
}

// keyIDOfStored is the key id of a stored account, computed from its public
// key bytes (not from the address field next to them); ok false when the
// slot holds no key.
func keyIDOfStored(scheme string, pub []byte) (common.Address, bool, error) {
	if len(pub) == 0 {
		return common.Address{}, false, nil
	}
	id, err := common.KeyID(scheme, pub)
	if err != nil {
		return common.Address{}, false, err
	}
	return common.Address{ByteValue: id.ByteValue, Primary: true}, true, nil
}

// identityKeysOfPublicKeys are the identity keys of a wallet whose two stored
// public keys are pub1 of scheme name1 (slot 1) and pub2 of name2 (slot 2).
func identityKeysOfPublicKeys(name1 string, pub1 []byte, name2 string, pub2 []byte, walletNumber uint8) ([2]common.Address, error) {
	id1, ok1, err := keyIDOfStored(name1, pub1)
	if err != nil {
		return [2]common.Address{}, err
	}
	id2, ok2, err := keyIDOfStored(name2, pub2)
	if err != nil {
		return [2]common.Address{}, err
	}
	switch {
	case ok1 && ok2:
		return [2]common.Address{id1, id2}, nil
	case !ok1 && !ok2:
		return [2]common.Address{}, fmt.Errorf("wallet %d holds no public key at all", walletNumber)
	}
	held, missing := "secondary (slot 2)", "primary (slot 1)"
	if ok1 {
		held, missing = missing, held
	}
	return [2]common.Address{}, fmt.Errorf("%w: wallet %d has its %s key but no %s key, and an address is the identity of both. "+
		"Nothing was changed. Back up the wallet file, then run `go run ./cmd/resetWallet complete %d` with the node stopped: "+
		"it derives the missing key from the recovery phrase, or, for a wallet without one, generates it after a typed confirmation",
		ErrWalletMissingKey, walletNumber, held, missing, walletNumber)
}

func zeroIdentityKeys(k [2]common.Address) bool {
	var zero [common.AddressLength]byte
	return k[0].ByteValue == zero && k[1].ByteValue == zero
}

// SetIdentity makes keys the wallet's identity keys and their
// common.IdentityAddress its address, and has both keys name it. For a
// restore that found the identity on chain under other schemes than the
// wallet's current keys (cmd/generateNewWallet); creation uses
// SetIdentityFromAccounts.
func (w *Wallet) SetIdentity(keys [2]common.Address) {
	w.IdentityKeys = [2]common.Address{
		{ByteValue: keys[0].ByteValue, Primary: true},
		{ByteValue: keys[1].ByteValue, Primary: true},
	}
	w.MainAddress = common.IdentityAddress(keys[0], keys[1])
	w.normalizeAccountRoles()
}

// SetIdentityFromSeed makes the wallet's address the identity of the two
// keys its recovery phrase derives under the schemes sig1 (primary slot) and
// sig2 (secondary slot) - the schemes in force when the wallet was created -
// and keeps each of those keys that is not a live key of the wallet in its
// key archive. A load checks that the file holds a key for every identity
// key (checkHeldKeys): without the archived keys a phrase restored after a
// scheme replacement wrote a file no program could load (review 2026-12-18
// K2). The live keys stay the keys of the current schemes.
func (w *Wallet) SetIdentityFromSeed(sig1, sig2 string) error {
	if !w.HasSeed() {
		return fmt.Errorf("the wallet has no recovery phrase to derive its identity keys from")
	}
	acc1, err := GenerateNewAccountFromSeed(*w, sig1, true)
	if err != nil {
		return fmt.Errorf("deriving the %s identity key: %w", sig1, err)
	}
	acc2, err := GenerateNewAccountFromSeed(*w, sig2, false)
	if err != nil {
		discardDerived(&acc1)
		return fmt.Errorf("deriving the %s identity key: %w", sig2, err)
	}
	// The archive keeps each key encrypted (setArchivedAccount drops the
	// plaintext from its copy), so the derived plaintext goes in every case.
	if sig1 != w.SigName {
		w.setArchivedAccount(sig1, acc1)
	}
	if sig2 != w.SigName2 {
		w.setArchivedAccount(sig2, acc2)
	}
	discardDerived(&acc1)
	discardDerived(&acc2)
	w.SetIdentity([2]common.Address{acc1.Address, acc2.Address})
	return nil
}

// GenerateIdentityAccounts creates the wallet's two keys under its scheme
// names - from the recovery phrase when it has one, random otherwise -
// whatever is paused, and makes their identity the wallet's address. Every
// path that creates a wallet uses it: an address needs both keys.
func (w *Wallet) GenerateIdentityAccounts() error {
	acc1, err := GenerateNewAccountFromSeed(*w, w.SigName, true)
	if err != nil {
		return fmt.Errorf("generating the primary (%s) key: %w", w.SigName, err)
	}
	acc2, err := GenerateNewAccountFromSeed(*w, w.SigName2, false)
	if err != nil {
		return fmt.Errorf("generating the secondary (%s) key: %w", w.SigName2, err)
	}
	w.Account1, w.Account2 = acc1, acc2
	w.SetIdentityFromAccounts()
	return nil
}

// migrateToIdentity checks the identity of a wallet that names one, and gives
// a wallet loaded without identity keys the identity of its two current keys.
// The load path calls it for a legacy file AFTER the scheme-change branches,
// so the identity is that of the keys of the chain's schemes the wallet signs
// with (final review client I1); the keys the file stored stay in its key
// archive (keepStoredKeyInArchive) and the file as it was is copied before the
// rewrite.
func (w *Wallet) migrateToIdentity() error {
	var zero [common.AddressLength]byte
	if !zeroIdentityKeys(w.IdentityKeys) {
		if w.IdentityKeys[0].ByteValue == zero || w.IdentityKeys[1].ByteValue == zero {
			return fmt.Errorf("wallet %d names only one identity key; the file is damaged - restore it from a backup", w.WalletNumber)
		}
		want := common.IdentityAddress(w.IdentityKeys[0], w.IdentityKeys[1])
		if w.MainAddress.ByteValue != want.ByteValue {
			return fmt.Errorf("wallet %d: its address %s is not the identity %s of its identity keys; "+
				"the file was edited or damaged - restore it from a backup", w.WalletNumber, w.MainAddress.GetHex(), want.GetHex())
		}
		return nil
	}
	keys, err := identityKeysOfPublicKeys(w.SigName, w.Account1.PublicKey.GetBytes(), w.SigName2, w.Account2.PublicKey.GetBytes(), w.WalletNumber)
	if err != nil {
		return err
	}
	old := w.MainAddress
	w.SetIdentity(keys)
	w.migration = &AddressMigration{Old: old, New: w.MainAddress}
	return nil
}

// keepStoredKeyInArchive puts a legacy file's stored key of scheme name into
// the key archive before a scheme-change branch of the load replaces it, when
// the archive has no entry for that scheme: the migration keeps every key.
func (w *Wallet) keepStoredKeyInArchive(name string, acc Account) {
	if name == "" || len(acc.PublicKey.GetBytes()) == 0 || len(acc.EncryptedSecretKey) == 0 {
		return
	}
	if _, ok := w.Accounts[name]; ok {
		return
	}
	w.setArchivedAccount(name, acc)
}

// legacyWithoutChainKeyError: a legacy file (no identity keys) holds no key of
// the chain's scheme for a slot and no phrase to derive one. Its identity must
// be that of keys of the chain's schemes, so it is not migrated and the file
// is not written. The two ways forward on a chain that never used the file's
// schemes. A file that stores a phrase the load could not decrypt is a wrong
// password, almost always (stage 2C task 1, M-3): said so, without the
// destructive way forward.
func (w *Wallet) legacyWithoutChainKeyError(slot, sigName, sigName2 string) error {
	if len(w.EncryptedMnemonic) > 0 && !w.HasSeed() {
		return fmt.Errorf("wallet %d: wrong password, or its stored recovery phrase cannot be decrypted; the wallet file was not changed",
			w.WalletNumber)
	}
	name := sigName
	if slot == "secondary" {
		name = sigName2
	}
	return fmt.Errorf("wallet %d predates identity addresses and holds no key of the chain's %s scheme %q, nor a recovery phrase "+
		"to derive one: its address must be the identity of keys of the chain's schemes, so it was not migrated and the file was "+
		"not changed. Ways forward: restore it from its 24-word recovery phrase (go run cmd/generateNewWallet/main.go, "+
		"choice 2; with -genesis when preparing a new genesis), or, for a wallet with nothing to keep, go run ./cmd/resetWallet recreate %d %s %s (new random keys, new "+
		"identity, no stake)", w.WalletNumber, slot, name, w.WalletNumber, sigName, sigName2)
}

// backupWalletFile copies the file at path to path.<label>-<UTC time>, adding
// -1, -2, ... when that name is taken: an earlier copy is never overwritten.
// The copy is created exclusively, written and synced before it counts.
func backupWalletFile(path, label string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("reading the wallet file to back it up: %w", err)
	}
	base := path + "." + label + "-" + time.Now().UTC().Format("20060102T150405Z")
	for i := 0; i < 1000; i++ {
		name := base
		if i > 0 {
			name = base + "-" + strconv.Itoa(i)
		}
		if err := checkWrite(name); err != nil {
			return "", fmt.Errorf("backing up the wallet file: %w", err)
		}
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("backing up the wallet file: %w", err)
		}
		_, werr := f.Write(data)
		serr := f.Sync()
		cerr := f.Close()
		if werr != nil || serr != nil || cerr != nil {
			_ = os.Remove(name)
			return "", fmt.Errorf("backing up the wallet file: %v", errors.Join(werr, serr, cerr))
		}
		if d, derr := os.Open(filepath.Dir(name)); derr == nil {
			_ = d.Sync()
			_ = d.Close()
		}
		return name, nil
	}
	return "", fmt.Errorf("backing up the wallet file: no free backup name next to %s", path)
}

// BackupWalletFile keeps a copy of the wallet file at path before a tool
// rewrites it (cmd/resetWallet), named path.<label>-<UTC time>[-n]; an
// earlier copy is never overwritten. It returns the copy's path.
func BackupWalletFile(path, label string) (string, error) {
	return backupWalletFile(path, label)
}

// WalletFileIdentity is what IdentityAddressOfWalletFile reads from a wallet
// file without its password.
type WalletFileIdentity struct {
	// Address: the identity of the file's identity keys, or, for a legacy
	// file (from before identity addresses), the identity its first load
	// gives it when loaded under the schemes it stores - that of its two
	// stored public keys.
	Address common.Address
	// Legacy: the file has no identity keys; its first load fixes them.
	Legacy bool
	// SigName, SigName2: the schemes the file's stored keys are of.
	SigName, SigName2 string
}

// AddressMayChangeUnder reports whether the file's first load under the
// chain's schemes (sigName, sigName2) may give it another address than
// Address: a legacy file stored under other schemes takes the identity of
// the keys the load ends with - of the chain's schemes, from its phrase or
// key archive, which only the password unlocks (stage 2C task 1, I-3). Empty
// names (the node did not say) report false.
func (id WalletFileIdentity) AddressMayChangeUnder(sigName, sigName2 string) bool {
	return id.Legacy && sigName != "" && sigName2 != "" && (id.SigName != sigName || id.SigName2 != sigName2)
}

// IdentityAddressOfWalletFile reads the address of the wallet file at path
// without its password, with the scheme names it stores (WalletFileIdentity).
// ErrWalletMissingKey for a legacy file with one key.
func IdentityAddressOfWalletFile(path string) (WalletFileIdentity, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return WalletFileIdentity{}, err
	}
	var doc walletFileDoc
	if err := doc.parse(raw); err != nil {
		return WalletFileIdentity{}, err
	}
	id := WalletFileIdentity{Legacy: zeroIdentityKeys(doc.IdentityKeys), SigName: doc.SigName, SigName2: doc.SigName2}
	id.Address, err = doc.identityAddress()
	return id, err
}

func (doc walletFileDoc) identityAddress() (common.Address, error) {
	if !zeroIdentityKeys(doc.IdentityKeys) {
		keys := doc.IdentityKeys
		if doc.Version < walletFileVersion {
			// A file from before protocol 3G-1 names its identity keys by
			// their old ids: the address is the one its next load gives it.
			held := []heldPublicKey{{doc.SigName, doc.Account1.PublicKey.ByteValue}, {doc.SigName2, doc.Account2.PublicKey.ByteValue}}
			for _, name := range slices.Sorted(maps.Keys(doc.Accounts)) {
				held = append(held, heldPublicKey{name, doc.Accounts[name].PublicKey.ByteValue})
			}
			var err error
			if keys, err = renamedIdentityKeys(keys, held, doc.WalletNumber); err != nil {
				return common.Address{}, err
			}
		}
		return common.IdentityAddress(keys[0], keys[1]), nil
	}
	keys, err := identityKeysOfPublicKeys(doc.SigName, doc.Account1.PublicKey.ByteValue, doc.SigName2, doc.Account2.PublicKey.ByteValue, doc.WalletNumber)
	if err != nil {
		return common.Address{}, err
	}
	return common.IdentityAddress(keys[0], keys[1]), nil
}

// CompleteIdentityKeys is the explicit step for a legacy wallet file that
// holds only one of its two keys (ErrWalletMissingKey): it generates the
// missing key under the scheme in force for its slot (sigName / sigName2) -
// from the recovery phrase when the wallet has one; a random key only when
// allowRandom, which the caller sets after the operator typed a confirmation
// - and then loads the wallet, which moves it to the identity of its two keys
// (backup first, atomic write, AddressMigration reported). The stored key,
// the phrase and the key archive are kept. A wrong password, or any failure,
// writes nothing.
func CompleteIdentityKeys(walletDir string, walletNumber uint8, password, sigName, sigName2 string, allowRandom bool) (*Wallet, error) {
	if len(password) == 0 {
		return nil, fmt.Errorf("password cannot be empty")
	}
	walletFile := filepath.Join(walletDir, "wallet"+strconv.Itoa(int(walletNumber))+".json")
	data, err := os.ReadFile(walletFile)
	if err != nil {
		return nil, err
	}
	var w Wallet
	if err := json.Unmarshal(data, &w); err != nil {
		return nil, err
	}
	w.HomePath = walletDir
	w.WalletNumber = walletNumber
	if !zeroIdentityKeys(w.IdentityKeys) {
		return nil, fmt.Errorf("wallet %d already has its identity keys; there is nothing to complete", walletNumber)
	}
	has1 := len(w.Account1.PublicKey.GetBytes()) > 0
	has2 := len(w.Account2.PublicKey.GetBytes()) > 0
	if has1 == has2 {
		if has1 {
			return nil, fmt.Errorf("wallet %d holds both keys; it needs no completion - loading it moves it to its identity address", walletNumber)
		}
		return nil, fmt.Errorf("wallet %d holds no key at all; there is nothing to complete", walletNumber)
	}
	fill := func(w *Wallet) error {
		present := w.Account2
		if has1 {
			present = w.Account1
		}
		// The password must open the key the file holds before anything is
		// generated: a key encrypted under a mistyped password would be lost.
		secret, err := w.decrypt(present.EncryptedSecretKey)
		if err != nil {
			return fmt.Errorf("the password does not open wallet %d: %w", walletNumber, err)
		}
		ZeroBytes(secret)
		primary := !has1
		name := sigName
		if !primary {
			name = sigName2
		}
		var acc Account
		archived, inArchive := w.Accounts[name]
		inArchive = inArchive && len(archived.PublicKey.GetBytes()) > 0
		switch {
		case inArchive && bytes.Equal(archived.PublicKey.GetBytes(), present.PublicKey.GetBytes()):
			return fmt.Errorf("wallet %d: the key archive's %s entry is the key the wallet already holds, so the missing key "+
				"cannot be told apart from it; nothing was changed - complete it by hand from a backup", walletNumber, name)
		case inArchive:
			// The archive already holds a key of the missing slot's scheme:
			// that key is the wallet's, never overwritten by a new one.
			acc, err = w.ArchivedAccount(name, primary)
			if err != nil {
				return fmt.Errorf("wallet %d: the key archive already holds a %s key, which is kept and not replaced, "+
					"but it does not open: %w; nothing was changed", walletNumber, name, err)
			}
			logger.GetLogger().Printf("wallet %d: took its missing %s key from the key archive", walletNumber, name)
		case w.HasSeed():
			acc, err = GenerateNewAccountFromSeed(*w, name, primary)
			if err == nil {
				logger.GetLogger().Printf("wallet %d: derived its missing %s key from the recovery phrase", walletNumber, name)
			}
		case allowRandom:
			acc, err = GenerateNewAccount(*w, name)
			if err == nil {
				logger.GetLogger().Printf("wallet %d: generated a random %s key (no recovery phrase)", walletNumber, name)
			}
		default:
			return fmt.Errorf("wallet %d has no recovery phrase to derive its missing %s key from; "+
				"a random key needs the operator's typed confirmation", walletNumber, name)
		}
		if err != nil {
			return err
		}
		if primary {
			w.Account1, w.SigName = acc, name
		} else {
			w.Account2, w.SigName2 = acc, name
		}
		w.setArchivedAccount(name, acc)
		return nil
	}
	p := []byte(password)
	defer ZeroBytes(p)
	return loadWalletFromStruct(&w, walletFile, walletDir, p, sigName, sigName2, fill)
}

// Notice is the one-time message about the move, for the operator.
func (m *AddressMigration) Notice() string {
	var parts []string
	if m.KeyRule && m.Old.ByteValue != m.New.ByteValue {
		parts = append(parts, fmt.Sprintf("WALLET ADDRESS CHANGED: this wallet file is from before protocol 3G-1, where a key's id names its signature scheme; "+
			"its address is the identity of the same two keys under the new rule.\n"+
			"  old address: %s\n  new address: %s\n  the file as it was is kept at %s\n"+
			"The old address exists only on a chain of before the change: use the new one from now on.", common.AddressForCopy(m.Old.ByteValue), common.AddressForCopy(m.New.ByteValue), m.Backup))
	} else if m.Old.ByteValue != m.New.ByteValue {
		old := "(none)"
		var zero [common.AddressLength]byte
		if m.Old.ByteValue != zero {
			old = common.AddressForCopy(m.Old.ByteValue)
		}
		parts = append(parts, fmt.Sprintf("WALLET ADDRESS CHANGED: this wallet file predates identity addresses; its address is now the identity of its two keys.\n"+
			"  old address: %s\n  new address: %s\n  the file as it was is kept at %s\n"+
			"Funds and registrations are tied to an address: use the new one from now on.", old, common.AddressForCopy(m.New.ByteValue), m.Backup))
	}
	if len(m.LeftOut) > 0 {
		parts = append(parts, m.LeftOutNotice()+"\n  the file as it was is kept at "+m.V2Backup)
	}
	return strings.Join(parts, "\n")
}

// LeftOutNotice says what the move to file version 2 did not carry, without
// the path of the copy (for the website).
func (m *AddressMigration) LeftOutNotice() string {
	if len(m.LeftOut) == 0 {
		return ""
	}
	return "WALLET FILE UPDATED: its " + strings.Join(m.LeftOut, ", ") + " did not open or did not belong to this wallet, " +
		"so the updated wallet file no longer holds it."
}

// heldPublicKey is a public key a wallet file holds, with its scheme's name.
type heldPublicKey struct {
	scheme string
	pub    []byte
}

// renamedIdentityKeys gives the identity keys of a wallet file from before
// protocol 3G-1 their ids under the rule that names a key's scheme
// (common.KeyID). Such a file names each identity key by the BLAKE2b-160 of
// its bytes (fileKeyTag); the key itself is one the file holds - live or
// archived - whose scheme is the name it is held under. held lists them, the
// live keys first: of two entries with the same bytes the first decides.
func renamedIdentityKeys(old [2]common.Address, held []heldPublicKey, walletNumber uint8) ([2]common.Address, error) {
	var out [2]common.Address
	for i, id := range old {
		found := false
		for _, h := range held {
			if len(h.pub) == 0 || h.scheme == "" {
				continue
			}
			kid, err := common.KeyID(h.scheme, h.pub)
			if err != nil {
				return out, err
			}
			// The old id of the key, or already its id under the current rule
			// (a file some step wrote before its version field was moved).
			if fileKeyTag(h.pub) != id.ByteValue && kid.ByteValue != id.ByteValue {
				continue
			}
			out[i], found = common.Address{ByteValue: kid.ByteValue, Primary: true}, true
			break
		}
		if !found {
			return out, fmt.Errorf("wallet %d: it holds no key of its identity key %s; "+
				"the file was edited or damaged - restore it from a backup or its recovery phrase", walletNumber, id.GetHex())
		}
	}
	return out, nil
}

// nameHeldKeys gives every key the wallet holds - live and archived - its
// scheme's name and the key id that name makes (common.KeyID). A file from
// before protocol 3G-1 stores neither.
func (w *Wallet) nameHeldKeys() {
	set := func(scheme string, acc *Account) {
		pub := acc.PublicKey.GetBytes()
		if len(pub) == 0 || scheme == "" {
			return
		}
		kid, err := common.KeyID(scheme, pub)
		if err != nil {
			return
		}
		acc.PublicKey.Scheme = scheme
		acc.PublicKey.Address.ByteValue = kid.ByteValue
		acc.Address.ByteValue = kid.ByteValue
	}
	set(w.SigName, &w.Account1)
	set(w.SigName2, &w.Account2)
	for name, a := range w.Accounts {
		set(name, &a)
		w.Accounts[name] = a
	}
}

// reidentify moves a wallet loaded from a file of before protocol 3G-1 to
// its key ids and address under the rule that names a key's scheme: every
// held key is named (nameHeldKeys), the identity keys are found again among
// them (renamedIdentityKeys) and the address is their identity. A legacy
// file without identity keys gets its identity later in the load
// (migrateToIdentity), from the named keys. The move is reported like the
// earlier address move (AddressMigration).
func (w *Wallet) reidentify() error {
	held := []heldPublicKey{{w.SigName, w.Account1.PublicKey.GetBytes()}, {w.SigName2, w.Account2.PublicKey.GetBytes()}}
	for _, name := range slices.Sorted(maps.Keys(w.Accounts)) {
		held = append(held, heldPublicKey{name, w.Accounts[name].PublicKey.GetBytes()})
	}
	w.nameHeldKeys()
	if zeroIdentityKeys(w.IdentityKeys) {
		return nil
	}
	var zero [common.AddressLength]byte
	if w.IdentityKeys[0].ByteValue == zero || w.IdentityKeys[1].ByteValue == zero {
		return fmt.Errorf("wallet %d names only one identity key; the file is damaged - restore it from a backup", w.WalletNumber)
	}
	keys, err := renamedIdentityKeys(w.IdentityKeys, held, w.WalletNumber)
	if err != nil {
		return err
	}
	old := w.MainAddress
	w.SetIdentity(keys)
	w.migration = &AddressMigration{Old: old, New: w.MainAddress, KeyRule: true}
	return nil
}

// discardDerived frees a derived account's signer and zeroes its secret-key
// bytes: key material a caller does not keep never stays in memory
// (CRYPTOIMPL-09/10, review 2026-12-19).
func discardDerived(acc *Account) {
	releaseSigner(&acc.signer)
	acc.secretKey.Cleanse()
}
