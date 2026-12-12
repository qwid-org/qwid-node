package handlers

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/wallet"
)

// A registration that cannot sync the new wallet directory, or that directory's
// parent, must not record the account, send mail, or leave the directory.

func failWalletSync(t *testing.T, fail func(dir string) bool) {
	t.Helper()
	saved := wallet.SyncDir
	wallet.SyncDir = func(dir string) error {
		if fail(dir) {
			return errors.New("injected directory sync failure")
		}
		return saved(dir)
	}
	t.Cleanup(func() { wallet.SyncDir = saved })
}

func assertRegistrationLeftNothing(t *testing.T, env *emailTestEnv, email string) {
	t.Helper()
	if e := Users.GetEntry(email); e != nil {
		t.Fatalf("users.json has an entry for %s", email)
	}
	data, err := os.ReadFile(filepath.Join(WebsiteBasePath, "users.json"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if strings.Contains(string(data), email) {
		t.Fatalf("users.json names %s: %s", email, data)
	}
	if len(env.mails) != 0 {
		t.Fatalf("verification mail was sent: %+v", env.mails)
	}
	users := filepath.Join(WebsiteBasePath, "users")
	entries, err := os.ReadDir(users)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("a wallet directory was left behind: %v", names)
	}
}

// parentHasWalletFile reports whether usersDir already holds a stored wallet.
// The directory is created first and synced then; the account is recorded
// only after a second sync, once the wallet file is in place.
func parentHasWalletFile(usersDir string) bool {
	entries, err := os.ReadDir(usersDir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(usersDir, e.Name(), "wallet0.json")); err == nil {
			return true
		}
	}
	return false
}

func TestRegistrationParentSyncFailureRegistersNothing(t *testing.T) {
	env := newEmailTestEnv(t)
	usersDir := filepath.Join(WebsiteBasePath, "users")
	// Fail the sync that publishes the new directory, before any wallet file exists.
	failWalletSync(t, func(dir string) bool { return dir == usersDir && !parentHasWalletFile(dir) })
	const email = "parent-sync@example.com"
	rr := postRegister(t, `{"email":"`+email+`","password":"password123"}`)
	if rr.Code == http.StatusOK {
		t.Fatalf("registration succeeded although the parent directory did not sync: %s", rr.Body.String())
	}
	assertRegistrationLeftNothing(t, env, email)
}

func TestRegistrationParentSyncAfterStoreRegistersNothing(t *testing.T) {
	env := newEmailTestEnv(t)
	usersDir := filepath.Join(WebsiteBasePath, "users")
	// The directory was published. Fail the sync of that same parent after the wallet file is stored.
	failWalletSync(t, func(dir string) bool { return dir == usersDir && parentHasWalletFile(dir) })
	const email = "parent-after@example.com"
	rr := postRegister(t, `{"email":"`+email+`","password":"password123"}`)
	if rr.Code != http.StatusInternalServerError || !strings.Contains(rr.Body.String(), "Registration failed - please try again") {
		t.Fatalf("registration whose parent directory does not sync after the wallet is stored: %d %s", rr.Code, rr.Body.String())
	}
	assertRegistrationLeftNothing(t, env, email)
}

func TestRegistrationWalletDirSyncFailureRegistersNothing(t *testing.T) {
	env := newEmailTestEnv(t)
	usersDir := filepath.Join(WebsiteBasePath, "users")
	failWalletSync(t, func(dir string) bool { return dir != usersDir })
	const email = "wallet-sync@example.com"
	rr := postRegister(t, `{"email":"`+email+`","password":"password123"}`)
	if rr.Code != http.StatusInternalServerError || !strings.Contains(rr.Body.String(), "Registration failed - please try again") {
		t.Fatalf("registration with a wallet directory that does not sync: %d %s", rr.Code, rr.Body.String())
	}
	assertRegistrationLeftNothing(t, env, email)
}

func TestRegistrationStillWorks(t *testing.T) {
	env := newEmailTestEnv(t)
	const email = "carol@example.com"
	rr := postRegister(t, `{"email":"`+email+`","password":"password123"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("registration: %d %s", rr.Code, rr.Body.String())
	}
	e := Users.GetEntry(email)
	if e == nil {
		t.Fatal("users.json has no entry")
	}
	if len(env.mails) != 1 {
		t.Fatalf("verification mails: %d, want 1", len(env.mails))
	}
	if st, err := os.Stat(e.WalletDir); err != nil || !st.IsDir() {
		t.Fatalf("wallet directory %q: %v", e.WalletDir, err)
	}
}
