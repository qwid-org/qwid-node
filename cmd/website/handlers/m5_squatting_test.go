package handlers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ageEntry backdates an account's creation.
func ageEntry(t *testing.T, name string, age time.Duration) {
	t.Helper()
	Users.mu.Lock()
	defer Users.mu.Unlock()
	e := Users.users[name]
	if e == nil {
		t.Fatalf("no entry %s", name)
	}
	e.CreatedAt = time.Now().Add(-age).UTC().Format(time.RFC3339)
}

func tokenOf(t *testing.T, env *emailTestEnv) string {
	t.Helper()
	m := tokenInLink.FindStringSubmatch(env.lastMail(t).body)
	if m == nil {
		t.Fatal("no token in mail")
	}
	return m[1]
}

func TestM5AbandonedSignupNoLongerBlocks(t *testing.T) {
	env := newEmailTestEnv(t)
	if rr := postRegister(t, `{"email":"vic@example.com","password":"squatter-pw1"}`); rr.Code != 200 {
		t.Fatalf("first: %d %s", rr.Code, rr.Body.String())
	}
	oldTok := tokenOf(t, env)
	oldDir := Users.GetEntry("vic@example.com").WalletDir
	oldCT, _ := os.ReadFile(filepath.Join(oldDir, "wallet0.json"))
	_ = oldCT
	ageEntry(t, "vic@example.com", verificationTTL+time.Hour)

	if rr := postRegister(t, `{"email":"vic@example.com","password":"owner-pw-22"}`); rr.Code != 200 {
		t.Fatalf("owner registration blocked: %d %s", rr.Code, rr.Body.String())
	}
	// Fresh account: the owner's password works, the squatter's does not.
	if _, _, err := Users.Authenticate("vic@example.com", "owner-pw-22"); err != nil {
		t.Fatal("new password does not work")
	}
	if _, _, err := Users.Authenticate("vic@example.com", "squatter-pw1"); err == nil {
		t.Fatal("old password still works")
	}
	// Old wallet archived, not deleted.
	arch, _ := filepath.Glob(filepath.Join(WebsiteBasePath, "users", "_expired", "vic@example.com-*"))
	if len(arch) != 1 {
		t.Fatalf("archive entries: %v", arch)
	}
	if ents, err := os.ReadDir(arch[0]); err != nil || len(ents) == 0 {
		t.Fatalf("archive empty: %v", err)
	}
	// The old token cannot verify the new account.
	if rr := verify(t, oldTok); rr.Code == 200 {
		t.Fatal("old token verified")
	}
	if e := Users.GetEntry("vic@example.com"); e.EmailVerified {
		t.Fatal("new account verified by old token")
	}
	// The new mail's token works.
	if rr := verify(t, tokenOf(t, env)); rr.Code != 200 {
		t.Fatalf("new token: %d", rr.Code)
	}
}

func TestM5AliasOfStaleEntryReleased(t *testing.T) {
	newEmailTestEnv(t)
	postRegister(t, `{"email":"vic+x@example.com","password":"squatter-pw1"}`)
	ageEntry(t, "vic+x@example.com", verificationTTL+time.Hour)
	if rr := postRegister(t, `{"email":"vic@example.com","password":"owner-pw-22"}`); rr.Code != 200 {
		t.Fatalf("blocked: %d", rr.Code)
	}
	if Users.Exists("vic+x@example.com") {
		t.Fatal("stale alias entry kept")
	}
}

func TestM5YoungUnverifiedStillBlocks(t *testing.T) {
	newEmailTestEnv(t)
	postRegister(t, `{"email":"vic@example.com","password":"squatter-pw1"}`)
	ageEntry(t, "vic@example.com", verificationTTL-time.Hour)
	if rr := postRegister(t, `{"email":"vic@example.com","password":"owner-pw-22"}`); rr.Code != 400 {
		t.Fatalf("young unverified did not block: %d", rr.Code)
	}
	if _, _, err := Users.Authenticate("vic@example.com", "squatter-pw1"); err != nil {
		t.Fatal("entry was replaced")
	}
}

func TestM5VerifiedStillBlocks(t *testing.T) {
	env := newEmailTestEnv(t)
	postRegister(t, `{"email":"vic@example.com","password":"squatter-pw1"}`)
	if rr := verify(t, tokenOf(t, env)); rr.Code != 200 {
		t.Fatal("verify")
	}
	ageEntry(t, "vic@example.com", 10*verificationTTL)
	if rr := postRegister(t, `{"email":"vic@example.com","password":"owner-pw-22"}`); rr.Code != 400 {
		t.Fatalf("verified account did not block: %d", rr.Code)
	}
	if Users.EmailTaken("vic@example.com") != true {
		t.Fatal("EmailTaken false for verified")
	}
	// Welcome-paid but flagged unverified (inconsistent) is never archived either.
	Users.mu.Lock()
	Users.users["vic@example.com"].EmailVerified = false
	Users.mu.Unlock()
	if rr := postRegister(t, `{"email":"vic@example.com","password":"owner-pw-22"}`); rr.Code != 400 {
		t.Fatalf("welcome-paid entry was replaced: %d", rr.Code)
	}
}

// The token is consumed only once MarkEmailVerified has saved.
func TestM5TokenKeptWhenMarkVerifiedFails(t *testing.T) {
	env := newEmailTestEnv(t)
	postRegister(t, `{"email":"vic@example.com","password":"squatter-pw1"}`)
	tok := tokenOf(t, env)
	// Make users.json unwritable: a non-empty directory in its place.
	up := filepath.Join(WebsiteBasePath, "users.json")
	data, _ := os.ReadFile(up)
	os.Remove(up)
	os.MkdirAll(filepath.Join(up, "x"), 0700)
	if rr := verify(t, tok); rr.Code == 200 {
		t.Fatal("verify succeeded despite save failure")
	}
	if e := Users.GetEntry("vic@example.com"); e.EmailVerified {
		t.Fatal("verified in memory")
	}
	os.RemoveAll(up)
	os.WriteFile(up, data, 0600)
	if rr := verify(t, tok); rr.Code != 200 {
		t.Fatalf("token was consumed by the failed attempt: %d %s", rr.Code, strings.TrimSpace(rr.Body.String()))
	}
}
