package handlers

import (
	"net/http"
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

// releaseByMailbox registers addr again, as a newcomer: that mails the
// holder's mailbox a release link, and the mailbox presses its button
// (R2-WEB-01). The newcomer's registration itself creates nothing.
func releaseByMailbox(t *testing.T, addr string) {
	t.Helper()
	registerLimiter, verificationMailLimiter = newRateLimiter(), newRateLimiter()
	var tok string
	saved := sendMailFunc
	sendMailFunc = func(to, subject, body string) error {
		if m := releaseInLink.FindStringSubmatch(body); m != nil {
			tok = m[1]
		}
		return saved(to, subject, body)
	}
	holder, _ := Users.EmailHolder(addr)
	rr := postRegister(t, `{"email":"`+addr+`","password":"newcomer-pw-00"}`)
	sendMailFunc = saved
	if rr.Code != http.StatusOK || tok == "" {
		t.Fatalf("registration of a held address: %d %s, release link %q", rr.Code, rr.Body.String(), tok)
	}
	if !Users.Exists(holder) {
		t.Fatal("the newcomer's registration released the holder")
	}
	if rr := release(t, tok); rr.Code != http.StatusOK {
		t.Fatalf("release: %d %s", rr.Code, rr.Body.String())
	}
}

func TestM5MailboxReleasesUnconfirmedSignup(t *testing.T) {
	newRotationEnv(t)
	var oldTok string
	sendMailFunc = func(_, _, body string) error {
		if m := tokenInLink.FindStringSubmatch(body); m != nil && oldTok == "" {
			oldTok = m[1]
		}
		return nil
	}
	m3Register(t, "vic@example.com", "squatter-pw1")
	oldDir := Users.GetEntry("vic@example.com").WalletDir
	// The squatter holds a live session of the account the mailbox discards.
	code, oldSess := m3Login(t, "vic@example.com", "squatter-pw1")
	if code != 200 {
		t.Fatalf("squatter login: %d", code)
	}
	oldCT, err := os.ReadFile(filepath.Join(oldDir, "wallet0.json"))
	if err != nil || len(oldCT) == 0 {
		t.Fatalf("old wallet unreadable: %v", err)
	}
	releaseByMailbox(t, "vic@example.com")
	mustRegister(t, "vic@example.com", "owner-pw-22")
	t.Cleanup(func() { Sessions.DeleteByUsername("vic@example.com") })
	// The old session is gone: it cannot rotate the password of the new account.
	if Sessions.Holds(oldSess) {
		t.Fatal("old session survived the release")
	}
	if rr := m3ChangePassword(oldSess, "squatter-pw1", "taken-over-33"); rr.Code == 200 {
		t.Fatal("old session changed the new account's password")
	}
	if _, _, err := Users.Authenticate("vic@example.com", "owner-pw-22"); err != nil {
		t.Fatal("new password does not work")
	}
	if _, _, err := Users.Authenticate("vic@example.com", "taken-over-33"); err == nil {
		t.Fatal("new account's password was replaced")
	}
	// The old wallet stays byte for byte where it was, under the released id
	// (R2-WEB-06: nothing is renamed).
	ids := Users.ReleasedIDs("vic@example.com")
	if len(ids) != 1 {
		t.Fatalf("released ids: %v", ids)
	}
	rel := Users.GetEntry(ids[0])
	if rel.Email != "" || rel.EmailVerified || rel.WelcomePaid || rel.ReleasedEmail != "vic@example.com" || rel.WalletDir != oldDir {
		t.Fatalf("released entry: %+v", rel)
	}
	if got, err := os.ReadFile(filepath.Join(oldDir, "wallet0.json")); err != nil || string(got) != string(oldCT) {
		t.Fatalf("archived wallet changed or missing: %v", err)
	}
	newDir := Users.GetEntry("vic@example.com").WalletDir
	if newDir == oldDir {
		t.Fatal("new account reuses the released wallet directory")
	}
	if nw, err := os.ReadFile(filepath.Join(newDir, "wallet0.json")); err != nil || string(nw) == string(oldCT) {
		t.Fatalf("new wallet missing or the old one: %v", err)
	}
	// The old token cannot verify the new account.
	if rr := verify(t, oldTok); rr.Code == 200 {
		t.Fatal("old token verified")
	}
	if e := Users.GetEntry("vic@example.com"); e.EmailVerified {
		t.Fatal("new account verified by old token")
	}
}

// The squatter keeps its credentials: it still logs in with its old password
// and reaches its OLD wallet; the new registrant is unaffected.
func TestM5ReleasedAccountKeepsCredentials(t *testing.T) {
	newRotationEnv(t)
	m3Register(t, "vic@example.com", "squatter-pw1")
	oldAddr := Users.GetEntry("vic@example.com").Address
	releaseByMailbox(t, "vic@example.com")
	mustRegister(t, "vic@example.com", "owner-pw-22")
	newAddr := Users.GetEntry("vic@example.com").Address
	if newAddr == oldAddr {
		t.Fatal("new account has the old address")
	}
	// Old credentials: the old wallet, under the released id.
	code, s1 := m3Login(t, "vic@example.com", "squatter-pw1")
	if code != 200 || s1 == nil {
		t.Fatalf("old password no longer logs in: %d", code)
	}
	if s1.Username == "vic@example.com" || !strings.Contains(s1.Username, "#") {
		t.Fatalf("released session under %q", s1.Username)
	}
	if got := Users.GetEntry(s1.Username).Address; got != oldAddr {
		t.Fatalf("released login reached %s, want old wallet %s", got, oldAddr)
	}
	t.Cleanup(func() { Sessions.DeleteByUsername(s1.Username) })
	// New credentials: the new wallet; both sessions coexist.
	code, s2 := m3Login(t, "vic@example.com", "owner-pw-22")
	if code != 200 || s2.Username != "vic@example.com" {
		t.Fatalf("new login: %d", code)
	}
	if !Sessions.Holds(s1) || !Sessions.Holds(s2) {
		t.Fatal("logins interfere")
	}
	// The released account cannot be verified, resent to, or paid.
	if ok, _ := Users.ClaimWelcome(s1.Username, "", 0); ok {
		t.Fatal("released account claimed the welcome payment")
	}
	if code, _ := m3Login(t, "vic@example.com", "wrong-pw-9999"); code != 401 {
		t.Fatalf("wrong password: %d", code)
	}
	// The released entry survives a restart.
	if err := InitUserRegistry(WebsiteBasePath); err != nil {
		t.Fatal(err)
	}
	if ids := Users.ReleasedIDs("vic@example.com"); len(ids) != 1 {
		t.Fatalf("released ids after restart: %v", ids)
	}
}

// A token issued for an earlier account of the same name never verifies the
// account that replaced it, even if it survived the release.
func TestM5TokenBoundToAccountGeneration(t *testing.T) {
	env := newEmailTestEnv(t)
	mustRegister(t, "vic@example.com", "squatter-pw1")
	oldTok := tokenOf(t, env)
	// Keep the old token alive: the release's token cleanup fails or is raced.
	saved := Verifications
	snapshot := map[string]pendingVerification{}
	saved.mu.Lock()
	for k, v := range saved.pending {
		snapshot[k] = v
	}
	saved.mu.Unlock()
	time.Sleep(1100 * time.Millisecond) // CreatedAt has second resolution
	releaseByMailbox(t, "vic@example.com")
	mustRegister(t, "vic@example.com", "owner-pw-22")
	saved.mu.Lock()
	for k, v := range snapshot {
		saved.pending[k] = v
	}
	saved.mu.Unlock()
	if rr := verify(t, oldTok); rr.Code == 200 {
		t.Fatal("surviving old token verified the new account")
	}
	if e := Users.GetEntry("vic@example.com"); e.EmailVerified || e.WelcomePaid || env.paidCount() != 0 {
		t.Fatalf("new account verified/paid: %+v", e)
	}
}

// A sign-up under an alias holds the mailbox; the release link goes to the
// alias it registered, and frees the mailbox for the plain address.
func TestM5AliasHolderReleasedByItsMailbox(t *testing.T) {
	env := newEmailTestEnv(t)
	mustRegister(t, "vic+x@example.com", "squatter-pw1")
	releaseByMailbox(t, "vic@example.com")
	// WEB-3 (final review): the link goes to the address being registered.
	if m := env.lastMail(t); m.to != "vic@example.com" || !strings.Contains(m.body, "/api/release-email?token=") {
		t.Fatalf("release mail: %+v", m)
	}
	if Users.Exists("vic+x@example.com") || len(Users.ReleasedIDs("vic+x@example.com")) != 1 {
		t.Fatal("alias entry not re-keyed")
	}
	mustRegister(t, "vic@example.com", "owner-pw-22")
}

// An unconfirmed sign-up holds its address at any age: only its mailbox
// releases it, a registration never does (R2-WEB-01).
func TestM5UnconfirmedHeldAtAnyAge(t *testing.T) {
	env := newEmailTestEnv(t)
	mustRegister(t, "vic@example.com", "squatter-pw1")
	ageEntry(t, "vic@example.com", 10*verificationTTL)
	rr := postRegister(t, `{"email":"vic@example.com","password":"owner-pw-22"}`)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "We sent a mail to") {
		t.Fatalf("registration of a held address: %d %s", rr.Code, rr.Body.String())
	}
	if m := env.lastMail(t); m.to != "vic@example.com" || releaseInLink.FindStringSubmatch(m.body) == nil {
		t.Fatalf("no release link mailed: %+v", m)
	}
	if _, _, err := Users.Authenticate("vic@example.com", "squatter-pw1"); err != nil {
		t.Fatal("entry was replaced")
	}
	if _, _, err := Users.Authenticate("vic@example.com", "owner-pw-22"); err == nil {
		t.Fatal("the newcomer's password opens the address")
	}
	if ids := Users.ReleasedIDs("vic@example.com"); len(ids) != 0 {
		t.Fatalf("released: %v", ids)
	}
}

func TestM5VerifiedStillBlocks(t *testing.T) {
	env := newEmailTestEnv(t)
	mustRegister(t, "vic@example.com", "squatter-pw1")
	if rr := verify(t, tokenOf(t, env)); rr.Code != 200 {
		t.Fatal("verify")
	}
	ageEntry(t, "vic@example.com", 10*verificationTTL)
	mails := len(env.mails)
	if rr := postRegister(t, `{"email":"vic@example.com","password":"owner-pw-22"}`); rr.Code != 400 {
		t.Fatalf("verified account did not block: %d", rr.Code)
	}
	if Users.EmailTaken("vic@example.com") != true {
		t.Fatal("EmailTaken false for verified")
	}
	// Welcome-paid but flagged unverified (inconsistent) is never released either.
	Users.mu.Lock()
	Users.users["vic@example.com"].EmailVerified = false
	Users.mu.Unlock()
	if rr := postRegister(t, `{"email":"vic@example.com","password":"owner-pw-22"}`); rr.Code != 400 {
		t.Fatalf("welcome-paid entry was replaced: %d", rr.Code)
	}
	if len(env.mails) != mails {
		t.Fatal("a release link was mailed for a confirmed account")
	}
}

// The token is consumed only once MarkEmailVerified has saved.
func TestM5TokenKeptWhenMarkVerifiedFails(t *testing.T) {
	env := newEmailTestEnv(t)
	mustRegister(t, "vic@example.com", "squatter-pw1")
	tok := tokenOf(t, env)
	// Make users.json unwritable: a non-empty directory in its place.
	up := filepath.Join(WebsiteBasePath, "users.json")
	data, err := os.ReadFile(up)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(up); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(up, "x"), 0700); err != nil {
		t.Fatal(err)
	}
	if rr := verify(t, tok); rr.Code == 200 {
		t.Fatal("verify succeeded despite save failure")
	}
	if e := Users.GetEntry("vic@example.com"); e.EmailVerified {
		t.Fatal("verified in memory")
	}
	if err := os.RemoveAll(up); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(up, data, 0600); err != nil {
		t.Fatal(err)
	}
	if rr := verify(t, tok); rr.Code != 200 {
		t.Fatalf("token was consumed by the failed attempt: %d %s", rr.Code, strings.TrimSpace(rr.Body.String()))
	}
}

func mustRegister(t *testing.T, email, pw string) {
	t.Helper()
	if rr := postRegister(t, `{"email":"`+email+`","password":"`+pw+`"}`); rr.Code != 200 {
		t.Fatalf("register %s: %d %s", email, rr.Code, rr.Body.String())
	}
}

// A released-entry login must not reset the owner's failure counters.
func TestM5ReleasedLoginKeepsOwnerLockoutCounters(t *testing.T) {
	newRotationEnv(t)
	m3Register(t, "vic@example.com", "squatter-pw1")
	releaseByMailbox(t, "vic@example.com")
	mustRegister(t, "vic@example.com", "owner-pw-22")
	t.Cleanup(func() { Sessions.DeleteByUsername("vic@example.com") })
	ip := "203.0.113.9"
	for i := 0; i < 3; i++ {
		recordLoginFailure("vic@example.com", ip)
	}
	code, s := m3Login(t, "vic@example.com", "squatter-pw1")
	if code != 200 {
		t.Fatalf("released login: %d", code)
	}
	t.Cleanup(func() { Sessions.DeleteByUsername(s.Username) })
	if n := loginLockoutGlobal.count(accountKey("vic@example.com")); n != 3 {
		t.Fatalf("global failures after released login: %d, want 3", n)
	}
	if n := loginLockout.count(lockoutKey("vic@example.com", ip)); n != 3 {
		t.Fatalf("pair failures after released login: %d, want 3", n)
	}
}

// A release is never refused for the number of released entries; login by
// address tries only the newest ones, older ones log in by exact released id.
func TestM5ReleasedCapDoesNotBlockRegistration(t *testing.T) {
	newRotationEnv(t)
	n := maxReleasedPerAddress + 1
	for i := 0; i <= n; i++ {
		mustRegister(t, "vic@example.com", "pw-generation-"+string(rune('a'+i)))
		if i < n {
			time.Sleep(1100 * time.Millisecond) // distinct release ids
			releaseByMailbox(t, "vic@example.com")
		}
	}
	t.Cleanup(func() { Sessions.DeleteByUsername("vic@example.com") })
	all := 0
	Users.mu.RLock()
	var oldest string
	for id, e := range Users.users {
		if e.ReleasedName != "" {
			all++
			if oldest == "" || releasedAt(id) < releasedAt(oldest) {
				oldest = id
			}
		}
	}
	Users.mu.RUnlock()
	if all != n {
		t.Fatalf("released entries: %d, want %d", all, n)
	}
	ids := Users.ReleasedIDs("vic@example.com")
	if len(ids) != maxReleasedPerAddress {
		t.Fatalf("login by address would try %d entries", len(ids))
	}
	for _, id := range ids {
		if id == oldest {
			t.Fatal("login by address tries the oldest entry")
		}
	}
	ip := "203.0.113.9"
	recordLoginFailure("vic@example.com", ip)
	// By address the oldest generation's password does not work...
	if code, _ := m3Login(t, "vic@example.com", "pw-generation-a"); code != http.StatusUnauthorized {
		t.Fatalf("login by address with the oldest password: %d", code)
	}
	// ...by its exact released id it opens that wallet ('#' survives loginKey).
	code, s := m3Login(t, oldest, "pw-generation-a")
	if code != 200 || s.Username != oldest {
		t.Fatalf("login by released id: %d", code)
	}
	t.Cleanup(func() { Sessions.DeleteByUsername(oldest) })
	if s.Wallet == nil || s.Wallet.HomePath != Users.GetEntry(oldest).WalletDir {
		t.Fatal("session does not hold the released wallet")
	}
	// The address's counters are untouched by the id login (2 failures: the
	// recorded one and the rejected login above).
	if n := loginLockoutGlobal.count(accountKey("vic@example.com")); n != 2 {
		t.Fatalf("address failures after released-id login: %d, want 2", n)
	}
}

// AUD-FINAL M2: the generation check and the mark happen under one lock, so a
// release-and-re-register between VerifyEmail's lookup and its mark cannot
// confirm the new account with the old account's link.
func TestFinalM2MarkVerifiedOnlyForItsGeneration(t *testing.T) {
	newRotationEnv(t)
	mustRegister(t, "gen@example.com", "gen-password1")
	gen := Users.GetEntry("gen@example.com").CreatedAt
	// The account is released and the address registered again: a newer
	// generation now sits under the same name.
	ageEntry(t, "gen@example.com", verificationTTL+time.Hour)
	if ok, err := Users.MarkEmailVerifiedIfGen("gen@example.com", gen+"x"); ok || err != nil {
		t.Fatalf("stale generation marked: %v %v", ok, err)
	}
	if Users.GetEntry("gen@example.com").EmailVerified {
		t.Fatal("newer generation confirmed by a stale link")
	}
	cur := Users.GetEntry("gen@example.com").CreatedAt
	if ok, err := Users.MarkEmailVerifiedIfGen("gen@example.com", cur); !ok || err != nil {
		t.Fatalf("current generation refused: %v %v", ok, err)
	}
	if !Users.GetEntry("gen@example.com").EmailVerified {
		t.Fatal("not marked")
	}
	if ok, _ := Users.MarkEmailVerifiedIfGen("nobody@example.com", cur); ok {
		t.Fatal("unknown user marked")
	}
}

// WEB-3 (final review, adopted from the rev-web probe): the release link goes to the address being registered, the one the
// reply names: an alias whose mail is never delivered no longer locks its
// mailbox out.
func TestAliasHolderDoesNotLockOutMailbox(t *testing.T) {
	env := newEmailTestEnv(t)
	mustRegister(t, "vic+x@example.com", "squatter-pw1")
	ageEntry(t, "vic+x@example.com", 10*verificationTTL)
	before := len(env.mails)
	rr := postRegister(t, `{"email":"vic@example.com","password":"owner-pw-22"}`)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "We sent a mail to vic@example.com") {
		t.Fatalf("registration of a held mailbox: %d %s", rr.Code, rr.Body.String())
	}
	tok := ""
	for _, m := range env.mails[before:] {
		if m.to != "vic@example.com" {
			continue // the provider never delivers vic+x@
		}
		if mm := releaseInLink.FindStringSubmatch(m.body); mm != nil {
			tok = mm[1]
		}
	}
	if tok == "" {
		t.Fatalf("WEB-3: no release link mailed to the address the reply names: %+v", env.mails[before:])
	}
	if rr := release(t, tok); rr.Code != http.StatusOK {
		t.Fatalf("release: %d %s", rr.Code, rr.Body.String())
	}
	if Users.Exists("vic+x@example.com") || len(Users.ReleasedIDs("vic+x@example.com")) != 1 {
		t.Fatal("alias entry not released")
	}
	mustRegister(t, "vic@example.com", "owner-pw-22")
}
