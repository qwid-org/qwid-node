package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/internal/journal"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/wallet"
	"golang.org/x/crypto/bcrypt"
)

const bcryptCost = 12

type UserEntry struct {
	PasswordHash string `json:"password_hash"`
	// PendingPasswordHash is the bcrypt hash of a password rotation in
	// flight (AUD-M3): set before the wallet is re-encrypted, folded into
	// PasswordHash once it is. A crash in between leaves both hashes, and the
	// next login settles it by which password opens the wallet.
	PendingPasswordHash string `json:"pending_password_hash,omitempty"`
	WalletDir           string `json:"wallet_dir"`
	Address             string `json:"address"`
	CreatedAt           string `json:"created_at"`
	// Email is the normalized address the account registered with - one
	// account per address (normalizeEmail). Accounts from before email
	// registration have none.
	Email         string `json:"email,omitempty"`
	EmailVerified bool   `json:"email_verified,omitempty"`
	// WelcomePaid: the welcome QWD is claimed for the confirmed address - its
	// transaction is signed and about to be, or has been, sent. Set before
	// sending so a double click cannot pay twice. Cleared only on an explicit
	// node rejection, or by a resend that finds the transaction unknown to
	// the node once no fork rewind can bring back a block including it
	// (common.NeverIncludable; see WelcomeTxHash).
	WelcomePaid bool `json:"welcome_paid,omitempty"`
	// WelcomeTxHash / WelcomeTxHeight (AUD-M2): the signed welcome transaction
	// (hex hash) and the height it was stamped with, saved in the same write as
	// WelcomePaid. A resend asks the node about the hash instead of trusting
	// the flag or paying blindly; empty on a claim from before this field.
	WelcomeTxHash   string `json:"welcome_tx_hash,omitempty"`
	WelcomeTxHeight int64  `json:"welcome_tx_height,omitempty"`
	// OpeningTxHash and OpeningTxHeight name the opening registration the
	// website last sent for the account (WEB-14, pendingOpening).
	OpeningTxHash   string `json:"opening_tx_hash,omitempty"`
	OpeningTxHeight int64  `json:"opening_tx_height,omitempty"`
	// KycApproved: the user passed KYC for the QWD sale, so the website signs
	// sale vouchers for them (SALE-8, only while the gate is on). Default
	// false; an admin sets it by hand in users.json with the website STOPPED
	// (the running server keeps its changes in users.json.journal and folds
	// them into users.json when it stops; an edit while it runs is lost, and
	// one made after a crash is refused at start until it is folded).
	KycApproved bool `json:"kyc_approved,omitempty"`
	// SaleVoucherUsd (R3-WEB-03): the sum of maxUsd (USD base units, 8
	// decimals) of every sale voucher signed for this account, charged and
	// saved before the voucher is returned; it may reach SALE_USER_BUDGET_USD.
	// The website never lowers it: a voucher that expired unused stays
	// charged. An admin resets it by hand like kyc_approved, website STOPPED.
	SaleVoucherUsd saleSpent `json:"sale_voucher_usd,omitempty"`
	// ReleasedEmail / ReleasedName (AUD-M5): this entry was an abandoned
	// signup whose address (and name) a new registrant took over. The entry
	// keeps its credentials and wallet under a new id (<name>#<unix>), so
	// whoever knows its password still logs in under the address it was
	// registered with; it holds no address, never verifies, never receives
	// the welcome payment. Mailbox access alone never transfers it.
	ReleasedEmail string `json:"released_email,omitempty"`
	ReleasedName  string `json:"released_name,omitempty"`
	// KeysIncomplete (stage 2B): the wallet file holds one of its two keys,
	// so Address is still its old one-key address. The account logs in and
	// sees its state but sends nothing, and no welcome QWD or sale goes to
	// it, until the user consents at login to completing the wallet.
	KeysIncomplete bool `json:"keys_incomplete,omitempty"`
}

type UserRegistry struct {
	mu       sync.RWMutex
	users    map[string]*UserEntry
	filePath string
	// emailIndex maps a mailbox (emailKey) to the entry holding it, so the
	// uniqueness check is a lookup, not a scan (WEB-04). Kept under mu by
	// every write that sets or moves an Email; built at load.
	emailIndex map[string]string
	// releasedIndex maps a login name to the released entries it reaches
	// (ReleasedEmail or ReleasedName equal to it), so a login does not scan
	// every entry ((e)). Rebuilt with emailIndex; only a release and a load
	// make released entries.
	releasedIndex map[string][]string
	// j keeps users.json current: each save appends the entries it changed
	// to users.json.journal; users.json itself is rewritten when the journal
	// is folded (its size, start after a stop that left changes, Close).
	j *journal.Journal
}

var Users *UserRegistry

func InitUserRegistry(basePath string) error {
	Users = &UserRegistry{
		users:      make(map[string]*UserEntry),
		filePath:   filepath.Join(basePath, "users.json"),
		emailIndex: make(map[string]string),
	}
	if err := os.MkdirAll(basePath, 0755); err != nil {
		return err
	}
	// The trusted-device key (WEB-01) - not in the known-answer refusing
	// state, which refuses every login and writes nothing.
	if oqs.KnownAnswerRefusal() == nil {
		if err := loadDeviceKey(basePath); err != nil {
			return err
		}
	}
	return Users.load()
}

// indexEmailsLocked rebuilds emailIndex and releasedIndex. Two entries of
// one mailbox (only possible in a registry from before emailKey folding) keep
// the mailbox taken; the WARNING names them.
func (u *UserRegistry) indexEmailsLocked() {
	u.emailIndex = make(map[string]string, len(u.users))
	u.releasedIndex = map[string][]string{}
	for name, e := range u.users {
		if e.ReleasedName != "" {
			u.releasedIndex[e.ReleasedName] = append(u.releasedIndex[e.ReleasedName], name)
			if e.ReleasedEmail != e.ReleasedName {
				u.releasedIndex[e.ReleasedEmail] = append(u.releasedIndex[e.ReleasedEmail], name)
			}
		}
		if e.Email == "" {
			continue
		}
		k := emailKey(e.Email)
		if other, dup := u.emailIndex[k]; dup {
			logger.GetLogger().Println("WARNING: users.json: accounts", other, "and", name, "share one mailbox")
		}
		u.emailIndex[k] = name
	}
}

func (u *UserRegistry) journalOptions() journal.Options {
	return journal.Options{
		Snapshot: func() ([]byte, error) { return json.MarshalIndent(u.users, "", "  ") },
		WriteSnapshot: func(path string, data []byte) error {
			return writeFileAtomic(path, data, 0600)
		},
		SyncFile: func(f *os.File) error {
			if atomicBeforeRename != nil {
				if err := atomicBeforeRename(); err != nil {
					return err
				}
			}
			return f.Sync()
		},
		SyncDir: func(dir string) error { return syncDir(dir) },
		Perm:    0600,
		Logf:    logger.GetLogger().Printf,
	}
}

func (u *UserRegistry) load() error {
	j, data, changes, err := journal.Open(u.filePath, u.journalOptions())
	if errors.Is(err, journal.ErrLocked) {
		return fmt.Errorf("%w - run one website per directory", err)
	}
	if err != nil {
		return err
	}
	u.j = j
	if data == nil && len(changes) == 0 {
		return nil
	}
	if data != nil {
		if err := json.Unmarshal(data, &u.users); err != nil {
			return err
		}
	}
	for _, c := range changes {
		if err := u.applyChange(c); err != nil {
			return fmt.Errorf("users.json.journal: %w", err)
		}
	}
	u.indexEmailsLocked()
	u.warnMissingWalletDirs()
	// Every stored address becomes its wallet's identity address before
	// anything (the welcome payment above all) is sent to it. Not after a
	// known-answer refusal (stage 3E section 6): the chain's schemes are not
	// known then, nothing is paid or signed, and the registry is not
	// rewritten because of the library - the next start on liboqs 0.13.0
	// recomputes.
	if r := oqs.KnownAnswerRefusal(); r != nil {
		logger.GetLogger().Println("addresses not recomputed:", r)
	} else if err := u.recomputeAddresses(); err != nil {
		return err
	}
	if n := u.PaidWithoutHash(); len(n) > 0 {
		logger.GetLogger().Println("WARNING: welcome payment marked paid without a transaction hash (may have been stranded by a stop before sending; check by hand):", n)
	}
	// Folds what a stop without Close left in the journal; nothing else.
	if err := u.j.Fold(); err != nil {
		logger.GetLogger().Println("WARNING: users.json: folding its journal failed, the journal keeps every change:", err)
	}
	return nil
}

// applyChange applies one journal record: each entry it names, or its
// removal (null).
func (u *UserRegistry) applyChange(raw []byte) error {
	var c map[string]*UserEntry
	if err := json.Unmarshal(raw, &c); err != nil {
		return err
	}
	for name, e := range c {
		if e == nil {
			delete(u.users, name)
		} else {
			u.users[name] = e
		}
	}
	return nil
}

func (u *UserRegistry) save(names ...string) error {
	return written(u.saveForAct(names...))
}

// saveForAct is save for a record an outside act follows (a voucher, a welcome
// payment, an account opening): errNotDurable reaches the caller, which keeps
// the record - the journal already holds it - and withholds the act (RF-9).
// It appends the entries named, as they are now (null for a removed one), to
// users.json.journal and returns once the record is fsynced; on another error
// the record is not there and the caller undoes the change in memory.
func (u *UserRegistry) saveForAct(names ...string) error {
	if u.j == nil { // a registry not loaded from its file
		j, _, _, err := journal.Open(u.filePath, u.journalOptions())
		if err != nil {
			return err
		}
		u.j = j
	}
	c := make(map[string]*UserEntry, len(names))
	for _, n := range names {
		c[n] = u.users[n]
	}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return u.j.Append(data)
}

// Close folds the journal into users.json, so the file holds every account
// while the website is stopped (the hand edits of kyc_approved and
// sale_voucher_usd are made then). The registry stays usable.
func (u *UserRegistry) Close() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.j == nil {
		return nil
	}
	return u.j.Fold()
}

func (u *UserRegistry) Exists(username string) bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	_, ok := u.users[username]
	return ok
}

func (u *UserRegistry) Create(username, password, walletDir, address, email string) error {
	// WEB-04: bcrypt runs before the lock, so a registration never holds
	// every login and session lookup for its ~0.2 s.
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return err
	}

	u.mu.Lock()
	defer u.mu.Unlock()
	if u.emailIndex == nil { // a registry not made by InitUserRegistry
		u.indexEmailsLocked()
	}

	if _, ok := u.users[username]; ok {
		return fmt.Errorf("user already exists")
	}
	if email != "" && u.emailTakenLocked(email) {
		return fmt.Errorf("email already registered")
	}

	u.users[username] = &UserEntry{
		PasswordHash: string(hash),
		WalletDir:    walletDir,
		Address:      address,
		CreatedAt:    time.Now().UTC().Format(time.RFC3339),
		Email:        email,
	}
	if err := u.save(username); err != nil {
		delete(u.users, username) // not persisted: do not keep a ghost account
		return err
	}
	if email != "" {
		u.emailIndex[emailKey(email)] = username
	}
	return nil
}

// EmailTaken reports whether an account already registered email
// (normalized) or another alias of its mailbox (emailKey).
func (u *UserRegistry) EmailTaken(email string) bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.emailTakenLocked(email)
}

func (u *UserRegistry) emailTakenLocked(email string) bool {
	_, ok := u.emailIndex[emailKey(email)]
	return ok
}

// EmailHolder is the entry holding email's mailbox (emailKey) - its name and
// a copy - or "" and nil.
func (u *UserRegistry) EmailHolder(email string) (string, *UserEntry) {
	u.mu.RLock()
	defer u.mu.RUnlock()
	name, ok := u.emailIndex[emailKey(email)]
	if !ok || u.users[name] == nil {
		return "", nil
	}
	c := *u.users[name]
	return name, &c
}

// unconfirmedSignup: an entry that holds an address nobody confirmed. Only
// its mailbox can release it (R2-WEB-01); a welcome-paid entry never is.
func unconfirmedSignup(e *UserEntry) bool {
	return e != nil && e.Email != "" && !e.EmailVerified && !e.WelcomePaid
}

// maxReleasedPerAddress bounds the login cost: a login by address tries only
// the newest released entries (each costs a bcrypt). Release is never
// refused because of it. Older released entries stay (their wallets may hold
// coins) and log in under their exact released id, which tries one entry.
const maxReleasedPerAddress = 3

// ReleaseUnconfirmed releases the unconfirmed sign-up name holds for email,
// of generation gen (its CreatedAt), when its mailbox POSTs the release link
// (R2-WEB-01) - judged under the registry lock at that moment, and under the
// account's credLock so it cannot race its login or password rotation. The
// entry keeps its credentials and its wallet directory (R2-WEB-06: nothing is
// renamed, so the registry save is the one commit) under a new id,
// <name>#<unix>, and holds no address any more; its sessions and links go.
// It reports whether it released.
func (u *UserRegistry) ReleaseUnconfirmed(name, email, gen string) (bool, error) {
	unlock := credLock(name)
	defer unlock()
	u.mu.Lock()
	defer u.mu.Unlock()
	e, ok := u.users[name]
	if !ok || !unconfirmedSignup(e) || e.Email != email || e.CreatedAt != gen {
		return false, nil
	}
	// '#' is in neither charset (normalizeEmail: a-z 0-9 . _ + - @; legacy
	// usernames are never registered with it), so a released id collides with
	// no address and no username.
	newID := fmt.Sprintf("%s#%d", name, time.Now().Unix())
	for i := 1; u.users[newID] != nil; i++ {
		newID = fmt.Sprintf("%s#%d.%d", name, time.Now().Unix(), i)
	}
	moved := *e
	moved.ReleasedEmail, moved.ReleasedName = e.Email, name
	moved.Email, moved.EmailVerified, moved.WelcomePaid = "", false, false
	delete(u.users, name)
	u.users[newID] = &moved
	if err := u.save(name, newID); err != nil {
		delete(u.users, newID)
		u.users[name] = e
		return false, err
	}
	u.indexEmailsLocked()
	logger.GetLogger().Printf("R2-WEB-01: the mailbox of %s released its unconfirmed sign-up as %s (wallet %s); its owner logs in with that id as the username",
		e.Email, newID, moved.WalletDir)
	// The old account's sessions hold its wallet and name: left alive they
	// would act on whatever account takes the name next.
	if Sessions != nil {
		Sessions.DeleteByUsername(name)
	}
	if Verifications != nil {
		if err := Verifications.dropUser(name); err != nil {
			logger.GetLogger().Println("release", name, ": tokens not dropped:", err)
		}
	}
	return true, nil
}

// ReleasedIDs lists the released entries login name x reaches - those whose
// address or name was x when they were released - newest first, at most
// maxReleasedPerAddress.
func (u *UserRegistry) ReleasedIDs(x string) []string {
	u.mu.RLock()
	defer u.mu.RUnlock()
	ids := append([]string(nil), u.releasedIndex[x]...)
	sort.Slice(ids, func(i, j int) bool {
		ti, tj := releasedAt(ids[i]), releasedAt(ids[j])
		if ti != tj {
			return ti > tj
		}
		return ids[i] > ids[j]
	})
	if len(ids) > maxReleasedPerAddress {
		ids = ids[:maxReleasedPerAddress]
	}
	return ids
}

// releasedAt is the unix time in a released id (<name>#<unix>[.n]).
func releasedAt(id string) float64 {
	i := strings.LastIndex(id, "#")
	if i < 0 {
		return 0
	}
	f, _ := strconv.ParseFloat(id[i+1:], 64)
	return f
}

// warnMissingWalletDirs logs, for operators, every entry whose wallet
// directory is gone while a users/<name>#* directory exists: the trace of a
// crash between moving a stale wallet and saving the registry. Nothing is
// moved automatically.
func (u *UserRegistry) warnMissingWalletDirs() {
	for name, e := range u.users {
		if e.WalletDir == "" {
			continue
		}
		if _, err := os.Stat(e.WalletDir); err == nil || !os.IsNotExist(err) {
			continue
		}
		m, _ := filepath.Glob(filepath.Join(filepath.Dir(e.WalletDir), name+"#*"))
		logger.GetLogger().Println("WARNING: wallet directory of", name, "is missing:", e.WalletDir,
			"- candidates from an interrupted release:", m)
	}
}

// MarkEmailVerifiedIfGen confirms username's address only while the account
// is still the generation gen (its CreatedAt) the confirmation link was issued
// for. The check and the mark share the registry lock (AUD-FINAL M2): a stale
// signup released and registered again between the caller's lookup and the
// mark keeps its name, and must not be confirmed by the old account's link.
// It reports whether it marked; a save error undoes the mark.
func (u *UserRegistry) MarkEmailVerifiedIfGen(username, gen string) (bool, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	e, ok := u.users[username]
	if !ok || e.CreatedAt != gen {
		return false, nil
	}
	prev := e.EmailVerified
	e.EmailVerified = true
	if err := u.save(username); err != nil {
		e.EmailVerified = prev
		return false, err
	}
	return true, nil
}

// ClaimWelcome atomically marks username's welcome payment as taken, together
// with the hash and height of the already signed transaction that pays it
// (AUD-M2: one save, so a crash leaves either nothing or a claim that names its
// transaction), and reports whether this call took it: only a verified account
// not paid yet.
func (u *UserRegistry) ClaimWelcome(username, txHash string, txHeight int64) (bool, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	e, ok := u.users[username]
	if !ok || !e.EmailVerified || e.WelcomePaid {
		return false, nil
	}
	e.WelcomePaid, e.WelcomeTxHash, e.WelcomeTxHeight = true, txHash, txHeight
	if err := u.saveForAct(username); err != nil {
		if !errors.Is(err, errNotDurable) {
			e.WelcomePaid, e.WelcomeTxHash, e.WelcomeTxHeight = false, "", 0
		}
		return false, err
	}
	return true, nil
}

// ReleaseWelcomeIf releases the claim only while it still names expectedHash
// (AUD-M2): a stale lookup or a late rejection must not clear a newer claim
// another call made. It reports whether it released.
func (u *UserRegistry) ReleaseWelcomeIf(username, expectedHash string) (bool, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	e, ok := u.users[username]
	if !ok || !e.WelcomePaid || e.WelcomeTxHash != expectedHash {
		return false, nil
	}
	e.WelcomePaid, e.WelcomeTxHash, e.WelcomeTxHeight = false, "", 0
	return true, u.save(username)
}

// OpeningOf is the opening last recorded for account name (WEB-14).
func (u *UserRegistry) OpeningOf(name string) (string, int64) {
	if u == nil || name == "" {
		return "", 0
	}
	u.mu.RLock()
	defer u.mu.RUnlock()
	if e, ok := u.users[name]; ok {
		return e.OpeningTxHash, e.OpeningTxHeight
	}
	return "", 0
}

// RecordOpening records the opening sent for account name (hash "" clears
// it) only while that account is still the one the caller checked: generation
// gen, address, and opening hash prevHash. A different account under the
// name, or a newer opening, is left as it is and an error is returned, so
// the opening is not sent. An empty or unknown name is an error too: the
// opening is not sent without its record.
func (u *UserRegistry) RecordOpening(name, hash string, height int64, gen, address, prevHash string) error {
	if u == nil {
		return fmt.Errorf("no user registry to record the opening in")
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	e, ok := u.users[name]
	if name == "" || !ok {
		return fmt.Errorf("no account %q to record the opening under", name)
	}
	if e.CreatedAt != gen || e.Address != address || e.OpeningTxHash != prevHash {
		return fmt.Errorf("account %q changed before its opening was recorded", name)
	}
	prevHeight := e.OpeningTxHeight
	e.OpeningTxHash, e.OpeningTxHeight = hash, height
	if err := u.saveForAct(name); err != nil {
		if !errors.Is(err, errNotDurable) {
			e.OpeningTxHash, e.OpeningTxHeight = prevHash, prevHeight
		}
		return err
	}
	return nil
}

// WelcomeClaims counts the accounts marked paid: those naming their welcome
// transaction and those from before the hash was stored (M2).
func (u *UserRegistry) WelcomeClaims() (withHash, withoutHash int) {
	u.mu.RLock()
	defer u.mu.RUnlock()
	for _, e := range u.users {
		switch {
		case !e.WelcomePaid:
		case e.WelcomeTxHash != "":
			withHash++
		default:
			withoutHash++
		}
	}
	return withHash, withoutHash
}

// PaidWithoutHash lists the accounts marked paid that name no transaction:
// claims from before WelcomeTxHash. If the process stopped before sending,
// nothing can tell; the operator checks them by hand.
func (u *UserRegistry) PaidWithoutHash() []string {
	u.mu.RLock()
	defer u.mu.RUnlock()
	var out []string
	for name, e := range u.users {
		if e.WelcomePaid && e.WelcomeTxHash == "" && e.ReleasedEmail == "" {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// Authenticate checks password against username's login hash and, while a
// password rotation is in flight (AUD-M3), its pending hash too. It returns a
// copy of the entry and whether the pending hash matched. bcrypt runs outside
// the registry lock: holding it would stall every registry reader and writer
// behind each login.
func (u *UserRegistry) Authenticate(username, password string) (*UserEntry, bool, error) {
	entry, viaPending, _, err := u.authenticate(username, password)
	return entry, viaPending, err
}

// authenticate is Authenticate that also answers how many bcrypt comparisons
// it ran: 1, or 2 for an entry with a pending hash the first did not settle.
func (u *UserRegistry) authenticate(username, password string) (e *UserEntry, viaPending bool, checks int, err error) {
	entry := u.GetEntry(username)
	if entry == nil {
		// Still run bcrypt to prevent timing attacks
		bcrypt.CompareHashAndPassword([]byte("$2a$12$000000000000000000000000000000000000000000000000000000"), []byte(password))
		return nil, false, 1, fmt.Errorf("invalid credentials")
	}
	if bcrypt.CompareHashAndPassword([]byte(entry.PasswordHash), []byte(password)) == nil {
		return entry, false, 1, nil
	}
	if entry.PendingPasswordHash == "" {
		return nil, false, 1, fmt.Errorf("invalid credentials")
	}
	if bcrypt.CompareHashAndPassword([]byte(entry.PendingPasswordHash), []byte(password)) == nil {
		return entry, true, 2, nil
	}
	return nil, false, 2, fmt.Errorf("invalid credentials")
}

// SetPendingPasswordHash records the hash of a rotation's new password, before
// the wallet is re-encrypted under it (AUD-M3, step 1). The re-encryption is
// the act this record must be durable for (saveForAct): errNotDurable keeps
// the pending hash - both hashes are accepted, and a login with the old one
// abandons it - and the caller re-encrypts nothing. Rolled back in memory on
// any other save error.
func (u *UserRegistry) SetPendingPasswordHash(username, hash string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	e, ok := u.users[username]
	if !ok {
		return fmt.Errorf("no such user")
	}
	prev := e.PendingPasswordHash
	e.PendingPasswordHash = hash
	if err := u.saveForAct(username); err != nil {
		if !errors.Is(err, errNotDurable) {
			e.PendingPasswordHash = prev
		}
		return err
	}
	return nil
}

// CommitPendingPassword makes the pending hash the login hash (AUD-M3, step
// 3): the wallet is under the new password. A no-op unless the pending hash is
// still pending.
func (u *UserRegistry) CommitPendingPassword(username, pending string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	e, ok := u.users[username]
	if !ok || pending == "" || e.PendingPasswordHash != pending {
		return nil
	}
	prev := e.PasswordHash
	e.PasswordHash, e.PendingPasswordHash = pending, ""
	if err := u.save(username); err != nil {
		e.PasswordHash, e.PendingPasswordHash = prev, pending
		return err
	}
	return nil
}

// AbandonPendingPassword drops a rotation that never re-encrypted the wallet:
// the old password still opens it. A no-op unless pending is still pending.
func (u *UserRegistry) AbandonPendingPassword(username, pending string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	e, ok := u.users[username]
	if !ok || pending == "" || e.PendingPasswordHash != pending {
		return nil
	}
	e.PendingPasswordHash = ""
	if err := u.save(username); err != nil {
		e.PendingPasswordHash = pending
		return err
	}
	return nil
}

// credLocks serialize the credential operations of ONE account (AUD-M3): a
// login (authenticate, load and write back the wallet), a password rotation,
// and any archive-and-replace of the account's wallet. Keyed by the exact
// registry key, so one account's rotation never delays another's login (a
// sharded pool like registrationLocks would, on a shard collision); entries
// are reference-counted and removed when free, so the map stays bounded by
// the requests in flight. Never held across a wait for anything but its own
// work: take it BEFORE acquireKDF, so a queue of logins to one account does
// not sit on the shared KDF slots. Lock order: registrationLock, then
// credLock.
type credLockEntry struct {
	mu   sync.Mutex
	refs int
}

var (
	credLocksMu sync.Mutex
	credLocks   = make(map[string]*credLockEntry)
)

// credLock locks username's credential lock and returns its unlock.
func credLock(username string) func() {
	credLocksMu.Lock()
	e, ok := credLocks[username]
	if !ok {
		e = &credLockEntry{}
		credLocks[username] = e
	}
	e.refs++
	credLocksMu.Unlock()

	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		credLocksMu.Lock()
		e.refs--
		if e.refs == 0 {
			delete(credLocks, username)
		}
		credLocksMu.Unlock()
	}
}

// IsKycApproved reports whether username may receive sale vouchers.
func (u *UserRegistry) IsKycApproved(username string) bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	e, ok := u.users[username]
	return ok && e.KycApproved
}

// SaleVoucherRefusal judges a voucher of maxUsd for username against budget
// without charging it (voucherBudgetRefusal; "" when it fits).
func (u *UserRegistry) SaleVoucherRefusal(username string, maxUsd, budget *big.Int) string {
	u.mu.RLock()
	defer u.mu.RUnlock()
	e, ok := u.users[username]
	if !ok {
		return "Your account is not KYC-approved for the QWD sale"
	}
	return voucherBudgetRefusal(e.SaleVoucherUsd, maxUsd, budget)
}

// ChargeSaleVoucher adds maxUsd to username's SaleVoucherUsd when
// voucherBudgetRefusal allows it, and saves users.json before it returns. A
// refusal (its text) or a failed save (the error) charges nothing; a save not
// yet durable keeps the charge and returns errNotDurable: no voucher is signed
// on it (RF-9).
func (u *UserRegistry) ChargeSaleVoucher(username string, maxUsd, budget *big.Int) (string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	e, ok := u.users[username]
	// KYC again, under the lock: the name may now be another entry's (a
	// release and a new registration while the request ran).
	if !ok || !e.KycApproved {
		return "Your account is not KYC-approved for the QWD sale", nil
	}
	if msg := voucherBudgetRefusal(e.SaleVoucherUsd, maxUsd, budget); msg != "" {
		return msg, nil
	}
	old := e.SaleVoucherUsd
	spent, _ := saleSpend(old) // readable: the refusal above read it
	e.SaleVoucherUsd = saleSpent(spent.Add(spent, maxUsd).String())
	if err := u.saveForAct(username); err != nil {
		if !errors.Is(err, errNotDurable) {
			e.SaleVoucherUsd = old
		}
		return "", err
	}
	return "", nil
}

// GetEntry returns a copy of username's entry, or nil: callers read it without
// the registry lock while writers mutate the shared entry under it. Changes go
// through the locked setters (MarkEmailVerified, ClaimWelcome, ...), never
// through the copy.
func (u *UserRegistry) GetEntry(username string) *UserEntry {
	u.mu.RLock()
	defer u.mu.RUnlock()
	e, ok := u.users[username]
	if !ok {
		return nil
	}
	c := *e
	return &c
}

func UserWalletDir(basePath, username string) string {
	return filepath.Join(basePath, "users", username)
}

// newWalletDir makes a wallet directory that did not exist,
// <base>#g<unix>[.n], and returns it.
func newWalletDir(base string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(base), 0700); err != nil {
		return "", err
	}
	now := time.Now().Unix()
	for i := 0; ; i++ {
		dir := fmt.Sprintf("%s#g%d", base, now)
		if i > 0 {
			dir = fmt.Sprintf("%s.%d", dir, i)
		}
		err := os.Mkdir(dir, 0700)
		if err == nil {
			// The new directory's entry lives in its parent. A power cut
			// before that parent is synced drops the directory.
			if serr := wallet.SyncDir(filepath.Dir(dir)); serr != nil {
				_ = os.Remove(dir)
				return "", serr
			}
			return dir, nil
		}
		if !os.IsExist(err) {
			return "", err
		}
	}
}

func bcryptHash(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

// releaseWelcomeIfLogged releases the claim only if it still names hash and,
// only then, returns the reserved amount to the faucet budget.
func releaseWelcomeIfLogged(username, hash string) bool {
	ok, err := Users.ReleaseWelcomeIf(username, hash)
	if err != nil {
		logger.GetLogger().Println("welcome release for", username, "not persisted:", err)
	}
	if ok {
		Faucet.refund(welcomeAmountQWD)
	}
	return ok
}
