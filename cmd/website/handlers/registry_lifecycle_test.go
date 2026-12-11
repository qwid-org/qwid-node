package handlers

// Registry lifecycle (audit 2026-12-09 plan 07 step 3): R2-WEB-01, DELTA-07,
// R2-WEB-06, DELTA-08, WEB-11. Adopted from the run-2 and run-1 lane
// reproducers (research_r3_web_r2_test.go, research_r3_web_run1_test.go,
// research_2026_12_04_delta_web_test.go), inverted to assert the fix.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// mailedTokens returns the confirmation and release tokens mailed to addr, in
// order.
func mailedTokens(env *emailTestEnv, addr string) (confirm, rel []string) {
	env.mu.Lock()
	defer env.mu.Unlock()
	for _, m := range env.mails {
		if m.to != addr {
			continue
		}
		if c := tokenInLink.FindStringSubmatch(m.body); c != nil {
			confirm = append(confirm, c[1])
		}
		if r := releaseInLink.FindStringSubmatch(m.body); r != nil {
			rel = append(rel, r[1])
		}
	}
	return
}

func registerFrom(t *testing.T, ip, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/register", strings.NewReader(body))
	req.RemoteAddr = ip + ":40000"
	rr := httptest.NewRecorder()
	Register(rr, req)
	return rr
}

func resendAs(username string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	ctx := context.WithValue(context.Background(), sessionContextKey, &Session{Username: username})
	ResendVerification(rr, httptest.NewRequest(http.MethodPost, "/api/email/resend", nil).WithContext(ctx))
	return rr
}

// R2-WEB-01: a registration of an address an unconfirmed sign-up holds -
// however old - releases nothing; the owner's fresh link still confirms the
// owner's own wallet, and the newcomer's password opens nothing.
func TestResearchR2Web01_ResentLinkLosesToNewcomer(t *testing.T) {
	env := newRotationEnv(t)
	const addr = "owner@example.com"
	m3Register(t, addr, "owner-pass-11")
	ownerWallet := Users.GetEntry(addr).Address
	ageEntry(t, addr, verificationTTL+time.Hour) // signed up 25 h ago, first mail lost
	if rr := resendAs(addr); rr.Code != http.StatusOK {
		t.Fatalf("resend: %d %s", rr.Code, rr.Body.String())
	}
	confirm, _ := mailedTokens(env, addr)
	fresh := confirm[len(confirm)-1]

	rr := postRegister(t, `{"email":"`+addr+`","password":"newcomer-pw-22"}`)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "We sent a mail to") {
		t.Fatalf("newcomer registration: %d %s", rr.Code, rr.Body.String())
	}
	if _, rel := mailedTokens(env, addr); len(rel) != 1 {
		t.Fatalf("release links mailed: %d, want 1", len(rel))
	}
	if ids := Users.ReleasedIDs(addr); len(ids) != 0 {
		t.Fatalf("R2-WEB-01: a registration released the owner's sign-up: %v", ids)
	}
	if rr := verify(t, fresh); rr.Code != http.StatusOK {
		t.Fatalf("R2-WEB-01: the owner's fresh link: %d %s", rr.Code, rr.Body.String())
	}
	e := Users.GetEntry(addr)
	if !e.EmailVerified || e.Address != ownerWallet {
		t.Fatalf("R2-WEB-01: address confirmed=%v for wallet %s, want the owner's %s", e.EmailVerified, e.Address, ownerWallet)
	}
	if _, _, err := Users.Authenticate(addr, "newcomer-pw-22"); err == nil {
		t.Fatal("R2-WEB-01: the newcomer's password opens the address")
	}
}

// R2-WEB-01, third case: a registration refused for its password releases
// nothing and mails nothing.
func TestResearchR2Web01_RefusedRegistrationStillReleases(t *testing.T) {
	env := newRotationEnv(t)
	const addr = "owner@example.com"
	m3Register(t, addr, "owner-pass-11")
	ageEntry(t, addr, verificationTTL+time.Hour)
	mails := len(env.mails)
	rr := postRegister(t, `{"email":"`+addr+`","password":"`+strings.Repeat("p", 80)+`"}`)
	if rr.Code == http.StatusOK || Users.GetEntry(addr) == nil || len(Users.ReleasedIDs(addr)) != 0 || len(env.mails) != mails {
		t.Fatalf("R2-WEB-01: refused registration %d; entry kept %v; released %v; mails %d -> %d",
			rr.Code, Users.GetEntry(addr) != nil, Users.ReleasedIDs(addr), mails, len(env.mails))
	}
}

// R2-WEB-01, second half: four registrations of an unconfirmed address
// release nothing - the owner still logs in by address - and its mailbox gets
// at most 3 release links an hour.
func TestResearchR2Web01_OwnerPushedOutOfLoginByAddress(t *testing.T) {
	env := newRotationEnv(t)
	const addr = "owner@example.com"
	m3Register(t, addr, "owner-pass-11")
	for i := 0; i < 4; i++ {
		ageEntry(t, addr, verificationTTL+time.Hour)
		postRegister(t, `{"email":"`+addr+`","password":"newcomer-pw-`+string(rune('a'+i))+`x"}`)
	}
	if code, _ := m3Login(t, addr, "owner-pass-11"); code != http.StatusOK {
		t.Fatalf("R2-WEB-01: the owner's password by address: %d", code)
	}
	if ids := Users.ReleasedIDs(addr); len(ids) != 0 {
		t.Fatalf("released: %v", ids)
	}
	if _, rel := mailedTokens(env, addr); len(rel) != maxVerificationMailsPerUser {
		t.Fatalf("release links mailed to one mailbox in an hour: %d, want %d", len(rel), maxVerificationMailsPerUser)
	}
}

// Parity (shared predicate takeToken): a confirmation link releases nothing
// and a release link confirms nothing; neither is spent by the wrong route.
func TestTokenKindsDoNotCross(t *testing.T) {
	env := newEmailTestEnv(t)
	const addr = "vic@example.com"
	mustRegister(t, addr, "squatter-pw1")
	postRegister(t, `{"email":"`+addr+`","password":"owner-pw-22"}`)
	confirm, rel := mailedTokens(env, addr)
	if len(confirm) != 1 || len(rel) != 1 {
		t.Fatalf("tokens mailed: %d confirm, %d release", len(confirm), len(rel))
	}
	if rr := release(t, confirm[0]); rr.Code == http.StatusOK || len(Users.ReleasedIDs(addr)) != 0 {
		t.Fatalf("a confirmation link released: %d", rr.Code)
	}
	if rr := verify(t, rel[0]); rr.Code == http.StatusOK || Users.GetEntry(addr).EmailVerified {
		t.Fatalf("a release link confirmed: %d", rr.Code)
	}
	if _, ok := Verifications.peekToken(tokenConfirm, confirm[0]); !ok {
		t.Fatal("the release route spent the confirmation token")
	}
	if rr := release(t, rel[0]); rr.Code != http.StatusOK || len(Users.ReleasedIDs(addr)) != 1 {
		t.Fatalf("the release link after a wrong-route try: %d", rr.Code)
	}
}

// DELTA-07 (adopted from TestResearchDeltaWeb01_SquatThenScannerConfirms): a
// mail gateway that fetches both links (GET) changes nothing; the owner's
// POSTs release the squat and confirm the owner's own account.
func TestResearchDeltaWeb01_SquatThenScannerConfirms(t *testing.T) {
	env := newEmailTestEnv(t)
	const addr = "victim@corp.example"
	if rr := registerFrom(t, "203.0.113.7", `{"email":"`+addr+`","password":"attacker-pass-1"}`); rr.Code != http.StatusOK {
		t.Fatalf("setup: the attacker's registration failed: %d %s", rr.Code, rr.Body.String())
	}
	if rr := registerFrom(t, "198.51.100.9", `{"email":"`+addr+`","password":"victim-pass-1"}`); rr.Code != http.StatusOK {
		t.Fatalf("the victim's registration: %d %s", rr.Code, rr.Body.String())
	}
	confirm, rel := mailedTokens(env, addr)
	if len(confirm) != 1 || len(rel) != 1 {
		t.Fatalf("mails to the victim: %d confirm, %d release", len(confirm), len(rel))
	}
	g1 := linkGet(VerifyEmail, "/api/verify-email", confirm[0])
	g2 := linkGet(ReleaseEmail, "/api/release-email", rel[0])
	if e := Users.GetEntry(addr); g1.Code != http.StatusOK || g2.Code != http.StatusOK || e.EmailVerified ||
		env.paidCount() != 0 || len(Users.ReleasedIDs(addr)) != 0 || !strings.Contains(g1.Body.String(), `method="post"`) {
		t.Fatalf("DELTA-07: a scanner's GETs changed the account (%d, %d): verified=%v paid=%d released=%v",
			g1.Code, g2.Code, e.EmailVerified, env.paidCount(), Users.ReleasedIDs(addr))
	}
	if rr := release(t, rel[0]); rr.Code != http.StatusOK {
		t.Fatalf("the victim's release: %d %s", rr.Code, rr.Body.String())
	}
	if rr := registerFrom(t, "198.51.100.9", `{"email":"`+addr+`","password":"victim-pass-1"}`); rr.Code != http.StatusOK {
		t.Fatalf("the victim's registration after the release: %d", rr.Code)
	}
	confirm, _ = mailedTokens(env, addr)
	if rr := verify(t, confirm[len(confirm)-1]); rr.Code != http.StatusOK {
		t.Fatalf("the victim's POST: %d", rr.Code)
	}
	if e := Users.GetEntry(addr); !e.EmailVerified || env.paidCount() != 1 {
		t.Fatalf("the victim's account: verified=%v paid=%d", e.EmailVerified, env.paidCount())
	}
	if _, _, err := Users.Authenticate(addr, "victim-pass-1"); err != nil {
		t.Fatal("the confirmed account is not the victim's")
	}
}

// DELTA-08 (adopted from TestResearchDeltaWeb02_RegistrationsExhaustTheGlobalMailCap):
// once registrations used their share of the hourly mail cap, a resend still
// goes out. The registrations' share is charged through takeMailBudget(true),
// the call Register's mail makes, instead of 150 key generations.
func TestResearchDeltaWeb02_RegistrationsExhaustTheGlobalMailCap(t *testing.T) {
	env := newEmailTestEnv(t)
	if rr := registerFrom(t, "198.51.100.9", `{"email":"alice@example.com","password":"password123"}`); rr.Code != http.StatusOK {
		t.Fatalf("alice: %d", rr.Code)
	}
	for i := 1; i < maxRegistrationMailsPerHour; i++ {
		if !takeMailBudget(true) {
			t.Fatalf("registration mail %d refused below the share", i)
		}
	}
	if takeMailBudget(true) {
		t.Fatal("DELTA-08: registrations took more than their share")
	}
	before := len(env.mails)
	if rr := resendAs("alice@example.com"); rr.Code != http.StatusOK || len(env.mails) != before+1 {
		t.Fatalf("DELTA-08: after %d registration mails a resend: %d, mails %d -> %d",
			maxRegistrationMailsPerHour, rr.Code, before, len(env.mails))
	}
}

// R2-WEB-06 (adopted from TestResearchR2Web06_CrashInReleaseLosesTheWalletPath):
// a crash at the release's registry save leaves users.json naming a wallet
// directory that exists; after a restart the owner logs in, and a release
// that completes keeps the wallet where it was.
func TestResearchR2Web06_CrashInReleaseLosesTheWalletPath(t *testing.T) {
	env := newRotationEnv(t)
	const addr = "owner@example.com"
	m3Register(t, addr, "owner-pass-11")
	dir := Users.GetEntry(addr).WalletDir
	postRegister(t, `{"email":"`+addr+`","password":"newcomer-pw-22"}`)
	_, rel := mailedTokens(env, addr)
	if len(rel) != 1 {
		t.Fatalf("release links: %d", len(rel))
	}
	saved := atomicBeforeRename
	t.Cleanup(func() { atomicBeforeRename = saved })
	diskDirExists := false
	atomicBeforeRename = func() error {
		_, err := os.Stat(dir)
		diskDirExists = err == nil
		return errors.New("simulated crash")
	}
	crashed := release(t, rel[0])
	atomicBeforeRename = saved
	Sessions.DeleteByUsername(addr)
	if err := InitUserRegistry(WebsiteBasePath); err != nil { // restart
		t.Fatal(err)
	}
	afterRestart, _ := m3Login(t, addr, "owner-pass-11")
	if crashed.Code == http.StatusOK || !diskDirExists || afterRestart != http.StatusOK || Users.GetEntry(addr).WalletDir != dir {
		t.Fatalf("R2-WEB-06: release at the crash %d; wallet directory there %v; owner login after restart %d",
			crashed.Code, diskDirExists, afterRestart)
	}
	if rr := release(t, rel[0]); rr.Code != http.StatusOK {
		t.Fatalf("release after the restart: %d", rr.Code)
	}
	ids := Users.ReleasedIDs(addr)
	if len(ids) != 1 || Users.GetEntry(ids[0]).WalletDir != dir {
		t.Fatalf("released entries %v", ids)
	}
	if _, err := os.Stat(filepath.Join(dir, "wallet0.json")); err != nil {
		t.Fatalf("R2-WEB-06: the released entry's wallet: %v", err)
	}
	code, s := m3Login(t, addr, "owner-pass-11")
	if code != http.StatusOK {
		t.Fatalf("owner login after the release: %d", code)
	}
	Sessions.DeleteByUsername(s.Username)
}

// WEB-11 (adopted from TestResearchWeb11_OneDomainTakesEveryWelcomePayment):
// one registrable domain gets at most maxWelcomePerDomainPerHour payments an
// hour; another domain's user is still paid.
func TestResearchWeb11_OneDomainTakesEveryWelcomePayment(t *testing.T) {
	env := newEmailTestEnv(t)
	var n int64
	buildWelcomeTxFunc = func(a common.Address) (transactionsDefinition.Transaction, error) {
		n++
		var tx transactionsDefinition.Transaction
		tx.TxData.Recipient = a
		tx.Height = 1
		tx.Hash = common.BytesToHash(common.GetByteInt64(n))
		return tx, nil
	}
	add := func(email string) {
		Users.mu.Lock()
		Users.users[email] = &UserEntry{PasswordHash: "x", WalletDir: WebsiteBasePath, Address: strings.Repeat("ab", 20),
			Email: email, EmailVerified: true}
		Users.mu.Unlock()
	}
	for i := 0; i < maxWelcomePerHour; i++ {
		e := fmt.Sprintf("u%d@mx%d.catchall.example", i, i%3) // subdomains share the domain
		add(e)
		tryPayWelcome(e)
	}
	add("alice@example.org")
	msg := tryPayWelcome("alice@example.org")
	paid := env.paidCount()
	if paid != maxWelcomePerDomainPerHour+1 || !strings.Contains(msg, "on their way") {
		t.Fatalf("WEB-11: %d payments (want %d of one domain and alice's); alice: %q", paid, maxWelcomePerDomainPerHour+1, msg)
	}
}

func TestDomainKey(t *testing.T) {
	for _, c := range [][2]string{
		{"u@a.x.com", "x.com"},
		{"u@b.x.com", "x.com"},
		{"u@x.com", "x.com"},
		{"u@mail.x.co.uk", "x.co.uk"},
		{"u@x.co.uk", "x.co.uk"},
		{"u@1.2.3.4", "1.2.3.4"},
		{"u@co.uk", "co.uk"},
	} {
		if got := domainKey(c[0]); got != c[1] {
			t.Errorf("domainKey(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}
