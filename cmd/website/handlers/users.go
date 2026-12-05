package handlers

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/logger"
	"golang.org/x/crypto/bcrypt"
)

const bcryptCost = 12

type UserEntry struct {
	PasswordHash string `json:"password_hash"`
	WalletDir    string `json:"wallet_dir"`
	Address      string `json:"address"`
	CreatedAt    string `json:"created_at"`
	// Email is the normalized address the account registered with - one
	// account per address (normalizeEmail). Accounts from before email
	// registration have none.
	Email         string `json:"email,omitempty"`
	EmailVerified bool   `json:"email_verified,omitempty"`
	// WelcomePaid: the welcome QWD for the confirmed address has been sent
	// (or is being sent); set before sending so a double click cannot pay
	// twice, and cleared again if the payment fails.
	WelcomePaid bool `json:"welcome_paid,omitempty"`
	// KycApproved: the user passed KYC for the QWD sale, so the website signs
	// sale vouchers for them (SALE-8, only while the gate is on). Default
	// false; an admin sets it by hand in users.json with the website STOPPED
	// (the running server rewrites users.json from memory on every change).
	KycApproved bool `json:"kyc_approved,omitempty"`
}

type UserRegistry struct {
	mu       sync.RWMutex
	users    map[string]*UserEntry
	filePath string
}

var Users *UserRegistry

func InitUserRegistry(basePath string) error {
	Users = &UserRegistry{
		users:    make(map[string]*UserEntry),
		filePath: filepath.Join(basePath, "users.json"),
	}
	if err := os.MkdirAll(basePath, 0755); err != nil {
		return err
	}
	return Users.load()
}

func (u *UserRegistry) load() error {
	data, err := os.ReadFile(u.filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return json.Unmarshal(data, &u.users)
}

func (u *UserRegistry) save() error {
	data, err := json.MarshalIndent(u.users, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(u.filePath, data, 0600)
}

func (u *UserRegistry) Exists(username string) bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	_, ok := u.users[username]
	return ok
}

func (u *UserRegistry) Create(username, password, walletDir, address, email string) error {
	u.mu.Lock()
	defer u.mu.Unlock()

	if _, ok := u.users[username]; ok {
		return fmt.Errorf("user already exists")
	}
	if email != "" && u.emailTakenLocked(email) {
		return fmt.Errorf("email already registered")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return err
	}

	u.users[username] = &UserEntry{
		PasswordHash: string(hash),
		WalletDir:    walletDir,
		Address:      address,
		CreatedAt:    time.Now().UTC().Format(time.RFC3339),
		Email:        email,
	}
	if err := u.save(); err != nil {
		delete(u.users, username) // not persisted: do not keep a ghost account
		return err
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
	key := emailKey(email)
	for _, e := range u.users {
		if e.Email != "" && emailKey(e.Email) == key {
			return true
		}
	}
	return false
}

// MarkEmailVerified records that username confirmed its address.
func (u *UserRegistry) MarkEmailVerified(username string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	e, ok := u.users[username]
	if !ok {
		return fmt.Errorf("no such user")
	}
	e.EmailVerified = true
	if err := u.save(); err != nil {
		e.EmailVerified = false
		return err
	}
	return nil
}

// ClaimWelcome atomically marks username's welcome payment as taken and
// reports whether this call took it: only a verified account not paid yet.
func (u *UserRegistry) ClaimWelcome(username string) (bool, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	e, ok := u.users[username]
	if !ok || !e.EmailVerified || e.WelcomePaid {
		return false, nil
	}
	e.WelcomePaid = true
	if err := u.save(); err != nil {
		e.WelcomePaid = false
		return false, err
	}
	return true, nil
}

// ReleaseWelcome undoes ClaimWelcome after a payment that did not go out, so
// the user can retry.
// A save error is returned: the flag is released in memory regardless (the
// payment did not go out), but if the file still says paid, the retry is lost
// after a restart - the safe direction, never a double payment.
func (u *UserRegistry) ReleaseWelcome(username string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if e, ok := u.users[username]; ok && e.WelcomePaid {
		e.WelcomePaid = false
		return u.save()
	}
	return nil
}

// releaseWelcomeLogged releases and logs a failure to persist the release.
func releaseWelcomeLogged(username string) {
	if err := Users.ReleaseWelcome(username); err != nil {
		logger.GetLogger().Println("welcome release for", username, "not persisted:", err)
	}
}

func (u *UserRegistry) Authenticate(username, password string) (*UserEntry, error) {
	u.mu.RLock()
	defer u.mu.RUnlock()

	entry, ok := u.users[username]
	if !ok {
		// Still run bcrypt to prevent timing attacks
		bcrypt.CompareHashAndPassword([]byte("$2a$12$000000000000000000000000000000000000000000000000000000"), []byte(password))
		return nil, fmt.Errorf("invalid credentials")
	}

	if err := bcrypt.CompareHashAndPassword([]byte(entry.PasswordHash), []byte(password)); err != nil {
		return nil, fmt.Errorf("invalid credentials")
	}
	return entry, nil
}

// IsKycApproved reports whether username may receive sale vouchers.
func (u *UserRegistry) IsKycApproved(username string) bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	e, ok := u.users[username]
	return ok && e.KycApproved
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

func bcryptHash(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}
