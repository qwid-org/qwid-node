package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/wallet"
	"golang.org/x/crypto/bcrypt"
)

// AUD-M3: the hosted password rotation writes the wallet file and the login
// hash separately. These tests interrupt it at each boundary, run a login
// across it, and check that one password always both authenticates and opens
// the wallet.

const (
	m3User = "alice@example.com"
	m3Old  = "old-password-1"
	m3New  = "new-password-2"
)

func newRotationEnv(t *testing.T) *emailTestEnv {
	t.Helper()
	env := newEmailTestEnv(t)
	savedLogin, savedLock, savedGlobal, savedCP := loginLimiter, loginLockout, loginLockoutGlobal, changePasswordLimiter
	savedStage, savedLoad := rotationStageHook, loginBeforeLoadHook
	t.Cleanup(func() {
		loginLimiter, loginLockout, loginLockoutGlobal, changePasswordLimiter = savedLogin, savedLock, savedGlobal, savedCP
		rotationStageHook, loginBeforeLoadHook = savedStage, savedLoad
	})
	fresh := func() *rateLimiter { return newRateLimiter() }
	loginLimiter, loginLockout, loginLockoutGlobal, changePasswordLimiter = fresh(), fresh(), fresh(), fresh()
	rotationStageHook, loginBeforeLoadHook = nil, nil
	return env
}

func m3Register(t *testing.T, email, password string) {
	t.Helper()
	rr := postRegister(t, `{"email":"`+email+`","password":"`+password+`"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("register %s: %d %s", email, rr.Code, rr.Body.String())
	}
	t.Cleanup(func() { Sessions.DeleteByUsername(email) })
}

// m3Login logs in and returns the status and, on success, the new session.
func m3Login(t *testing.T, email, password string) (int, *Session) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/login",
		strings.NewReader(`{"email":"`+email+`","password":"`+password+`"}`))
	req.RemoteAddr = "203.0.113.9:40000"
	rr := httptest.NewRecorder()
	Login(rr, req)
	if rr.Code != http.StatusOK {
		return rr.Code, nil
	}
	for _, c := range rr.Result().Cookies() {
		if c.Name == sessionCookieName {
			return rr.Code, Sessions.Get(c.Value)
		}
	}
	t.Fatal("login succeeded without a session cookie")
	return 0, nil
}

func m3ChangePassword(sess *Session, current, next string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/change-password",
		strings.NewReader(`{"currentPassword":"`+current+`","newPassword":"`+next+`"}`))
	for _, c := range cookies {
		req.AddCookie(c)
	}
	req = req.WithContext(contextWithSession(req.Context(), sess))
	rr := httptest.NewRecorder()
	ChangePassword(rr, req)
	return rr
}

// m3Restart simulates a process restart: sessions are gone and the registry
// is read back from disk.
func m3Restart(t *testing.T) {
	t.Helper()
	Sessions.DeleteByUsername(m3User)
	if err := InitUserRegistry(WebsiteBasePath); err != nil {
		t.Fatal(err)
	}
}

func m3WalletOpens(t *testing.T, password string) bool {
	t.Helper()
	w, err := wallet.LoadJSONFromDir(Users.GetEntry(m3User).WalletDir, 0, password, SigName, SigName2)
	if err != nil {
		return false
	}
	w.Wipe()
	return true
}

func m3DiskEntry(t *testing.T) UserEntry {
	t.Helper()
	if err := Users.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(WebsiteBasePath, "users.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]UserEntry
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	for _, pw := range []string{m3Old, m3New} {
		if strings.Contains(string(data), pw) {
			t.Fatalf("users.json holds a plaintext password")
		}
	}
	return m[m3User]
}

// m3OnePasswordWorks: exactly `want` logs in (and so opens the wallet), the
// other password does not.
func m3OnePasswordWorks(t *testing.T, want, other string) {
	t.Helper()
	if code, _ := m3Login(t, m3User, other); code == http.StatusOK {
		t.Fatalf("login with the abandoned password %q succeeded", other)
	}
	if code, _ := m3Login(t, m3User, want); code != http.StatusOK {
		t.Fatalf("login with %q: status %d, want 200", want, code)
	}
	if !m3WalletOpens(t, want) {
		t.Fatalf("wallet does not open with %q", want)
	}
	if m3WalletOpens(t, other) {
		t.Fatalf("wallet still opens with %q", other)
	}
}

func m3CrashAt(stage string) {
	rotationStageHook = func(s string) bool { return s == stage }
}

// Crash after the registry holds the pending hash, before the wallet is
// re-encrypted: the old password still opens the wallet and a login with it
// abandons the rotation.
func TestM3CrashBeforeWalletWriteKeepsOldPassword(t *testing.T) {
	newRotationEnv(t)
	m3Register(t, m3User, m3Old)
	_, sess := m3Login(t, m3User, m3Old)
	m3CrashAt(stagePendingSaved)
	m3ChangePassword(sess, m3Old, m3New)
	rotationStageHook = nil
	m3Restart(t)

	if code, _ := m3Login(t, m3User, m3New); code == http.StatusOK {
		t.Fatal("the new password logged in although the wallet was never re-encrypted")
	}
	if code, _ := m3Login(t, m3User, m3Old); code != http.StatusOK {
		t.Fatalf("old password after a crash before the wallet write: status %d, want 200", code)
	}
	if e := m3DiskEntry(t); e.PendingPasswordHash != "" {
		t.Fatal("a login with the old password must abandon the pending rotation")
	}
	m3Restart(t)
	m3OnePasswordWorks(t, m3Old, m3New)
}

// Crash after the wallet is under the new password, before the registry's
// hash is switched: the new password logs in and finishes the rotation; the
// old one is refused.
func TestM3CrashAfterWalletWriteFinishesWithNewPassword(t *testing.T) {
	newRotationEnv(t)
	m3Register(t, m3User, m3Old)
	_, sess := m3Login(t, m3User, m3Old)
	m3CrashAt(stageWalletWritten)
	m3ChangePassword(sess, m3Old, m3New)
	rotationStageHook = nil
	m3Restart(t)

	if code, _ := m3Login(t, m3User, m3Old); code == http.StatusOK {
		t.Fatal("the old password logged in although the wallet is under the new one")
	}
	if code, _ := m3Login(t, m3User, m3New); code != http.StatusOK {
		t.Fatalf("new password after a crash after the wallet write: status %d, want 200", code)
	}
	if e := m3DiskEntry(t); e.PendingPasswordHash != "" {
		t.Fatal("a login with the new password must finish the rotation")
	}
	m3Restart(t)
	m3OnePasswordWorks(t, m3New, m3Old)
}

func TestM3CompletedRotation(t *testing.T) {
	newRotationEnv(t)
	m3Register(t, m3User, m3Old)
	_, sess := m3Login(t, m3User, m3Old)
	if rr := m3ChangePassword(sess, m3Old, m3New); rr.Code != http.StatusOK {
		t.Fatalf("change password: %d %s", rr.Code, rr.Body.String())
	}
	if e := m3DiskEntry(t); e.PendingPasswordHash != "" {
		t.Fatal("a completed rotation leaves no pending hash")
	}
	m3Restart(t)
	m3OnePasswordWorks(t, m3New, m3Old)
}

func TestM3WrongCurrentPasswordChangesNothing(t *testing.T) {
	newRotationEnv(t)
	m3Register(t, m3User, m3Old)
	_, sess := m3Login(t, m3User, m3Old)
	if rr := m3ChangePassword(sess, "not-the-password", m3New); rr.Code == http.StatusOK {
		t.Fatal("rotation with a wrong current password succeeded")
	}
	if e := m3DiskEntry(t); e.PendingPasswordHash != "" {
		t.Fatal("a refused rotation must not leave a pending hash")
	}
	m3Restart(t)
	m3OnePasswordWorks(t, m3Old, m3New)
}

// A login of the same account that has authenticated but not yet loaded (and
// written back) the wallet must hold the rotation off: otherwise it writes
// the ciphertext it read under the old password over the rotated file.
func TestM3RotationWaitsForOverlappingLogin(t *testing.T) {
	newRotationEnv(t)
	m3Register(t, m3User, m3Old)
	_, sess := m3Login(t, m3User, m3Old)

	inLoad, release := make(chan struct{}), make(chan struct{})
	loginBeforeLoadHook = func(u string) {
		if u == m3User {
			close(inLoad)
			<-release
		}
	}
	loginDone := make(chan int, 1)
	go func() {
		code, _ := m3Login(t, m3User, m3Old)
		loginDone <- code
	}()
	<-inLoad
	loginBeforeLoadHook = nil

	changeDone := make(chan int, 1)
	go func() { changeDone <- m3ChangePassword(sess, m3Old, m3New).Code }()
	select {
	case <-changeDone:
		close(release)
		<-loginDone
		t.Fatal("the rotation ran while a login of the same account was between authentication and the wallet write")
	case <-time.After(500 * time.Millisecond):
	}
	close(release)
	if code := <-loginDone; code != http.StatusOK {
		t.Fatalf("overlapping login: status %d", code)
	}
	// That login ended the session the rotation came from.
	if code := <-changeDone; code == http.StatusOK {
		t.Fatal("a rotation from a session a newer login ended must be refused")
	}
	m3Restart(t)
	m3OnePasswordWorks(t, m3Old, m3New)
}

// While one account rotates, its own logins wait, another account's do not.
func TestM3RotationBlocksOnlyItsAccount(t *testing.T) {
	newRotationEnv(t)
	const bob = "bob@example.com"
	m3Register(t, m3User, m3Old)
	m3Register(t, bob, m3Old)
	_, sess := m3Login(t, m3User, m3Old)

	inRotation, release := make(chan struct{}), make(chan struct{})
	rotationStageHook = func(s string) bool {
		if s == stageWalletWritten {
			close(inRotation)
			<-release
		}
		return false
	}
	changeDone := make(chan int, 1)
	go func() { changeDone <- m3ChangePassword(sess, m3Old, m3New).Code }()
	<-inRotation

	bobDone := make(chan int, 1)
	go func() { code, _ := m3Login(t, bob, m3Old); bobDone <- code }()
	select {
	case code := <-bobDone:
		if code != http.StatusOK {
			t.Fatalf("other account's login: %d", code)
		}
	case <-time.After(10 * time.Second):
		close(release)
		t.Fatal("another account's login was blocked by a rotation")
	}

	aliceDone := make(chan int, 1)
	go func() { code, _ := m3Login(t, m3User, m3New); aliceDone <- code }()
	select {
	case code := <-aliceDone:
		close(release)
		<-changeDone
		t.Fatalf("a login of the rotating account completed (%d) during the rotation", code)
	case <-time.After(500 * time.Millisecond):
	}
	close(release)
	if code := <-changeDone; code != http.StatusOK {
		t.Fatalf("rotation: %d", code)
	}
	if code := <-aliceDone; code != http.StatusOK {
		t.Fatalf("login with the new password after the rotation: %d", code)
	}
	m3Restart(t)
	m3OnePasswordWorks(t, m3New, m3Old)
}

// The registry format stays compatible: entries without a pending hash do
// not write the field.
func TestM3PendingHashOmittedWhenEmpty(t *testing.T) {
	data, err := json.Marshal(UserEntry{PasswordHash: "h"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "pending") {
		t.Fatalf("empty pending hash serialized: %s", data)
	}
}

// The wallet store fails (and so does the rollback): both hashes stay and
// the login with the password the file is really under settles it.
func TestM3WalletStoreFailureLeavesAWorkingPassword(t *testing.T) {
	newRotationEnv(t)
	m3Register(t, m3User, m3Old)
	_, sess := m3Login(t, m3User, m3Old)
	dir := Users.GetEntry(m3User).WalletDir
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
	if rr := m3ChangePassword(sess, m3Old, m3New); rr.Code == http.StatusOK {
		t.Skip("wallet directory still writable (running as root?)")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	m3Restart(t)
	m3OnePasswordWorks(t, m3Old, m3New)
	if e := m3DiskEntry(t); e.PendingPasswordHash != "" {
		t.Fatal("the login with the old password must abandon the failed rotation")
	}
}

// The pending hash is appended to a journal whose directory does not sync
// (not durable): a power cut could lose it, so the wallet is not re-encrypted
// - only the old password opens it, and a login with it settles the rotation.
func TestRotationStopsWhenThePendingHashIsNotDurable(t *testing.T) {
	newRotationEnv(t)
	m3Register(t, m3User, m3Old)
	_, sess := m3Login(t, m3User, m3Old)
	if err := Users.Close(); err != nil { // fold: the next change creates the journal
		t.Fatal(err)
	}
	saved := syncDir
	t.Cleanup(func() { syncDir = saved })
	syncDir = func(string) error { return errors.New("injected directory sync failure") }
	rr := m3ChangePassword(sess, m3Old, m3New)
	syncDir = saved
	if rr.Code == http.StatusOK {
		t.Fatalf("password changed on a pending hash that is not durable: %s", rr.Body.String())
	}
	if !m3WalletOpens(t, m3Old) || m3WalletOpens(t, m3New) {
		t.Fatal("the wallet was re-encrypted on a pending hash that is not durable")
	}
	m3Restart(t)
	m3OnePasswordWorks(t, m3Old, m3New)
}

// The wallet file is renamed into place but its directory does not sync (it
// cannot be opened to sync it): the new hash is not committed, both stay.
// A login while the directory still does not sync leaves both hashes; once
// the directory syncs, the login with the password the file is under settles.
func TestRotationKeepsBothHashesWhenTheWalletIsNotDurable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens a directory without read permission")
	}
	newRotationEnv(t)
	m3Register(t, m3User, m3Old)
	_, sess := m3Login(t, m3User, m3Old)
	dir := Users.GetEntry(m3User).WalletDir
	if err := os.Chmod(dir, 0o300); err != nil { // write and search, no read: rename works, open fails
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	rr := m3ChangePassword(sess, m3Old, m3New)
	if rr.Code == http.StatusOK {
		t.Fatalf("password change reported done although the wallet is not durable: %s", rr.Body.String())
	}
	if e := m3DiskEntry(t); e.PendingPasswordHash == "" ||
		bcrypt.CompareHashAndPassword([]byte(e.PasswordHash), []byte(m3Old)) != nil {
		t.Fatal("the rotation was committed although the wallet is not durable")
	}
	// The directory stays unopenable through the next login.
	m3Restart(t)
	if code, _ := m3Login(t, m3User, m3New); code != http.StatusOK {
		t.Fatalf("login while the wallet directory does not sync: status %d, want 200", code)
	}
	if e := m3DiskEntry(t); e.PendingPasswordHash == "" ||
		bcrypt.CompareHashAndPassword([]byte(e.PasswordHash), []byte(m3Old)) != nil {
		t.Fatal("a login whose wallet directory did not sync must keep both hashes")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	m3Restart(t)
	m3OnePasswordWorks(t, m3New, m3Old)
	if e := m3DiskEntry(t); e.PendingPasswordHash != "" {
		t.Fatal("the login with the new password must finish the rotation once the directory syncs")
	}
}

// A second change while one is still pending would replace the only hash
// that opens the file. It is refused and the pending hash stays.
func TestSecondChangeWhilePendingIsRefused(t *testing.T) {
	newRotationEnv(t)
	m3Register(t, m3User, m3Old)
	_, sess := m3Login(t, m3User, m3Old)
	m3CrashAt(stagePendingSaved)
	m3ChangePassword(sess, m3Old, m3New)
	rotationStageHook = nil
	e := Users.GetEntry(m3User)
	if e == nil || e.PendingPasswordHash == "" {
		t.Fatal("setup: the first change left no pending hash")
	}
	pending := e.PendingPasswordHash
	const third = "third-password-3"
	rr := m3ChangePassword(sess, m3Old, third)
	if rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(),
		"Your previous password change is not finished yet. Log out and log in again, then change the password.") {
		t.Fatalf("second change while one is pending: %d %s", rr.Code, rr.Body.String())
	}
	e = Users.GetEntry(m3User)
	if e == nil || e.PendingPasswordHash != pending {
		t.Fatal("the pending hash changed")
	}
	if bcrypt.CompareHashAndPassword([]byte(e.PasswordHash), []byte(m3Old)) != nil {
		t.Fatal("the login hash changed")
	}
	if !m3WalletOpens(t, m3Old) || m3WalletOpens(t, m3New) || m3WalletOpens(t, third) {
		t.Fatal("the wallet file changed while a change was pending")
	}
}
