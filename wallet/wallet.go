package wallet

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/qwid-org/qwid-node/logger"

	"io"
	"sync"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/sha3"
)

// Argon2id key-derivation parameters (CW-C3). Tuned for interactive wallet
// unlock: ~64 MiB memory makes GPU/ASIC brute-forcing expensive while staying
// fast enough for a single unlock.
const (
	argon2Time    = 3
	argon2Memory  = 64 * 1024 // KiB => 64 MiB
	argon2Threads = 4
	argon2KeyLen  = 32
	kdfSaltLen    = 16
)

var globalMutex sync.RWMutex

// walletMuInit serializes lazy initialization of each Wallet's per-instance
// mutex pointer (QWID-2026-18). Only Wallet.lock touches the mu field, always
// under this guard, so the field itself is never raced.
var walletMuInit sync.Mutex

// lock returns this wallet's per-instance RWMutex, creating it on first use.
// See the mu field comment for why the mutex is a lazily-initialized pointer.
func (w *Wallet) lock() *sync.RWMutex {
	walletMuInit.Lock()
	if w.mu == nil {
		w.mu = &sync.RWMutex{}
	}
	m := w.mu
	walletMuInit.Unlock()
	return m
}

type Account struct {
	secretKey          common.PrivKey
	EncryptedSecretKey []byte         `json:"encrypted_secret_key"`
	PublicKey          common.PubKey  `json:"public_key"`
	Address            common.Address `json:"address"`
	signer             oqs.Signature
}

// Wallet Structure map of Height and wallet which was change
type Wallet struct {
	// password holds the plaintext passphrase in a zeroable []byte (not an
	// immutable string) so Wipe() can clear it from memory (CW-C4). It is
	// retained because wallet reload (GetCurrentWallet) and legacy-format
	// decryption re-derive keys from it.
	password      []byte
	passwordBytes []byte
	// seed is the 64-byte BIP39 seed derived from the recovery phrase. Present
	// only while the wallet is unlocked; Wipe() zeroes it.
	seed []byte
	// Version is the format of the wallet file: walletFileVersion (3) when
	// each ciphertext is sealed to its place (fileFormat.go), absent (0) or 1
	// for the earlier format. In memory the ciphertexts are always of the
	// earlier form; storeJSON seals them as it writes.
	Version uint8 `json:"version,omitempty"`
	// EncryptedMnemonic holds the recovery phrase under the same AES-256-GCM /
	// Argon2id key as the secret keys. The phrase is stored rather than the seed
	// because PBKDF2 is one-way: from a seed the words cannot be shown again.
	// omitempty keeps pre-existing wallet files byte-identical.
	EncryptedRecoveryRoot []byte         `json:"encrypted_recovery_root,omitempty"`
	EncryptedMnemonic     []byte         `json:"encrypted_mnemonic,omitempty"`
	Iv                    []byte         `json:"iv"`
	KdfSalt               []byte         `json:"kdf_salt"`
	HomePath              string         `json:"home_path"`
	WalletNumber          uint8          `json:"wallet_number"`
	MainAddress           common.Address `json:"main_address"`
	// IdentityKeys are the key ids of the slot-1 and slot-2 keys the wallet
	// was created (or restored) with; MainAddress is their
	// common.IdentityAddress (stage 2B). Kept in the file and never
	// recomputed after a scheme change: the address commits to these two
	// keys, whatever keys the wallet signs with later.
	IdentityKeys [2]common.Address  `json:"identity_keys"`
	SigName      string             `json:"sig_name"`
	SigName2     string             `json:"sig_name_2"`
	Account1     Account            `json:"account_1"`
	Account2     Account            `json:"account_2"`
	Accounts     map[string]Account `json:"accounts"`

	// legacyKeys: loaded from a file without kdf_salt, so legacy AES-CTR
	// ciphertexts may still be present until the load path re-stores it
	// (S5-04).
	legacyKeys bool

	// migration is the move of a legacy file to its identity address this
	// load performed (AddressMigration), nil otherwise. Never marshalled.
	migration *AddressMigration
	// leftOut names what the move of an earlier file to version 2 did not
	// carry (fileFormat.go, carryV1). Never marshalled.
	leftOut, leftOutLog []string
	// replacedBackup is the copy the last write kept of the file it replaced.
	replacedBackup string

	// mu guards the live key material (Account{1,2}.signer / .secretKey and the
	// scheme names) against concurrent Sign / Wipe / scheme-change rewrites
	// (QWID-2026-18). It is a POINTER, not an embedded value, so copying a Wallet
	// neither trips go vet's lock-copy check nor detaches a value snapshot from
	// the live wallet's lock; being unexported it is never marshalled, so the
	// wallet file format is unchanged. Obtain it via w.lock() (lazy init).
	mu *sync.RWMutex `json:"-"`
}

var activeWallet *Wallet

type AnyWallet interface {
	GetWallet() Wallet
}

// InitActiveWallet loads the process's wallet. password is zeroed before it
// returns (G12, LEDGER-10): the wallet keeps its own copy, and no string copy
// of it is made on the way.
func InitActiveWallet(walletNumber uint8, password []byte, sigName, sigName2 string) {
	defer ZeroBytes(password)
	var err error
	w, err := loadJSON(walletNumber, password, sigName, sigName2)
	activeWallet = w
	if err != nil {
		logger.GetLogger().Println("cannot load wallet", walletNumber, ":", err)
		fmt.Fprintf(os.Stderr, "cannot load wallet %d: %v\n", walletNumber, err)
		os.Exit(1)
	}
	if activeWallet == nil {
		logger.GetLogger().Println("failed to load wallet")
		os.Exit(1)
	}
	if m := activeWallet.AddressMigration(); m != nil {
		// Command-line tools and the node: say it on the terminal too, once.
		fmt.Println(m.Notice())
	}
}

func GetCurrentWallet(sigName, sigName2 string) (*Wallet, error) {
	aw := GetActiveWallet()
	var err error
	w, err := loadJSON(aw.WalletNumber, aw.password, sigName, sigName2)
	currentWallet := w
	if err != nil {
		logger.GetLogger().Println("wrong password: GetCurrentWallet")
		return nil, err
	}
	if currentWallet == nil {
		logger.GetLogger().Println("failed to load wallet: GetCurrentWallet")
		return nil, fmt.Errorf("failed to load wallet: GetCurrentWallet")
	}
	return currentWallet, nil
}

func (w *Wallet) SetPassword(password string) {
	p := []byte(password)
	w.setPassword(p)
	ZeroBytes(p)
}

// setPassword keeps a copy of password, never the caller's slice: the
// caller may zero it (InitActiveWallet does).
func (w *Wallet) setPassword(password []byte) {
	w.password = append([]byte(nil), password...)
	w.passwordBytes = w.deriveKey(password)
}

// VerifyPassword reports whether password matches this wallet's password, using
// a constant-time comparison of the Argon2id-derived keys. Used to re-authenticate
// before sensitive operations such as revealing the mnemonic (WH-C5).
func (w *Wallet) VerifyPassword(password string) bool {
	if len(w.passwordBytes) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare(w.passwordBytes, w.deriveKey([]byte(password))) == 1
}

// Wipe zeroes the plaintext password and derived key in memory. Call it when a
// wallet is no longer needed (e.g. session end) to limit exposure in core dumps
// or swap (CW-C4, CW-H2).
func (w *Wallet) Wipe() {
	// Exclusive lock: wait for any in-flight Sign to finish before freeing the
	// signer context and zeroing key bytes, so a signer never operates on freed
	// or partially-zeroed material (QWID-2026-18).
	m := w.lock()
	m.Lock()
	defer m.Unlock()
	for i := range w.password {
		w.password[i] = 0
	}
	for i := range w.passwordBytes {
		w.passwordBytes[i] = 0
	}
	for i := range w.seed {
		w.seed[i] = 0
	}
	w.seed = nil
	w.password = nil
	w.passwordBytes = nil
	// CW-H2: cleanse the live post-quantum secret keys. signer.Clean() runs
	// OQS_MEM_cleanse over the retained secret-key bytes (which alias
	// secretKey.ByteValue) and frees the C handle; it is nil-safe on an account
	// that never initialized (e.g. paused encryption). Cleanse() zeroes the
	// PrivKey.ByteValue slice as defense-in-depth.
	w.Account1.signer.Clean()
	w.Account2.signer.Clean()
	w.Account1.secretKey.Cleanse()
	w.Account2.secretKey.Cleanse()
}

// deriveKey derives the AES-256 key from the password using Argon2id and the
// wallet's stored salt (CW-C3). If the wallet has no salt yet (new wallet or a
// legacy wallet being migrated), a fresh random salt is generated and stored so
// the next StoreJSON persists it.
func (w *Wallet) deriveKey(password []byte) []byte {
	if len(w.KdfSalt) == 0 {
		w.KdfSalt = newKdfSalt()
	}
	return argon2Key(password, w.KdfSalt)
}

// MinPasswordLength is the minimum acceptable password length for new wallets
// and password changes (CW-M7).
const MinPasswordLength = 8

// ValidatePasswordStrength rejects passwords that are too weak. It is enforced
// on wallet creation and password changes; it is deliberately NOT applied when
// loading an existing wallet, so pre-existing wallets are never locked out.
func ValidatePasswordStrength(password string) error {
	if len(password) < MinPasswordLength {
		return fmt.Errorf("password must be at least %d characters", MinPasswordLength)
	}
	return nil
}

// argon2Key derives a 32-byte key from a password and an explicit salt.
var argon2Key = func(password []byte, salt []byte) []byte {
	return argon2.IDKey(password, salt, argon2Time, argon2Memory, argon2Threads, argon2KeyLen)
}

func newKdfSalt() []byte {
	salt := make([]byte, kdfSaltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		panic(err)
	}
	return salt
}

func GetActiveWallet() *Wallet {
	globalMutex.Lock()
	defer globalMutex.Unlock()
	return activeWallet
}

func SetActiveWallet(w *Wallet) {
	globalMutex.Lock()
	defer globalMutex.Unlock()
	activeWallet = w
}

func (w *Wallet) ShowInfo() string {

	// CW-H4: do not emit private-key metadata (lengths). Public keys and
	// addresses are public information; secret-key details are omitted and the
	// result is returned to the caller rather than printed to stdout.
	s := fmt.Sprintln("Beginning of public key:", common.HexPrefix(w.Account1.PublicKey.GetHex(), 10))
	s += fmt.Sprintln("Address:", w.Account1.Address.GetHex())
	s += fmt.Sprintln("Beginning of public key 2:", common.HexPrefix(w.Account2.PublicKey.GetHex(), 10))
	s += fmt.Sprintln("Address 2:", w.Account2.Address.GetHex())
	s += fmt.Sprintln("MainAddress:", w.MainAddress.GetHex())
	s += fmt.Sprintln("Wallet location", w.HomePath)
	s += fmt.Sprintln("Wallet Number", w.WalletNumber)
	return s
}

// legacyPasswordToByte derives the AES key the way pre-security-fix wallets did
// (a single SHAKE-256 pass, no KDF). Used only by the legacy AES-CTR read path so
// old wallet files still decrypt; never use it for new encryption.
func legacyPasswordToByte(password string) []byte {
	sh := make([]byte, 32)
	sha3.ShakeSum256(sh, []byte(password))
	return sh
}

func (w *Wallet) GetSigName(primary bool) string {
	if primary {
		return w.SigName
	} else {
		return w.SigName2
	}
}

func EmptyWallet(walletNumber uint8, sigName, sigName2 string) Wallet {
	homePath, err := os.UserHomeDir()
	if err != nil {
		logger.GetLogger().Fatal(err)
	}

	return Wallet{
		password:      nil,
		passwordBytes: nil,
		Iv:            nil,
		Account1:      EmptyAccount(),
		Account2:      EmptyAccount(),
		SigName:       sigName,
		SigName2:      sigName2,
		Accounts:      map[string]Account{},
		MainAddress:   common.Address{},
		HomePath:      homePath + common.DefaultWalletHomePath + strconv.Itoa(int(walletNumber)),
		WalletNumber:  walletNumber,
	}
}

func EmptyAccount() Account {
	return Account{
		secretKey:          common.PrivKey{},
		EncryptedSecretKey: nil,
		PublicKey:          common.PubKey{},
		Address:            common.Address{},
		signer:             oqs.Signature{},
	}
}

// SetMnemonic validates a recovery phrase, derives the wallet seed from it and
// keeps the phrase encrypted so it can be shown again later. Requires the wallet
// password to be set first, since the phrase is encrypted with the key derived
// from it.
func (w *Wallet) SetMnemonic(mnemonic []byte) error {
	if len(w.passwordBytes) == 0 {
		return fmt.Errorf("set the wallet password before the recovery phrase")
	}
	seed, err := SeedFromMnemonic(mnemonic)
	if err != nil {
		return err
	}
	enc, err := w.encrypt(mnemonic)
	if err != nil {
		return err
	}
	// Zero any previously derived seed before replacing it, so a phrase change
	// (or a second SetMnemonic call) never leaves the old seed lingering in memory.
	ZeroBytes(w.seed)
	w.seed = seed
	w.EncryptedMnemonic = enc
	w.EncryptedRecoveryRoot = nil
	return nil
}

// HasSeed reports whether this wallet can derive keys from a recovery phrase.
// Wallets created before this feature return false and keep their previous,
// random key generation. This only checks presence, not integrity: a struct
// copy taken concurrently with Wipe() can observe a zeroed backing array with
// a non-zero length (slices share their backing array across a value copy).
// GenerateNewAccountFromSeed guards against that case before deriving
// anything from the seed.
func (w *Wallet) HasSeed() bool {
	return len(w.seed) > 0
}

// bip39SeedLength is the exact size of the seed SeedFromMnemonic produces
// (standard BIP39: PBKDF2-HMAC-SHA512, 64-byte output).
const bip39SeedLength = 64

// isAllZero reports whether every byte of b is zero. Used to detect a seed
// that has been wiped out from under a stale struct copy (see HasSeed).
func isAllZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

// GenerateNewAccountFromSeed creates the account that this wallet's recovery
// phrase determines for one signature scheme and role. Without a seed it falls
// back to GenerateNewAccount, so pre-existing wallets are unaffected.
func GenerateNewAccountFromSeed(w Wallet, sigName string, primary bool) (Account, error) {
	if !w.HasSeed() {
		return GenerateNewAccount(w, sigName)
	}
	if len(w.password) < 1 {
		return Account{}, fmt.Errorf("password cannot be empty")
	}
	// A struct copy of Wallet taken just before the original's Wipe() runs
	// shares the same seed backing array; Wipe() zeroing it in place would
	// otherwise leave this copy reporting HasSeed()==true over an all-zero
	// seed, silently deriving keys from no entropy at all.
	if len(w.seed) != bip39SeedLength || isAllZero(w.seed) {
		return Account{}, fmt.Errorf("wallet seed is invalid (wrong length or zeroed out); reload the wallet or restore it from its recovery phrase")
	}

	var signer oqs.Signature
	if err := signer.Init(sigName, nil); err != nil {
		return Account{}, err
	}

	keySeed := DeriveKeySeed(w.seed, sigName, primary)
	defer ZeroBytes(keySeed)

	pubKey, drawn, err := signer.GenerateKeyPairFromSeed(keySeed)
	if err != nil {
		return Account{}, err
	}
	logger.GetLogger().Printf("derived %s key from the recovery phrase (%d RNG bytes consumed)", sigName, drawn)

	acc := EmptyAccount()
	if err := acc.PublicKey.Init(sigName, primary, pubKey, w.MainAddress); err != nil {
		return Account{}, err
	}
	acc.Address = acc.PublicKey.GetAddress()

	if err := acc.secretKey.Init(signer.ExportSecretKey(), acc.Address, false); err != nil {
		return Account{}, err
	}
	acc.signer = signer

	se, err := w.encrypt(acc.secretKey.GetBytes())
	if err != nil {
		logger.GetLogger().Println(err)
		return Account{}, err
	}
	acc.EncryptedSecretKey = make([]byte, len(se))
	copy(acc.EncryptedSecretKey, se)

	return acc, nil
}

func GenerateNewAccount(w Wallet, sigName string) (Account, error) {
	if len(w.password) < 1 {
		return Account{}, fmt.Errorf("password cannot be empty")
	}

	var signer oqs.Signature

	// ignore potential errors everywhere
	err := signer.Init(sigName, nil)
	if err != nil {
		return Account{}, err
	}
	pubKey, err := signer.GenerateKeyPair()
	if err != nil {
		return Account{}, err
	}

	acc := EmptyAccount()
	// A random key has no role of its own: it is the wallet's secondary when
	// its scheme is the wallet's secondary scheme, otherwise a primary.
	err = acc.PublicKey.Init(sigName, sigName != w.SigName2, pubKey, w.MainAddress)
	if err != nil {
		return Account{}, err
	}
	acc.Address = acc.PublicKey.GetAddress()

	err = acc.secretKey.Init(signer.ExportSecretKey(), acc.Address, false)
	if err != nil {
		return Account{}, err
	}
	acc.signer = signer

	se, err := w.encrypt(acc.secretKey.GetBytes())
	if err != nil {
		logger.GetLogger().Println(err)
		return Account{}, err
	}
	acc.EncryptedSecretKey = make([]byte, len(se))
	copy(acc.EncryptedSecretKey, se)

	return acc, nil
}

// releaseSigner frees a replaced signer's C context and cleanses the secret
// key it holds (S5-03). The per-scheme archive keeps only the encrypted key;
// any signer built from it later is initialised afresh from that.
var releaseSigner = func(s *oqs.Signature) { s.Clean() }

func (w *Wallet) AddNewEncryptionToActiveWallet(sigName string, primary bool) error {
	// Exclusive lock: this rewrites Account{1,2}.{PublicKey,Address,secretKey,
	// signer} and the scheme name in place; a concurrent Sign must not observe a
	// half-swapped signer/key pair (QWID-2026-18). It calls neither Sign nor
	// StoreJSON, so there is no reentrancy on this lock.
	m := w.lock()
	m.Lock()
	defer m.Unlock()
	return w.addNewEncryptionLocked(sigName, primary)
}

// FollowSchemes makes the wallet's two slots run sigName (primary) and
// sigName2 (secondary), switching only a slot whose scheme differs; true when
// it switched one. A rewind calls it with its target block's schemes (report
// audit/2026-12-20/fork-vote.md): it installs the chain's config, and a
// wallet left on the abandoned branch's key signed nonces that did not count
// until the node was restarted.
func (w *Wallet) FollowSchemes(sigName, sigName2 string) (bool, error) {
	m := w.lock()
	m.Lock()
	defer m.Unlock()
	changed := false
	var errs []error
	for _, slot := range []struct {
		name    string
		primary bool
	}{{sigName, true}, {sigName2, false}} {
		if w.GetSigName(slot.primary) == slot.name {
			continue
		}
		if err := w.addNewEncryptionLocked(slot.name, slot.primary); err != nil {
			errs = append(errs, err)
			continue
		}
		changed = true
	}
	return changed, errors.Join(errs...)
}

// addNewEncryptionLocked is AddNewEncryptionToActiveWallet under the wallet
// lock the caller holds.
func (w *Wallet) addNewEncryptionLocked(sigName string, primary bool) error {
	if len(w.password) < 1 {
		return fmt.Errorf("password cannot be empty")
	}

	// A key the archive already holds for the scheme comes back as it was: a
	// rewind returning to the scheme before an abandoned replacement
	// (FollowSchemes) must sign with the key the chain knows, which the phrase
	// need not derive (a random or migrated key).
	archived := false
	if acc, ok := w.Accounts[sigName]; ok && len(acc.EncryptedSecretKey) > 0 {
		archived = true
	}
	if archived || len(w.EncryptedRecoveryRoot) > 0 {
		var acc Account
		var err error
		if archived {
			acc, err = w.ArchivedAccount(sigName, primary)
		} else {
			acc, err = w.fileSchemeAccount(sigName, primary)
		}
		if err != nil {
			return err
		}
		if primary {
			releaseSigner(&w.Account1.signer)
			w.Account1 = acc
			w.SigName = sigName
		} else {
			releaseSigner(&w.Account2.signer)
			w.Account2 = acc
			w.SigName2 = sigName
		}
		w.normalizeAccountRoles()
		w.setArchivedAccount(sigName, acc)
		return nil
	}
	var signer oqs.Signature
	ew := EmptyWallet(w.WalletNumber, sigName, sigName)
	// ignore potential errors everywhere
	err := signer.Init(sigName, nil)
	if err != nil {
		return err
	}
	installed := false
	defer func() { // (d): a key that did not become the wallet's is freed and cleansed
		if !installed {
			releaseSigner(&signer)
		}
	}()
	var pubKey []byte
	if w.HasSeed() {
		keySeed := DeriveKeySeed(w.seed, sigName, primary)
		defer ZeroBytes(keySeed)
		var drawn int
		pubKey, drawn, err = signer.GenerateKeyPairFromSeed(keySeed)
		if err != nil {
			return err
		}
		logger.GetLogger().Printf("derived the %s key for the new scheme from the recovery phrase (%d RNG bytes)", sigName, drawn)
	} else {
		// Refuse, exactly as the load path does (loadWalletFromStruct's
		// scheme-change branches). Generating a random key here would mint a
		// brand-new, unstaked identity and — because the caller archives it with
		// StoreJSON — persist it, so the load path's refusal would never get the
		// chance to fire on the next restart: it would find the archived entry,
		// take it, and repoint MainAddress at it. The staked identity would be
		// replaced anyway, silently, which is precisely what the refusal exists
		// to prevent. Failing loudly here leaves the node following the chain
		// with no key for the new scheme until the operator intervenes.
		return fmt.Errorf("the network switched signature scheme to %q, but this wallet has no recovery phrase to derive a %q key from; "+
			"generating a random key would silently replace this wallet's staked identity with a new, unstaked one. "+
			"Restore this wallet from its 24-word recovery phrase (preferred), or from a wallet-file backup that already contains a %q key. "+
			"Until then this node cannot produce with %q",
			sigName, sigName, sigName, sigName)
	}
	// The key's MainAddress is the wallet's identity (w.MainAddress), exactly as
	// every other init/load path sets it — NOT an address derived from the new
	// key. Deriving it here detached the announced key from the operator's
	// on-chain identity: StorePubKeyInPatriciaTrie filed it under a stray trie
	// root and the embedded-pubkey verification (pk.MainAddress == sender) could
	// never match, so peers had no way to associate the new key with this node.
	mainAddress := w.MainAddress
	if primary {
		err = w.Account1.PublicKey.Init(sigName, true, pubKey, mainAddress)
		if err != nil {
			return err
		}
		(*w).Account1.Address = w.Account1.PublicKey.GetAddress()
		err = w.Account1.secretKey.Init(signer.ExportSecretKey(), w.Account1.Address, true)
		if err != nil {
			return err
		}
		previous := w.Account1.signer
		(*w).Account1.signer = signer
		installed = true
		releaseSigner(&previous) // S5-03
		(*w).HomePath = ew.HomePath
		// Record WHICH scheme this key belongs to, and archive it. Without this
		// the wallet file ends up internally inconsistent — sig_name naming the
		// old scheme while account_1 holds the new scheme's key — and the load
		// path, which compares scheme NAMES, sees nothing wrong and keeps the
		// mismatched key. The node then signs with an algorithm the chain does
		// not expect, and deleting the chain database does not help because the
		// contradiction lives in the wallet file.
		(*w).SigName = sigName
		w.setArchivedAccount(sigName, w.Account1)
	} else {
		err = w.Account2.PublicKey.Init(sigName, false, pubKey, mainAddress)
		if err != nil {
			return err
		}
		(*w).Account2.Address = w.Account2.PublicKey.GetAddress()
		err = w.Account2.secretKey.Init(signer.ExportSecretKey(), w.Account2.Address, false)
		if err != nil {
			return err
		}
		previous := w.Account2.signer
		(*w).Account2.signer = signer
		installed = true
		releaseSigner(&previous) // S5-03
		// See the primary branch: name and archive the spare's scheme too.
		(*w).SigName2 = sigName
		w.setArchivedAccount(sigName, w.Account2)
	}

	logger.GetLogger().Println(signer.Details())
	return nil
}

func GenerateNewIv() []byte {
	iv := make([]byte, aes.BlockSize)
	if _, err := io.ReadFull(rand.Reader, iv); err != nil {
		panic(err)
	}
	return iv
}

// encrypt encrypts v with AES-256-GCM. GCM is an authenticated (AEAD) mode, so
// ciphertext tampering is detected on decryption (fixes CW-C1). A fresh random
// nonce is generated for every call and prepended to the output, so no two
// encryptions ever reuse a nonce (fixes CW-C2). Output layout: nonce || ciphertext+tag.
// encryptWithKey encrypts v under the given AES key without reading or mutating
// w.passwordBytes. CW-M3: lets ChangePasswordInPlace re-encrypt under the new key
// without toggling the shared field (which raced concurrent passwordBytes readers).
func (w *Wallet) encryptWithKey(key, v []byte) ([]byte, error) {
	return sealGCM(key, v, nil)
}

// sealGCM is encryptWithKey with associated data ad (a wallet file of
// version 2 seals each ciphertext to its place, fieldAD).
func sealGCM(key, v, ad []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return []byte{}, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return []byte{}, err
	}
	// Seal appends the ciphertext (including the auth tag) to nonce, so the
	// returned slice is nonce || ciphertext+tag.
	return gcm.Seal(nonce, nonce, v, ad), nil
}

// openGCM reverses sealGCM: GCM only, no legacy fallback.
func openGCM(key, v, ad []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	ns := gcm.NonceSize()
	if len(v) < ns {
		return nil, fmt.Errorf("wrong password")
	}
	plaintext, err := gcm.Open(nil, v[:ns], v[ns:], ad)
	if err != nil {
		return nil, fmt.Errorf("wrong password")
	}
	return plaintext, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	cb, err := aes.NewCipher(key)
	if err != nil {
		logger.GetLogger().Println("Can not create AES function")
		return nil, err
	}
	gcm, err := cipher.NewGCM(cb)
	if err != nil {
		logger.GetLogger().Println("Can not create GCM function")
		return nil, err
	}
	return gcm, nil
}

func (w *Wallet) encrypt(v []byte) ([]byte, error) {
	return w.encryptWithKey(w.passwordBytes, v)
}

// decrypt reverses encrypt. New wallets are AES-256-GCM; if GCM authentication
// fails it falls back to the legacy AES-CTR format so wallet files written before
// this security fix still load. A wrong password fails both paths.
func (w *Wallet) decrypt(v []byte) ([]byte, error) {
	if _, err := newGCM(w.passwordBytes); err != nil {
		return []byte{}, err
	}
	if plaintext, err := openGCM(w.passwordBytes, v, nil); err == nil {
		return plaintext, nil
	}
	// Legacy fallback: wallets encrypted with the old AES-CTR scheme - only
	// for a file loaded without a kdf_salt, i.e. one that predates the
	// Argon2id migration (S5-04). The load path re-stores it in GCM at once,
	// so for every migrated wallet this unauthenticated, KDF-less format would
	// offer nothing but a fast offline password check.
	if !w.legacyKeys {
		return nil, fmt.Errorf("wrong password")
	}
	return w.decryptLegacyCTR(v)
}

// decryptLegacyCTR decrypts wallet secret keys written with the pre-security-fix
// AES-CTR format (static wallet IV, "validationTag" prefix, dead 16-byte block).
// Kept only so existing wallets migrate transparently; new writes use GCM.
func (w *Wallet) decryptLegacyCTR(v []byte) ([]byte, error) {
	if len(v) < aes.BlockSize || len(w.Iv) == 0 {
		return nil, fmt.Errorf("wrong password")
	}
	cb, err := aes.NewCipher(legacyPasswordToByte(string(w.password)))
	if err != nil {
		return nil, err
	}
	plaintext := make([]byte, len(v)-aes.BlockSize)
	stream := cipher.NewCTR(cb, w.Iv)
	stream.XORKeyStream(plaintext, v[aes.BlockSize:])
	if len(plaintext) < len(common.ValidationTag) ||
		!bytes.Equal(plaintext[:len(common.ValidationTag)], []byte(common.ValidationTag)) {
		return nil, fmt.Errorf("wrong password")
	}
	return plaintext[len(common.ValidationTag):], nil
}

// GetMnemonicWords returns the recovery phrase this wallet was created from.
//
// Note the direction: the phrase is the input the keys were derived from, not an
// encoding of a key. Encoding a post-quantum secret key as a phrase is
// impossible (Falcon-512 is ~1281 bytes against BIP39's 64), which is why
// wallets created before this feature have no phrase and never can (CW-M2).
func (w *Wallet) GetMnemonicWords(primary bool) (string, error) {
	if len(w.passwordBytes) == 0 {
		return "", fmt.Errorf("set the wallet password before the recovery phrase")
	}
	if len(w.EncryptedMnemonic) == 0 {
		return "", fmt.Errorf("this wallet was created without a recovery phrase; " +
			"use the encrypted wallet-file backup instead")
	}
	mnemonic, err := w.decrypt(w.EncryptedMnemonic)
	if err != nil {
		return "", fmt.Errorf("cannot decrypt the recovery phrase: %w", err)
	}
	// string(mnemonic) copies, so the decrypted plaintext can be zeroed right
	// after — same pattern as every other decrypt site in this file (wallet.go
	// loadKeys / ChangePassword / ChangePasswordInPlace).
	words := string(mnemonic)
	ZeroBytes(mnemonic)
	// The phrase covers every scheme and both roles, so `primary` does not select
	// between two phrases — it is kept only so existing callers still compile.
	_ = primary
	return words, nil
}

// RestoreSecretKeyFromMnemonic rebuilds the wallet's keys — both roles, every
// scheme — from a recovery phrase. One phrase covers the whole wallet, so a
// partial restore (only Account1 or only Account2) would leave the stored
// phrase claiming to back up a wallet it cannot actually reconstruct: the
// phrase GetMnemonicWords hands back afterwards must reconstruct BOTH
// accounts, not just the one the caller happened to ask for. `primary` is
// accepted but ignored, for the same reason GetMnemonicWords ignores it —
// existing callers keep compiling; Task 7 updates them to drop the parameter.
// This also makes repeated calls idempotent regardless of the primary value
// passed, which matters because cmd/gui/qtwidgets/wallet.go calls this twice
// in a row (once with primary=true, once with primary=false) to restore one
// wallet.
//
// The whole operation is atomic, including against a derivation failure, not
// just a bad phrase: the phrase is validated and encrypted, and both accounts
// are derived, on a scratch copy of the wallet before anything on w is
// touched. w.seed, w.EncryptedMnemonic, w.Account1, w.Account2 and
// w.MainAddress are only written once every step above has succeeded — so a
// bad phrase, or a derivation failure partway through (for example the
// network having voted in a signature scheme this build of liboqs does not
// support — loadKeys already has to handle exactly that case, see its "has
// neither a stored key ... nor a recovery phrase" error path), leaves w
// exactly as it was. The stored phrase and the keys it backs can never
// disagree.
func (w *Wallet) RestoreSecretKeyFromMnemonic(mnemonic string, primary bool) error {
	_ = primary
	if len(w.passwordBytes) == 0 {
		return fmt.Errorf("set the wallet password before the recovery phrase")
	}
	seed, err := SeedFromMnemonic([]byte(mnemonic))
	if err != nil {
		return err
	}
	enc, err := w.encrypt([]byte(mnemonic))
	if err != nil {
		ZeroBytes(seed)
		return err
	}

	// Derive both accounts on a scratch copy that carries the NEW seed. Wallet
	// is passed by value into GenerateNewAccountFromSeed, and neither it nor
	// DeriveKeySeed mutates the seed slice they're given, so nothing here can
	// touch w — if either derivation fails, w has not been written to at all.
	scratch := *w
	scratch.seed = seed
	acc1, err := GenerateNewAccountFromSeed(scratch, w.SigName, true)
	if err != nil {
		ZeroBytes(seed)
		return err
	}
	acc2, err := GenerateNewAccountFromSeed(scratch, w.SigName2, false)
	if err != nil {
		ZeroBytes(seed)
		return err
	}

	// Every step above succeeded — commit atomically.
	ZeroBytes(w.seed)
	w.seed = seed
	w.EncryptedRecoveryRoot = nil
	w.EncryptedMnemonic = enc
	w.Account1 = acc1
	w.Account2 = acc2
	// Rebuild the per-scheme key archive from scratch. Whatever was in it before
	// belongs to the identity this restore just replaced (or to another wallet
	// entirely) and the new phrase does not derive it; leaving it would put two
	// disagreeing identities in the same file, and the load path would then have
	// to choose between them. The archive now holds exactly the two accounts the
	// phrase derives — a key for any other scheme is re-derived from the seed on
	// demand, which is why dropping the rest loses nothing.
	// (Written secondary-first so that if a chain ever runs the same scheme in
	// both roles, the single surviving entry is the primary one — Account1 is
	// the wallet's identity.)
	w.Accounts = map[string]Account{w.SigName2: acc2}
	w.Accounts[w.SigName] = acc1
	// The identity is the pair of keys the phrase derives under the wallet's
	// schemes; SetIdentityFromAccounts also realigns role metadata (Primary
	// flags, PublicKey.MainAddress) across both accounts - the same fix-up
	// loadKeys applies after reading a wallet off disk, so a restored wallet
	// matches its reloaded form.
	w.SetIdentityFromAccounts()
	return nil
}

// SetIdentityFromAccounts makes the wallet's two current keys its identity
// keys and MainAddress their common.IdentityAddress, and has both keys name
// it (stage 2B, design section 1). Called when a wallet is created or
// restored - never after a scheme change, which leaves the identity as it
// was. The address does not depend on which scheme is paused: an account
// opens with either key.
func (w *Wallet) SetIdentityFromAccounts() {
	w.normalizeAccountRoles()
	// Key ids are 20-byte values: the slot flag is not part of them (and a
	// JSON round trip of an Address does not keep it).
	w.IdentityKeys = [2]common.Address{
		{ByteValue: w.Account1.Address.ByteValue, Primary: true},
		{ByteValue: w.Account2.Address.ByteValue, Primary: true},
	}
	w.MainAddress = common.IdentityAddress(w.Account1.Address, w.Account2.Address)
	w.normalizeAccountRoles()
}

// setArchivedAccount records acc as the per-scheme archive entry for sigName,
// replacing whatever was there. Called after deriving a key from the seed so the
// archive is refreshed with the entry the phrase actually derives instead of
// keeping a stale one next to it; the map is created if the wallet was
// unmarshalled from JSON without an "accounts" object (nil map).
func (w *Wallet) setArchivedAccount(sigName string, acc Account) {
	if w.Accounts == nil {
		w.Accounts = map[string]Account{}
	}
	// The archive owns ciphertext. Keeping the live signer's pointers here
	// would leave this entry aliased to a key cleansed during a scheme change.
	if len(acc.EncryptedSecretKey) > 0 {
		acc.signer = oqs.Signature{}
		acc.secretKey = common.PrivKey{}
	}
	w.Accounts[sigName] = acc
}

// normalizeAccountRoles sets the primary/secondary role metadata (the Primary
// flags and PublicKey.MainAddress) consistently across the wallet's two accounts:
// Account1 is primary, Account2 secondary. This mirrors the canonical state that
// loadKeys produces after loading a wallet from disk, so a freshly generated
// wallet equals its own reloaded form (OB-122). GenerateNewAccount cannot set
// these at creation time (w.MainAddress is unknown when Account1 is generated,
// and accounts are created with primary=false), which is why the persist path
// normalizes them here. secretKey is not persisted, but its Primary flag is part
// of the in-memory identity compared by callers, so it is normalized too.
func (w *Wallet) normalizeAccountRoles() {
	w.MainAddress.Primary = true
	w.Account1.Address.Primary = true
	w.Account2.Address.Primary = false
	w.Account1.PublicKey.Address.Primary = true
	w.Account2.PublicKey.Address.Primary = false
	w.Account1.PublicKey.Primary = true
	w.Account2.PublicKey.Primary = false
	w.Account1.PublicKey.MainAddress = w.MainAddress
	w.Account2.PublicKey.MainAddress = w.MainAddress
	w.Account1.secretKey.Primary = true
	w.Account2.secretKey.Primary = false
}

// StoreJSON writes the wallet file. When the file on disk holds a key, or a
// recovery phrase, that the new content lacks (a restore, a recreate, a new
// wallet over an occupied number), a copy of it is kept first
// (wallet<n>.json.pre-replace-<time>, ReplacedFileBackup); if the copy cannot
// be made nothing is written. A re-save of the same keys copies nothing.
func (w *Wallet) StoreJSON() error {
	return written(w.storeJSON("pre-replace", backupChangedKeys))
}

// StoreNewJSON publishes a new wallet only if its number is still unused.
func (w *Wallet) StoreNewJSON() error {
	return written(w.storeJSON("", createOnly))
}

// ErrNotDurable: the wallet file was written and renamed into place, but its
// directory could not be synced, so a power cut may still bring back the file
// it replaced. Only ChangePasswordInPlace returns it.
var ErrNotDurable = errors.New("wallet written, but not yet durable")

// written is what the writers other than ChangePasswordInPlace return: a file
// in place whose directory did not sync counts as written, with a WARNING.
func written(err error) error {
	if errors.Is(err, ErrNotDurable) {
		logger.GetLogger().Println("WARNING:", err)
		return nil
	}
	return err
}

// syncDir makes a rename in dir durable; a variable so a test can fail it.
var syncDir = func(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// SyncDir makes a rename in dir durable, through syncDir. A test replaces it
// to fail one caller's sync and leave a wallet file's own write alone.
var SyncDir = func(dir string) error { return syncDir(dir) }

// StoreJSONReplacing writes the wallet file after keeping a copy of the file
// it replaces, if one exists, labelled label, whatever it holds. It returns
// the copy's path ("" when there was no file). For tools that knowingly
// replace a wallet (cmd/generateNewWallet's confirmed overwrite,
// cmd/resetWallet).
func (w *Wallet) StoreJSONReplacing(label string) (string, error) {
	if err := written(w.storeJSON(label, backupExisting)); err != nil {
		return "", err
	}
	return w.replacedBackup, nil
}

// ReplacedFileBackup is the copy the last write of this wallet kept of the
// file it replaced, "" when it kept none.
func (w *Wallet) ReplacedFileBackup() string {
	return w.replacedBackup
}

type walletSaveMode uint8

const (
	backupChangedKeys walletSaveMode = iota
	backupExisting
	createOnly
)

func (w *Wallet) storeJSON(backupLabel string, mode walletSaveMode) error {
	// Exclusive lock: StoreJSON re-encrypts and rewrites Account{1,2}.
	// EncryptedSecretKey and the archive map, which must not race a concurrent
	// scheme-change rewrite or Wipe (QWID-2026-18). It is never called while this
	// wallet's lock is already held (Sign/Wipe/AddNewEncryption do not call it),
	// so there is no reentrancy.
	m := w.lock()
	m.Lock()
	defer m.Unlock()
	if w.GetSecretKey().GetBytes() == nil {
		return fmt.Errorf("you need load wallet first")
	}

	// Create the wallet file path
	walletFile := filepath.Join(w.HomePath, "wallet"+strconv.Itoa(int(w.WalletNumber)))
	logger.GetLogger().Println("walletFile:", walletFile+".json")

	se, err := w.encrypt(w.Account1.secretKey.GetBytes())
	if err != nil {
		logger.GetLogger().Println(err)
		return err
	}

	w.Account1.EncryptedSecretKey = make([]byte, len(se))
	copy(w.Account1.EncryptedSecretKey, se)

	se, err = w.encrypt(w.Account2.secretKey.GetBytes())
	if err != nil {
		logger.GetLogger().Println(err)
		return err
	}

	w.Account2.EncryptedSecretKey = make([]byte, len(se))
	copy(w.Account2.EncryptedSecretKey, se)

	// Archive the two live accounts under their scheme names, if the archive does
	// not already carry an entry for them. Done AFTER the re-encryption above so
	// the archived struct carries the ciphertext just written, not the previous
	// one. setArchivedAccount also creates the map, which a wallet unmarshalled
	// from a JSON file without an "accounts" object does not have (a nil map here
	// used to panic on assignment).
	if _, ok := w.Accounts[w.SigName]; !ok {
		logger.GetLogger().Println("wallet carried no archive entry for the primary scheme; adding it")
		w.setArchivedAccount(w.SigName, w.Account1)
	}
	if _, ok := w.Accounts[w.SigName2]; !ok {
		logger.GetLogger().Println("wallet carried no archive entry for the secondary scheme; adding it")
		w.setArchivedAccount(w.SigName2, w.Account2)
	}

	// Refresh the per-scheme key archive.
	//
	// OB-55. This loop used to do, for EVERY entry:
	//
	//	se, _ := w.encrypt(v.secretKey.GetBytes())
	//	copy(w.Accounts[k].EncryptedSecretKey, se)
	//
	// which silently destroyed the archive of any wallet loaded from disk, on
	// every single save. Two mistakes compounded:
	//
	//  1. Account.secretKey is unexported, so it is never marshalled and never
	//     restored: for an entry read back from the wallet file it is the zero
	//     value. Encrypting it produced a ~28-byte GCM blob of nothing at all,
	//     not the key.
	//  2. copy() writes min(len(dst), len(src)) bytes, so those 28 bytes were
	//     spliced over the HEAD of the real ~1300-byte ciphertext, leaving the
	//     tail in place. The result authenticates against nothing and can never
	//     be decrypted again, by any password. (The damage was invisible for
	//     entries created in the same session, where secretKey is live and the
	//     two blobs happen to be the same length, so copy() was a full
	//     overwrite — which is why this survived so long.)
	//
	// copy() was used because a field of a map value is not addressable in Go
	// (w.Accounts[k].EncryptedSecretKey = se does not compile). The fix is to
	// take the struct out, change it, and put it back.
	//
	// The empty-secretKey case must not be re-encrypted at all: StoreJSON never
	// changes the password, so an entry read off disk already holds correct
	// ciphertext under the CURRENT key and the right thing to do with it is
	// nothing. Re-encrypting under a *different* password is exclusively
	// ChangePassword's and ChangePasswordInPlace's job, and both do it by
	// decrypting under the old key first — the empty secretKey is no substitute.
	for k, v := range w.Accounts {
		sk := v.secretKey.GetBytes()
		if len(sk) == 0 {
			// Loaded from disk and never unlocked into this entry: leave the
			// stored ciphertext exactly as it is.
			continue
		}
		se, err := w.encrypt(sk)
		if err != nil {
			logger.GetLogger().Println(err)
			return err
		}
		v.EncryptedSecretKey = se
		w.Accounts[k] = v
	}

	// EncryptedMnemonic is deliberately NOT re-encrypted here. It is only ever
	// correct to re-encrypt it against a *specific* old/new key pair, which only
	// ChangePassword and ChangePasswordInPlace know; StoreJSON only ever sees the
	// current password, so trying to "refresh" the encryption here by decrypting
	// under the current key and re-encrypting under the same current key is pure
	// churn on the normal path. Worse, during ChangePasswordInPlace's transition
	// window w.passwordBytes is already the *new* key while EncryptedMnemonic is
	// still under the *old* one, so a decrypt attempted here would fail, and a
	// swallowed failure used to persist an unopenable phrase permanently. Both
	// password-change functions now re-encrypt EncryptedMnemonic explicitly
	// before calling StoreJSON, so by the time we get here it is already correct
	// under the current key (or absent, for legacy wallets). sealedFile, below,
	// opens every ciphertext under the current key to seal it to its place in
	// the file (version 2) and writes nothing when one does not open: a swallowed
	// failure can no longer persist an unopenable phrase.

	// OB-122: normalize account role metadata before persisting so a freshly
	// generated wallet is identical to its own reloaded form. GenerateNewAccount
	// cannot set these for Account1 (w.MainAddress is not yet known when Account1
	// is created, and it is created with the secondary/primary=false role), so
	// without this a fresh wallet diverges from loadKeys' normalized output on
	// PublicKey.MainAddress and the primary/secondary flags. MainAddress and the
	// Primary flags are part of the pubkey/tx identity. Loaded wallets already
	// normalize on load, so this does not change on-wire behavior for existing
	// wallets — it only makes the pre-store in-memory/persisted state consistent.
	w.normalizeAccountRoles()

	// Marshal the wallet to JSON
	f, err := w.sealedFile()
	if err != nil {
		logger.GetLogger().Println(err)
		return err
	}
	wm, err := json.MarshalIndent(f, "", "    ")
	if err != nil {
		logger.GetLogger().Println(err)
		return err
	}
	// The test write guard runs before anything is created on disk.
	if err := checkWrite(walletFile + ".json"); err != nil {
		return err
	}
	// Never replace a file holding keys this content lacks without a copy.
	w.replacedBackup = ""
	if mode != createOnly {
		backup, err := backupBeforeReplacing(walletFile+".json", w, backupLabel, mode == backupExisting)
		if err != nil {
			return err
		}
		w.replacedBackup = backup
	}
	// Create wallet directory if it doesn't exist (0700: owner-only, CW-H3)
	if err := os.MkdirAll(w.HomePath, 0700); err != nil {
		return err
	}

	// Write the wallet atomically (QWID-2026-04): a crash, power loss, short
	// write, or full disk mid-write must never leave a truncated or empty
	// wallet — for a phrase-less website wallet that is unrecoverable fund loss.
	// atomicWriteFile writes a sibling temp file, fsyncs it, and renames it over
	// the destination, so a reader always sees either the old complete file or
	// the new complete file. The rename also replaces the inode, so a legacy
	// 0644 wallet is repaired to 0600 on the next save. Two concurrent website
	// logins can no longer truncate the same file at once — each renames its own
	// complete temp file, last writer wins with an intact result.
	err = atomicPublishFile(walletFile+".json", wm, 0600, mode == createOnly)
	if err != nil && !errors.Is(err, ErrNotDurable) {
		return err
	}
	w.Version = walletFileVersion // in place, durable or not
	return err
}

// atomicWriteFile writes data to path via a same-directory temp file that is
// flushed to disk and then atomically renamed over the destination. On success
// the destination carries exactly perm (repairing legacy permissions, since the
// rename installs a fresh inode) and the containing directory is fsynced so the
// rename itself is durable. On any error the temp file is removed and the
// existing destination is left untouched.
func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	return written(atomicPublishFile(path, data, perm, false))
}

func atomicPublishFile(path string, data []byte, perm os.FileMode, exclusive bool) error {
	if err := checkWrite(path); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	// os.CreateTemp creates the file 0600, so there is no window in which the
	// wallet material is world-readable.
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	removeTmp := true
	defer func() {
		if removeTmp {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if exclusive {
		// A hard link publishes the complete file and atomically refuses an occupied name.
		if err := os.Link(tmpName, path); err != nil {
			return err
		}
	} else {
		if err := os.Rename(tmpName, path); err != nil {
			return err
		}
		// Rename succeeded: the temp path no longer exists, so the deferred cleanup
		// must not run (it would race a subsequent writer's temp of the same name).
		removeTmp = false
	}
	// Belt-and-suspenders against umask having widened the temp file's mode.
	if err := os.Chmod(path, perm); err != nil {
		return err
	}
	// fsync the directory so the rename survives a crash right after it.
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("%w: %s: %v", ErrNotDurable, path, err)
	}
	return nil
}

// LoadJSONFromDir loads a wallet from a custom directory path.
func LoadJSONFromDir(walletDir string, walletNumber uint8, password string, sigName, sigName2 string) (*Wallet, error) {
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
	p := []byte(password)
	defer ZeroBytes(p)
	return loadWalletFromStruct(&w, walletFile, walletDir, p, sigName, sigName2, nil)
}

// ErrSchemesUnknown: a wallet load was asked under an empty scheme name.
var ErrSchemesUnknown = errors.New("the signature schemes in force are not known - no wallet is loaded")

// StoredSchemesOfWallet is the pair of schemes wallet walletNumber's file was
// stored under (its sig_name / sig_name_2), read without its password and
// without loading it: what a front end loads it under when it cannot learn
// the schemes in force, so the file is never rewritten for a scheme change.
func StoredSchemesOfWallet(walletNumber uint8) (string, string, error) {
	ew := EmptyWallet(walletNumber, "", "")
	data, err := os.ReadFile(filepath.Join(ew.HomePath, "wallet"+strconv.Itoa(int(walletNumber))+".json"))
	if err != nil {
		return "", "", err
	}
	var stored struct {
		SigName  string `json:"sig_name"`
		SigName2 string `json:"sig_name_2"`
	}
	if err := json.Unmarshal(data, &stored); err != nil {
		return "", "", err
	}
	if stored.SigName == "" || stored.SigName2 == "" {
		return "", "", fmt.Errorf("wallet %d names no signature schemes", walletNumber)
	}
	return stored.SigName, stored.SigName2, nil
}

// LoadJSON if height >= 0 current wallet will be replaced by latest but not larger than height
func LoadJSON(walletNumber uint8, password string, sigName, sigName2 string) (*Wallet, error) {
	p := []byte(password)
	defer ZeroBytes(p)
	return loadJSON(walletNumber, p, sigName, sigName2)
}

// loadJSON is LoadJSON with the password as bytes; it never zeroes or keeps
// the caller's slice.
func loadJSON(walletNumber uint8, password []byte, sigName, sigName2 string) (*Wallet, error) {
	if len(password) == 0 {
		return nil, fmt.Errorf("password cannot be empty")
	}

	ew := EmptyWallet(walletNumber, sigName, sigName2)
	homePath := ew.HomePath

	walletFile := filepath.Join(homePath, "wallet"+strconv.Itoa(int(walletNumber))+".json")
	data, err := os.ReadFile(walletFile)
	if err != nil {
		return nil, err
	}
	var w Wallet
	if err := json.Unmarshal(data, &w); err != nil {
		return nil, err
	}
	// The file read is the file written back, whatever wallet_number it states.
	w.HomePath = homePath
	w.WalletNumber = walletNumber
	return loadWalletFromStruct(&w, walletFile, homePath, password, sigName, sigName2, nil)
}

// loadWalletFromStruct unlocks a wallet read from srcFile and stores it back.
// fill, when not nil, runs once the password and seed are set and before the
// identity check (CompleteIdentityKeys adds a missing key there). A file
// without identity keys is moved to the identity of its two stored keys,
// after a copy of srcFile is kept (stage 2B).
func loadWalletFromStruct(w *Wallet, srcFile, homePath string, password []byte, sigName, sigName2 string, fill func(*Wallet) error) (_ *Wallet, err error) {
	// An empty scheme name is no scheme (stage 3E section 6, fix round 2): a
	// front end that does not know the schemes in force - its node silent,
	// or its liboqs refused - must not load, or the scheme-change branch
	// below would take "" for the chain's new scheme. Nothing is read or
	// written.
	if sigName == "" || sigName2 == "" {
		return nil, ErrSchemesUnknown
	}
	// The version field alone picks the path (fileFormat.go), never both.
	if w.Version > walletFileVersion {
		return nil, fmt.Errorf("wallet %d: its file is of version %d, which a newer wallet program wrote - upgrade this one", w.WalletNumber, w.Version)
	}
	v1 := w.Version < fileVersionWithPlaces
	// A file from before protocol 3G-1 (version 2 or earlier) moves to version
	// 3 on this load: its key ids and address are made anew (reidentify).
	old := w.Version < walletFileVersion
	// A file without a kdf_salt predates the Argon2id migration and may hold
	// legacy AES-CTR ciphertexts (S5-04); check before SetPassword creates one.
	w.legacyKeys = len(w.KdfSalt) == 0
	w.setPassword(password)
	// CRYPTOIMPL-10: from here on the load holds secrets - the password and
	// its key, the seed, decrypted secret keys and their signers. The caller
	// of a failed load never gets the wallet, so it is wiped here.
	defer func() {
		if err != nil {
			w.Wipe()
		}
	}()

	if !v1 {
		if err := w.openFile(); err != nil {
			return nil, err
		}
	}
	if old {
		if err := w.reidentify(); err != nil {
			return nil, err
		}
	}

	// Recover the seed before anything can need it: the scheme-change branches
	// below generate keys, and with a seed those must be derived, not random.
	if len(w.EncryptedMnemonic) > 0 {
		seed, err := w.storedSeed(v1)
		switch {
		case err == nil:
			w.seed = seed
		case v1:
			// Moving to file version 2: a phrase that does not open, does not
			// parse or derives none of the wallet's keys is not carried.
			w.EncryptedMnemonic = nil
			w.leaveOut("recovery phrase", err)
		default:
			logger.GetLogger().Println("stored recovery phrase is not valid, continuing without a seed:", err)
		}
	}

	if fill != nil {
		if err := fill(w); err != nil {
			return nil, err
		}
	}
	// The identity: checked here for a file that names it. A legacy file
	// (no identity keys) takes it from the two keys the load ENDS with -
	// after the scheme-change branches below - which are the keys it signs
	// with on this chain (final review client I1: the identity of stored
	// keys of schemes the chain does not use could never be opened). Never
	// recomputed afterwards.
	legacy := zeroIdentityKeys(w.IdentityKeys)
	if !legacy {
		if err := w.migrateToIdentity(); err != nil {
			return nil, err
		}
	}

	// Follow a change of the PRIMARY scheme regardless of its pause state, for
	// the same reason as the spare branch below — and here it is not merely a
	// missed update but a deadlock. A primary replacement can only be voted in
	// while the primary is paused, so gating adoption on "not paused" meant the
	// wallet never derived a key for the incoming scheme: it could not register
	// that key (registration needs a transaction signed with it), and could not
	// sign anything once the pause lifted. The wallet kept the superseded key and
	// looked healthy while being unable to act.
	if w.SigName != sigName {
		if legacy {
			w.keepStoredKeyInArchive(w.SigName, w.Account1)
		}
		w.SigName = sigName
		// The seed outranks the per-scheme key archive, and is consulted FIRST.
		// For a seeded wallet the phrase defines the identity: derivation is
		// self-verifying (the same phrase always yields the same key), so an
		// archive entry that disagrees is by definition stale (written before a
		// restore) or foreign (copied in from another wallet). Taking the
		// archive first, as this used to, meant that after
		// RestoreSecretKeyFromMnemonic the wallet loaded its PRE-restore
		// identity back — silently, and with MainAddress repointed at it.
		if w.HasSeed() {
			acc, err := GenerateNewAccountFromSeed(*w, sigName, true)
			if err != nil {
				return nil, err
			}
			w.Account1 = acc
			copy(w.Account1.EncryptedSecretKey[:], acc.EncryptedSecretKey[:])
			w.setArchivedAccount(sigName, acc)
		} else if len(w.EncryptedRecoveryRoot) > 0 {
			acc, err := w.fileSchemeAccount(sigName, true)
			if err != nil {
				return nil, err
			}
			acc.signer.Clean()
			acc.secretKey.Cleanse()
			w.Account1 = acc
			w.setArchivedAccount(sigName, acc)
		} else if a, ok := w.Accounts[sigName]; ok {
			w.Account1 = a
			copy(w.Account1.EncryptedSecretKey[:], a.EncryptedSecretKey[:])
		} else {
			// No stored key for the new scheme and no recovery phrase to derive
			// one from: generating a random key here would silently hand this
			// wallet a brand-new, unstaked identity (loadWalletFromStruct later
			// overwrites MainAddress from Account1.Address). Refuse instead.
			// The recovery phrase is the reliable route (StoreJSON's per-scheme
			// key archive can itself go stale across reloads, a separate,
			// pre-existing issue), so lead with that and mention a file backup
			// only as a secondary option.
			if legacy {
				return nil, w.legacyWithoutChainKeyError("primary", sigName, sigName2)
			}
			return nil, fmt.Errorf("the network switched primary signature scheme to %q, but this wallet has neither a stored key for %q nor a recovery phrase to derive one from; restore this wallet from its 24-word recovery phrase (preferred), or from a wallet-file backup taken after a %q key was already present", sigName, sigName, sigName)
		}
	}
	// Follow a change of the SPARE scheme regardless of its pause state. The
	// spare is paused precisely because it is held in reserve, so gating this on
	// "not paused" meant the wallet never derived a key for a newly voted-in
	// spare — and the spare's key must already be registered on-chain before the
	// primary can be paused, which is the one moment the spare is needed.
	if w.SigName2 != sigName2 {
		if legacy {
			w.keepStoredKeyInArchive(w.SigName2, w.Account2)
		}
		w.SigName2 = sigName2
		// Seed first — see the matching comment in the primary branch above.
		if w.HasSeed() {
			acc, err := GenerateNewAccountFromSeed(*w, sigName2, false)
			if err != nil {
				return nil, err
			}
			w.Account2 = acc
			copy(w.Account2.EncryptedSecretKey[:], acc.EncryptedSecretKey[:])
			w.setArchivedAccount(sigName2, acc)
		} else if len(w.EncryptedRecoveryRoot) > 0 {
			acc, err := w.fileSchemeAccount(sigName2, false)
			if err != nil {
				return nil, err
			}
			acc.signer.Clean()
			acc.secretKey.Cleanse()
			w.Account2 = acc
			w.setArchivedAccount(sigName2, acc)
		} else if a, ok := w.Accounts[sigName2]; ok {
			w.Account2 = a
			copy(w.Account2.EncryptedSecretKey[:], a.EncryptedSecretKey[:])
		} else {
			// See the matching comment in the primary branch above.
			if legacy {
				return nil, w.legacyWithoutChainKeyError("secondary", sigName, sigName2)
			}
			return nil, fmt.Errorf("the network switched secondary signature scheme to %q, but this wallet has neither a stored key for %q nor a recovery phrase to derive one from; restore this wallet from its 24-word recovery phrase (preferred), or from a wallet-file backup taken after a %q key was already present", sigName2, sigName2, sigName2)
		}
	}

	// A legacy file: the identity of the keys the load ended with.
	if legacy {
		if err := w.migrateToIdentity(); err != nil {
			return nil, err
		}
	}

	// Try to init Account1 - always try, tolerate failure if encryption is paused
	account1OK := false
	if len(w.Account1.EncryptedSecretKey) > 0 {
		ds, err := w.decryptSecretKey(w.Account1.EncryptedSecretKey, w.SigName)
		if err == nil {
			var signer oqs.Signature
			err = signer.Init(w.SigName, ds)
			if err == nil {
				w.Account1.signer = signer
				err = w.Account1.secretKey.Init(ds, w.Account1.Address, true)
				if err == nil {
					account1OK = true
				}
			}
		}
		if !account1OK {
			if !common.IsPaused() {
				logger.GetLogger().Println("Account1 init failed:", err)
				return nil, fmt.Errorf("Account1 init failed: %v", err)
			}
			logger.GetLogger().Println("Account1 init failed (1st encryption paused, OK):", err)
		}
	} else if !common.IsPaused() {
		return nil, fmt.Errorf("Account1 encrypted secret key is empty")
	}

	// Try to init Account2 - always try, tolerate failure if encryption is paused
	account2OK := false
	if len(w.Account2.EncryptedSecretKey) > 0 {
		ds, err := w.decryptSecretKey(w.Account2.EncryptedSecretKey, w.SigName2)
		if err == nil {
			var signer2 oqs.Signature
			err = signer2.Init(w.SigName2, ds)
			if err == nil {
				w.Account2.signer = signer2
				err = w.Account2.secretKey.Init(ds, w.Account2.Address, false)
				if err == nil {
					account2OK = true
				}
			}
		}
		if !account2OK {
			// Not tolerated when the spare is paused, unlike Account1's mirror
			// branch. Account1 may fail while the PRIMARY is paused because the
			// spare has taken over signing; the spare has no such stand-in. A
			// wallet whose spare key is unusable looks healthy right up to the
			// moment the primary is paused, and then cannot sign at all —
			// which is exactly when it is too late to fix.
			logger.GetLogger().Println("Account2 init failed:", err)
			return nil, fmt.Errorf("Account2 (spare scheme %s) init failed, and the spare must stay ready: %v", w.SigName2, err)
		}
	} else {
		return nil, fmt.Errorf("Account2 (spare scheme %s) encrypted secret key is empty, and the spare must stay ready", w.SigName2)
	}

	if !account1OK && !account2OK {
		return nil, fmt.Errorf("failed to load both accounts")
	}
	// CRYPTOIMPL-08: the public side of the file is not under the password.
	// Before anything is written, every live key must make its own address
	// and sign under its own public key, and every identity key must be one
	// the wallet holds. Skipped while liboqs is refused (nothing signs then).
	if oqs.KnownAnswerRefusal() == nil {
		if err := w.checkHeldKeys(account1OK); err != nil {
			return nil, err
		}
	}

	w.MainAddress.Primary = true
	w.Account1.Address.Primary = true
	w.Account2.Address.Primary = false
	w.Account1.PublicKey.Address.Primary = true
	w.Account2.PublicKey.Address.Primary = false
	w.Account1.PublicKey.Primary = true
	w.Account2.PublicKey.Primary = false

	// MainAddress is the identity of IdentityKeys (checked or set above).
	// After a signature-scheme change Account1/Account2 hold keys of the new
	// schemes, whose ids are not identity keys: that is the normal state, and
	// the address does not follow them.
	for i, acc := range []Account{w.Account1, w.Account2} {
		if len(acc.PublicKey.GetBytes()) > 0 && acc.Address.ByteValue != w.IdentityKeys[i].ByteValue {
			logger.GetLogger().Printf("slot %d signs with key %s, not the identity key %s it was created with (a scheme change since)",
				i+1, acc.Address.GetHex(), w.IdentityKeys[i].GetHex())
		}
	}

	// Ensure MainAddress is set on PublicKeys (may be empty from older wallet JSON)
	w.Account1.PublicKey.MainAddress = w.MainAddress
	w.Account2.PublicKey.MainAddress = w.MainAddress

	w.Account1.secretKey.Address.Primary = true
	w.Account2.secretKey.Address.Primary = false
	w.Account1.secretKey.Primary = true
	w.Account2.secretKey.Primary = false

	w.HomePath = homePath
	// A file from before the Argon2id salt: archived keys that are not live
	// in memory keep their AES-CTR ciphertext through StoreJSON, and once this
	// load sets legacyKeys false nothing could decrypt them again. Re-encrypt
	// them now, in memory; the copy below is still taken from disk.
	if w.legacyKeys {
		w.reencryptLegacyArchive()
	}
	// A legacy file is copied before it is rewritten under its identity: if
	// the copy cannot be made, nothing is written and the load fails.
	var migrationBackup string
	if w.migration != nil && !w.migration.KeyRule {
		b, err := backupWalletFile(srcFile, "pre-identity")
		if err != nil {
			return nil, err
		}
		migrationBackup = b
	}
	// QWID-2026-04 (annex): propagate the persist error instead of discarding
	// it. On a scheme-change load branch a newly derived key exists only in
	// memory until this write lands; swallowing the error left the wallet
	// believing it had saved a key it had not, so a later crash lost it with no
	// warning. The write is now atomic (see StoreJSON), so surfacing the error
	// is the only remaining gap. (The write still runs on every load because
	// StoreJSON re-encrypts under a fresh GCM nonce each time, making a
	// "changed?" byte comparison meaningless; atomicity, not skipping, is what
	// removes the corruption window.)
	//
	// A file of the earlier format moves to version 2 here, through a copy of
	// it kept first (pre-v2, created exclusively, never overwritten); what it
	// does not carry is reported with the address move (AddressMigration).
	var v2Backup string
	if v1 {
		w.carryV1()
	}
	if old {
		v2Backup, err = w.StoreJSONReplacing("pre-v3")
	} else {
		err = w.StoreJSON()
	}
	if err != nil {
		logger.GetLogger().Println("failed to persist wallet after load:", err)
		return nil, err
	}
	w.legacyKeys = false // re-stored in GCM under the Argon2id key
	if w.migration != nil {
		w.migration.Backup = migrationBackup
		if w.migration.KeyRule {
			w.migration.Backup = v2Backup
		}
	}
	for _, line := range w.leftOutLog {
		logger.GetLogger().Println(line)
	}
	if len(w.leftOut) > 0 {
		if w.migration == nil {
			w.migration = &AddressMigration{Old: w.MainAddress, New: w.MainAddress}
		}
		w.migration.LeftOut, w.migration.V2Backup = w.leftOut, v2Backup
	}
	if w.migration != nil {
		logger.GetLogger().Println(w.migration.Notice())
	}
	logger.GetLogger().Println("MainAddress:", w.MainAddress.GetHex())
	return w, nil
}

func (w *Wallet) ChangePassword(password, newPassword string) error {
	if w.passwordBytes == nil {
		return fmt.Errorf("you need load wallet first")
	}
	if err := ValidatePasswordStrength(newPassword); err != nil {
		return err
	}
	if !bytes.Equal(w.deriveKey([]byte(password)), w.passwordBytes) {
		return fmt.Errorf("current password is not valid")
	}

	globalMutex.Lock()
	defer globalMutex.Unlock()

	// w2 gets its OWN copy of the per-scheme archive map. Handing it w.Accounts
	// directly (as this used to) meant the re-encryption below rewrote w's own
	// entries in place, so any failure between here and the reload at the end left
	// w holding new-key ciphertext while w.passwordBytes was still the old key. w
	// picks the archive back up from the reloaded wallet once the change has
	// actually landed on disk.
	accounts := make(map[string]Account, len(w.Accounts))
	for k, v := range w.Accounts {
		accounts[k] = v
	}
	w2 := Wallet{
		Iv:           w.Iv,
		HomePath:     w.HomePath,
		WalletNumber: w.WalletNumber,
		MainAddress:  w.MainAddress,
		IdentityKeys: w.IdentityKeys,
		SigName:      w.SigName,
		SigName2:     w.SigName2,
		Account1:     w.Account1,
		Account2:     w.Account2,
		Accounts:     accounts,
	}
	// Fresh Argon2id salt + key for the new password (KdfSalt left nil so
	// SetPassword generates one).
	w2.SetPassword(newPassword)
	// (d): w2 shares w's live accounts, so it is never wiped whole; its own
	// password and key are zeroed on every exit (w takes the reloaded copy's).
	defer func() {
		ZeroBytes(w2.password)
		ZeroBytes(w2.passwordBytes)
	}()
	root, rootErr := w.reencryptRecoveryRoot(w2.passwordBytes)
	if rootErr != nil {
		return rootErr
	}
	w2.EncryptedRecoveryRoot = root

	// Re-encrypt the per-scheme key archive under the new key. OB-55: the write
	// back is an assignment, not `copy(w2.Accounts[k].EncryptedSecretKey, se)` —
	// see the long note in StoreJSON for why that truncating copy was destroying
	// archives.
	for k, v := range accounts {
		if err := func() error {
			var plain []byte
			if sk := v.secretKey.GetBytes(); len(sk) > 0 {
				// Unlocked in this session: authoritative, and needs no decrypt.
				// Never cleansed here — it is the live key, not a copy.
				plain = sk
			} else {
				ds, err := w.decrypt(v.EncryptedSecretKey)
				if err != nil {
					// The password was already verified against w.passwordBytes
					// above, so this is not a wrong password: this one archived
					// blob cannot be opened. Leave it out and carry on with the
					// password change.
					//
					// An archived key blob may simply be under an older password
					// (an earlier password change that hit this same path), in
					// which case its plaintext is still recoverable offline. A
					// wallet file of version 2 cannot hold a ciphertext the wallet
					// key does not open (sealedFile refuses to write one), and the
					// pre-replace copy StoreJSON keeps of a file holding a key the
					// new content lacks still holds it: leaving it out is never the
					// one irreversible act of an otherwise routine operation.
					//
					// Aborting is not an option either: that is exactly the
					// behaviour that has left wallets damaged by this very bug
					// unable to change their password at all.
					logger.GetLogger().Printf("WARNING: the archived key for signature scheme %q cannot be decrypted "+
						"with the current (verified correct) password: %v. It cannot be sealed in the rewritten file, "+
						"so it is left out of it; the copy of the file kept beside it (pre-replace) still holds it. "+
						"The wallet's live keys are unaffected and the password change continues. "+
						"If the network ever switches to %q this wallet will refuse to load until it is restored from "+
						"its recovery phrase or that copy", k, err, k)
					delete(accounts, k)
					return nil
				}
				defer func() { // CW-H2: cleanse the ephemeral decrypted key
					if len(ds) > 0 {
						oqs.MemCleanse(ds)
					}
				}()
				plain = ds
			}
			se, err := w2.encrypt(plain)
			if err != nil {
				logger.GetLogger().Println(err)
				return err
			}
			v.EncryptedSecretKey = se
			accounts[k] = v
			return nil
		}(); err != nil {
			return err
		}
	}

	// Re-encrypt Account1 and Account2 with the new password
	if len(w2.Account1.EncryptedSecretKey) > 0 {
		ds, err := w.decrypt(w.Account1.EncryptedSecretKey)
		if err != nil {
			return fmt.Errorf("failed to decrypt Account1: %v", err)
		}
		defer func() { // CW-H2: cleanse the ephemeral decrypted key
			if len(ds) > 0 {
				oqs.MemCleanse(ds)
			}
		}()
		se, err := w2.encrypt(ds)
		if err != nil {
			return fmt.Errorf("failed to encrypt Account1: %v", err)
		}
		w2.Account1.EncryptedSecretKey = se
	}
	if len(w2.Account2.EncryptedSecretKey) > 0 {
		ds, err := w.decrypt(w.Account2.EncryptedSecretKey)
		if err != nil {
			return fmt.Errorf("failed to decrypt Account2: %v", err)
		}
		defer func() { // CW-H2: cleanse the ephemeral decrypted key
			if len(ds) > 0 {
				oqs.MemCleanse(ds)
			}
		}()
		se, err := w2.encrypt(ds)
		if err != nil {
			return fmt.Errorf("failed to encrypt Account2: %v", err)
		}
		w2.Account2.EncryptedSecretKey = se
	}

	// Carry the recovery phrase across the password change, re-encrypted under
	// w2's new key. Without this, w2 (built field by field above) never gets an
	// EncryptedMnemonic at all and the phrase backup is silently lost forever
	// (PBKDF2 is one-way, so it can never be recovered from the seed).
	//
	// If it fails to decrypt under the just-verified-correct old password, the
	// phrase was already unrecoverable before this call (the load path already
	// degrades the same way — see Finding 4) and re-encrypting it under the new
	// password can never fix that. Aborting the whole password change here would
	// just be a dead end, contradicting the degrade-not-abort rule everywhere
	// else. w2.EncryptedMnemonic is left at its zero value (nil), dropping the
	// blob rather than carrying forward ciphertext now known to never decrypt:
	// keeping it would leave a field on disk that looks like a phrase backup
	// but provably isn't one.
	if len(w.EncryptedMnemonic) > 0 {
		mnemonic, err := w.decrypt(w.EncryptedMnemonic)
		if err != nil {
			logger.GetLogger().Println("cannot decrypt the recovery phrase during password change, dropping it:", err)
		} else {
			enc, eerr := w2.encrypt(mnemonic)
			ZeroBytes(mnemonic)
			if eerr != nil {
				return fmt.Errorf("failed to encrypt recovery phrase: %v", eerr)
			}
			w2.EncryptedMnemonic = enc
		}
	}

	err := w2.StoreJSON()
	if err != nil {
		logger.GetLogger().Println("Can not store new wallet")
		return err
	}
	loaded, err := LoadJSON(w2.WalletNumber, newPassword, w2.SigName, w2.SigName2)
	if err != nil {
		return err
	}
	w.password = loaded.password
	w.passwordBytes = loaded.passwordBytes
	w.Iv = loaded.Iv
	w.KdfSalt = loaded.KdfSalt
	w.Accounts = loaded.Accounts
	// The live keys' ciphertexts too: kept under the old password, a second
	// change in this session could not open them.
	w.Account1.EncryptedSecretKey = loaded.Account1.EncryptedSecretKey
	w.Account2.EncryptedSecretKey = loaded.Account2.EncryptedSecretKey
	w.EncryptedRecoveryRoot = loaded.EncryptedRecoveryRoot
	w.EncryptedMnemonic = loaded.EncryptedMnemonic
	ZeroBytes(w.seed) // the old seed (if any) is superseded by loaded.seed below
	w.seed = loaded.seed
	// (d): w keeps its own signers; the reloaded copy's are freed and cleansed.
	releaseSigner(&loaded.Account1.signer)
	releaseSigner(&loaded.Account2.signer)
	loaded.Account1.secretKey.Cleanse()
	loaded.Account2.secretKey.Cleanse()
	return nil
}

// ChangePasswordInPlace updates the password on the wallet in-place and stores it.
// Unlike ChangePassword, it does not call LoadJSON, so it works for wallets
// loaded from custom directories (e.g. website users).
func (w *Wallet) ChangePasswordInPlace(password, newPassword string) error {
	if w.passwordBytes == nil {
		return fmt.Errorf("you need load wallet first")
	}
	if err := ValidatePasswordStrength(newPassword); err != nil {
		return err
	}
	if !bytes.Equal(w.deriveKey([]byte(password)), w.passwordBytes) {
		return fmt.Errorf("current password is not valid")
	}

	globalMutex.Lock()
	defer globalMutex.Unlock()

	// Fresh Argon2id salt for the new password; applied to w only after all
	// blobs are re-encrypted (below), so decryption of old blobs still works.
	newSalt := newKdfSalt()
	newPasswordBytes := argon2Key([]byte(newPassword), newSalt)
	swapped := false
	defer func() { // (d): a new key that did not become the wallet's is zeroed
		if !swapped {
			ZeroBytes(newPasswordBytes)
		}
	}()
	root, rootErr := w.reencryptRecoveryRoot(newPasswordBytes)
	if rootErr != nil {
		return rootErr
	}

	// Re-encrypt the per-scheme key archive under the new key. w.passwordBytes is
	// still the OLD key throughout this loop (it is swapped only after every blob
	// has been rewritten), which is what makes w.decrypt work here.
	//
	// OB-55: the write back is an assignment, not
	// `copy(w.Accounts[k].EncryptedSecretKey, se)` — see the long note in
	// StoreJSON for why that truncating copy was destroying archives. The
	// undecryptable-entry policy (log, continue, left out of the file) is explained in
	// ChangePassword above; the two must agree, since they are the same operation
	// reached from different callers.
	for k, v := range w.Accounts {
		if err := func() error {
			var plain []byte
			if sk := v.secretKey.GetBytes(); len(sk) > 0 {
				// Unlocked in this session: authoritative, no decrypt needed, and
				// never cleansed here — it is the live key, not a copy.
				plain = sk
			} else {
				ds, err := w.decrypt(v.EncryptedSecretKey)
				if err != nil {
					logger.GetLogger().Printf("WARNING: the archived key for signature scheme %q cannot be decrypted "+
						"with the current (verified correct) password: %v. It cannot be sealed in the rewritten file, "+
						"so it is left out of it; the copy of the file kept beside it (pre-replace) still holds it. "+
						"The wallet's live keys are unaffected and the password change continues. "+
						"If the network ever switches to %q this wallet will refuse to load until it is restored from "+
						"its recovery phrase or that copy", k, err, k)
					delete(w.Accounts, k)
					return nil
				}
				defer func() { // CW-H2: cleanse the ephemeral decrypted key
					if len(ds) > 0 {
						oqs.MemCleanse(ds)
					}
				}()
				plain = ds
			}
			se, err := w.encryptWithKey(newPasswordBytes, plain) // CW-M3: no toggle
			if err != nil {
				logger.GetLogger().Println(err)
				return err
			}
			v.EncryptedSecretKey = se
			w.Accounts[k] = v
			return nil
		}(); err != nil {
			return err
		}
	}

	// Re-encrypt Account1 and Account2
	if len(w.Account1.EncryptedSecretKey) > 0 {
		ds, err := w.decrypt(w.Account1.EncryptedSecretKey)
		if err != nil {
			return fmt.Errorf("failed to decrypt Account1: %v", err)
		}
		defer func() { // CW-H2: cleanse the ephemeral decrypted key
			if len(ds) > 0 {
				oqs.MemCleanse(ds)
			}
		}()
		se, err := w.encryptWithKey(newPasswordBytes, ds) // CW-M3: no toggle
		if err != nil {
			return fmt.Errorf("failed to encrypt Account1: %v", err)
		}
		w.Account1.EncryptedSecretKey = se
	}
	if len(w.Account2.EncryptedSecretKey) > 0 {
		ds, err := w.decrypt(w.Account2.EncryptedSecretKey)
		if err != nil {
			return fmt.Errorf("failed to decrypt Account2: %v", err)
		}
		defer func() { // CW-H2: cleanse the ephemeral decrypted key
			if len(ds) > 0 {
				oqs.MemCleanse(ds)
			}
		}()
		se, err := w.encryptWithKey(newPasswordBytes, ds) // CW-M3: no toggle
		if err != nil {
			return fmt.Errorf("failed to encrypt Account2: %v", err)
		}
		w.Account2.EncryptedSecretKey = se
	}

	// Re-encrypt the recovery phrase under the new key while the old key is
	// still live in w.passwordBytes (decrypt uses w.decrypt, which reads
	// w.passwordBytes). Doing this after the password swap below would try to
	// decrypt an old-key blob with the new key: that fails, and the wallet
	// would otherwise persist a phrase that can never be opened again.
	//
	// If decrypt fails here even under the still-old (just-verified-correct)
	// key, the phrase was already unrecoverable before this call — same
	// degrade-not-abort case as ChangePassword above and as loading (Finding
	// 4). Drop the blob (w.EncryptedMnemonic = nil) instead of aborting the
	// whole password change or carrying forward ciphertext now known to never
	// decrypt.
	if len(w.EncryptedMnemonic) > 0 {
		mnemonic, err := w.decrypt(w.EncryptedMnemonic)
		if err != nil {
			logger.GetLogger().Println("cannot decrypt the recovery phrase during password change, dropping it:", err)
			w.EncryptedMnemonic = nil
		} else {
			enc, eerr := w.encryptWithKey(newPasswordBytes, mnemonic) // CW-M3: no toggle
			ZeroBytes(mnemonic)
			if eerr != nil {
				return fmt.Errorf("failed to encrypt recovery phrase: %v", eerr)
			}
			w.EncryptedMnemonic = enc
		}
	}

	// Now update to new password
	w.password = []byte(newPassword)
	w.EncryptedRecoveryRoot = root
	w.passwordBytes = newPasswordBytes
	swapped = true
	w.KdfSalt = newSalt

	// ErrNotDurable reaches the caller: the file is under the new password,
	// but a power cut may bring back the old one.
	err := w.storeJSON("pre-replace", backupChangedKeys)
	if err != nil {
		logger.GetLogger().Println("Can not store new wallet")
		return err
	}
	return nil
}

// Sign signs a chain message (a transaction, a nonce, a header, a key's proof
// of possession, ...). After a known-answer failure of this process's liboqs
// (oqs.KnownAnswerRefusal, stage 3E section 6) it signs nothing until the
// process restarts: a wallet front end stays up for read-only views, but no
// signature this library makes can be trusted. The node's RPC request
// signature (SignRPCRequest), local to this host, is not refused.
func (w *Wallet) Sign(data []byte, primary bool) (*common.Signature, error) {
	if err := oqs.KnownAnswerRefusal(); err != nil {
		return nil, err
	}
	return w.sign(data, primary)
}

func (w *Wallet) sign(data []byte, primary bool) (*common.Signature, error) {
	// Read-lock the live signer against a concurrent Wipe (website re-login) or
	// scheme-change rewrite (AddNewEncryptionToActiveWallet during block apply),
	// either of which would otherwise free or replace the CGO signer context
	// mid-Sign — a use-after-free or a signature computed over a torn key
	// (QWID-2026-18).
	m := w.lock()
	m.RLock()
	defer m.RUnlock()
	if len(data) > 0 {
		if primary {
			// After Wipe the secret key is nilled; signing with the cleaned
			// signer panics inside liboqs. Refuse instead of touching freed
			// material (QWID-2026-18).
			if len(w.Account1.secretKey.GetBytes()) == 0 {
				return nil, fmt.Errorf("primary key unavailable (wallet locked or wiped)")
			}
			signature, err := w.Account1.signer.Sign(data)
			if err != nil {
				return nil, err
			}
			signature = append([]byte{0}, signature...)
			sig := &common.Signature{}
			err = sig.Init(signature, w.MainAddress)
			if err != nil {
				return nil, err
			}
			return sig, nil
		} else {
			if len(w.Account2.secretKey.GetBytes()) == 0 {
				return nil, fmt.Errorf("secondary key unavailable (wallet locked or wiped)")
			}
			signature2, err := w.Account2.signer.Sign(data)
			if err != nil {
				return nil, err
			}
			signature2 = append([]byte{1}, signature2...)
			sig := &common.Signature{}
			err = sig.Init(signature2, w.MainAddress)
			if err != nil {
				return nil, err
			}
			return sig, nil
		}
	}
	return nil, fmt.Errorf("input data are empty")
}

// SignatureEncodingRefusal says why sig is not the canonical encoding of a
// QWID signature under the slot schemes sigName (primary) and sigName2
// (secondary), or nil when it is (stage 3E section 5, CRYPTOIMPL-02): the flag
// byte exactly 0 or 1 (common.SignatureFlag) and the body exactly the signature
// length of the flagged slot's scheme (oqs.SignatureLengthOf - only schemes of
// the fixed-length list have one). liboqs alone accepted a Falcon-padded
// signature with its trailing zeros removed and read every non-zero flag as
// the secondary slot, so one signature had many accepted encodings.
func SignatureEncodingRefusal(sig []byte, sigName, sigName2 string) error {
	primary, ok := common.SignatureFlag(sig)
	if !ok {
		if len(sig) == 0 {
			return fmt.Errorf("empty signature")
		}
		return fmt.Errorf("signature flag %d is neither 0 (primary) nor 1 (secondary)", sig[0])
	}
	scheme := sigName
	if !primary {
		scheme = sigName2
	}
	want, err := oqs.SignatureLengthOf(scheme)
	if err != nil {
		return fmt.Errorf("signature of the %s slot: %w", map[bool]string{true: "primary", false: "secondary"}[primary], err)
	}
	if len(sig)-1 != want {
		return fmt.Errorf("signature body is %d bytes, %s signatures are exactly %d", len(sig)-1, scheme, want)
	}
	return nil
}

func Verify(msg []byte, sig []byte, pubkey []byte, sigName, sigName2 string, isPaused, isPaused2 bool) bool {
	// One encoding per signature (stage 3E section 5): the flag and the exact
	// length first. It also rejects an empty signature before any indexing
	// (CW-M1: reachable from untrusted network input, must not panic).
	if SignatureEncodingRefusal(sig, sigName, sigName2) != nil {
		return false
	}
	if len(msg) < 1 { // CW-M1: empty message would panic the underlying oqs Verify
		return false
	}
	var verifier oqs.Signature
	// CW-H5: always release the liboqs C verifier context. Clean()/OQS_SIG_free
	// tolerate a never-initialized (nil) context, so an unconditional defer is safe.
	defer verifier.Clean()
	var err error
	primary, _ := common.SignatureFlag(sig) // settled by SignatureEncodingRefusal
	sig = sig[1:]
	//logger.GetLogger().Println("Primary:", primary)
	if primary && !isPaused {
		//logger.GetLogger().Println("Primary sign")
		err = verifier.Init(sigName, nil)
		if err != nil {
			logger.GetLogger().Println("verifier:", err)
			return false
		}
		if verifier.Details().LengthPublicKey == len(pubkey) {
			isVerified, err := verifier.Verify(msg, sig, pubkey)

			if err != nil {
				// Name the pairing. "incorrect signature size" alone cannot
				// say WHICH scheme verified WHICH signature, and a mismatch
				// between them is always the interesting case.
				logger.GetLogger().Printf("verify failed: %v (verifierScheme=%s primaryFlag=%v sigLen=%d maxSigLen=%d pubKeyLen=%d; in force=[%s/%s] paused=[%v/%v])",
					err, verifier.Details().Name, primary, len(sig), verifier.Details().MaxLengthSignature,
					len(pubkey), sigName, sigName2, isPaused, isPaused2)
				return false
			}
			if !isVerified {
				logger.GetLogger().Println("msg:", safePrefix(msg), "sig:", safePrefix(sig), "pubkey:", safePrefix(pubkey))
			}
			return isVerified
		}
		logger.GetLogger().Println("verifier.Details().LengthPublicKey:", verifier.Details().LengthPublicKey, "len(pubkey):", len(pubkey))
	}
	if !primary && !isPaused2 {
		//logger.GetLogger().Println("Secondary sign")
		err = verifier.Init(sigName2, nil)
		if err != nil {
			logger.GetLogger().Println("verifier:", err)
			return false
		}
		if verifier.Details().LengthPublicKey == len(pubkey) {
			isVerified, err := verifier.Verify(msg, sig, pubkey)
			if err != nil {
				// Name the pairing. "incorrect signature size" alone cannot
				// say WHICH scheme verified WHICH signature, and a mismatch
				// between them is always the interesting case.
				logger.GetLogger().Printf("verify failed: %v (verifierScheme=%s primaryFlag=%v sigLen=%d maxSigLen=%d pubKeyLen=%d; in force=[%s/%s] paused=[%v/%v])",
					err, verifier.Details().Name, primary, len(sig), verifier.Details().MaxLengthSignature,
					len(pubkey), sigName, sigName2, isPaused, isPaused2)
				return false
			}
			if !isVerified {
				logger.GetLogger().Println("msg:", safePrefix(msg), "sig:", safePrefix(sig), "pubkey:", safePrefix(pubkey))
			}
			return isVerified
		}
		logger.GetLogger().Println("verifier.Details().LengthPublicKey:", verifier.Details().LengthPublicKey, "len(pubkey):", len(pubkey))
	}
	//logger.GetLogger().Println(primary, isPaused, isPaused2)
	return false
}

// safePrefix returns up to the first 5 bytes of b as a string without panicking
// on short input (CW-M1).
func safePrefix(b []byte) string {
	if len(b) > 5 {
		b = b[:5]
	}
	return string(b)
}

func (w *Wallet) GetSecretKey() common.PrivKey {
	if w == nil {
		return common.PrivKey{}
	}
	return w.Account1.secretKey
}

func (w *Wallet) Check() bool {
	if (w != nil) && len(w.passwordBytes) > 0 && (len(w.GetSecretKey().GetBytes()) == w.GetSecretKey().GetLength()) {
		return true
	}
	return false
}

func (w *Wallet) GetSecretKey2() common.PrivKey {
	if w == nil {
		return common.PrivKey{}
	}
	return w.Account2.secretKey
}

func (w *Wallet) Check2() bool {
	if (w != nil) && len(w.passwordBytes) > 0 && (len(w.GetSecretKey2().GetBytes()) == w.GetSecretKey2().GetLength()) {
		return true
	}
	return false
}
