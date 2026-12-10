package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// emailTestEnv isolates the registry, the verification store, the limiters
// and the two side effects of the flow - mail and the welcome payment.
type emailTestEnv struct {
	mu    sync.Mutex
	mails []sentMail
	paid  []string // usernames paid
}

type sentMail struct{ to, subject, body string }

func (e *emailTestEnv) lastMail(t *testing.T) sentMail {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.mails) == 0 {
		t.Fatal("no verification mail was sent")
	}
	return e.mails[len(e.mails)-1]
}

func (e *emailTestEnv) paidCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.paid)
}

func newEmailTestEnv(t *testing.T) *emailTestEnv {
	t.Helper()
	logger.InitLogger()
	dir := t.TempDir()
	savedUsers, savedBase, savedVer := Users, WebsiteBasePath, Verifications
	savedReg, savedWelcome, savedMailLim := registerLimiter, welcomeLimiter, verificationMailLimiter
	savedSend, savedPay, savedURL := sendMailFunc, payWelcomeFunc, publicURLFunc
	savedS1, savedS2 := SigName, SigName2
	t.Cleanup(func() {
		Users, WebsiteBasePath, Verifications = savedUsers, savedBase, savedVer
		registerLimiter, welcomeLimiter, verificationMailLimiter = savedReg, savedWelcome, savedMailLim
		sendMailFunc, payWelcomeFunc, publicURLFunc = savedSend, savedPay, savedURL
		SigName, SigName2 = savedS1, savedS2
	})
	SigName, SigName2 = common.SigName(), common.SigName2()
	WebsiteBasePath = dir
	if err := InitUserRegistry(dir); err != nil {
		t.Fatal(err)
	}
	if err := InitEmailVerifications(dir); err != nil {
		t.Fatal(err)
	}
	savedFaucet, savedAsync := Faucet, runAsync
	t.Cleanup(func() { Faucet, runAsync = savedFaucet, savedAsync })
	if err := InitFaucetLedger(dir); err != nil {
		t.Fatal(err)
	}
	runAsync = func(f func()) { f() }
	registerLimiter = newRateLimiter()
	welcomeLimiter = newRateLimiter()
	verificationMailLimiter = newRateLimiter()
	env := &emailTestEnv{}
	sendMailFunc = func(to, subject, body string) error {
		env.mu.Lock()
		env.mails = append(env.mails, sentMail{to, subject, body})
		env.mu.Unlock()
		return nil
	}
	savedBuild, savedLookup := buildWelcomeTxFunc, welcomeLookupFunc
	t.Cleanup(func() { buildWelcomeTxFunc, welcomeLookupFunc = savedBuild, savedLookup })
	welcomeLookupFunc = func(common.Hash) (string, int64, error) { return "confirmed_db", 1, nil }
	buildWelcomeTxFunc = func(r common.Address) (transactionsDefinition.Transaction, error) {
		tx := transactionsDefinition.Transaction{Height: 1}
		copy(tx.Hash[:], r.GetBytes())
		tx.Hash[31] = 1
		return tx, nil
	}
	payWelcomeFunc = func(username string, _ transactionsDefinition.Transaction) {
		env.mu.Lock()
		env.paid = append(env.paid, username)
		env.mu.Unlock()
	}
	publicURLFunc = func() string { return "https://wallet.example" }
	return env
}

func postRegister(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/register", strings.NewReader(body))
	req.RemoteAddr = "203.0.113.7:40000"
	rr := httptest.NewRecorder()
	Register(rr, req)
	return rr
}

var tokenInLink = regexp.MustCompile(`/api/verify-email\?token=([0-9a-f]{64})`)

var releaseInLink = regexp.MustCompile(`/api/release-email\?token=([0-9a-f]{64})`)

// linkPost presses a mailed link's button: the POST its page's form makes.
func linkPost(h http.HandlerFunc, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("token="+token))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()
	h(rr, req)
	return rr
}

// verify presses the confirmation link's button (a POST: a GET confirms
// nothing, DELTA-07).
func verify(t *testing.T, token string) *httptest.ResponseRecorder {
	t.Helper()
	return linkPost(VerifyEmail, "/api/verify-email", token)
}

// release presses the release link's button.
func release(t *testing.T, token string) *httptest.ResponseRecorder {
	t.Helper()
	return linkPost(ReleaseEmail, "/api/release-email", token)
}

// linkGet opens a mailed link, as a mail client or a gateway scanning links does.
func linkGet(h http.HandlerFunc, path, token string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	h(rr, httptest.NewRequest(http.MethodGet, path+"?token="+token, nil))
	return rr
}

func TestNormalizeEmail(t *testing.T) {
	for in, want := range map[string]string{
		"  Alice@Example.COM ": "alice@example.com",
		"bob.smith@mail.org":   "bob.smith@mail.org",
	} {
		if got, err := normalizeEmail(in); err != nil || got != want {
			t.Errorf("normalizeEmail(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "no-at-sign", "a@b", "Alice <a@b.com>", "a@b.com\r\nBcc: x@y.com", "a b@c.com",
		strings.Repeat("a", 250) + "@b.com"} {
		if _, err := normalizeEmail(bad); err == nil {
			t.Errorf("normalizeEmail(%q) accepted", bad)
		}
	}
}

// The email address is the account name: the registry key, the session's
// username and the wallet directory all come from it.
func TestTheEmailIsTheAccountName(t *testing.T) {
	newEmailTestEnv(t)
	if rr := postRegister(t, `{"email":"Alice@Example.com","password":"password123"}`); rr.Code != http.StatusOK {
		t.Fatalf("registration failed: %d %s", rr.Code, rr.Body.String())
	}
	e := Users.GetEntry("alice@example.com")
	if e == nil || e.Email != "alice@example.com" {
		t.Fatalf("no account under the normalized address: %+v", e)
	}
	if !strings.HasPrefix(e.WalletDir, WebsiteBasePath+"/users/") || strings.Contains(strings.TrimPrefix(e.WalletDir, WebsiteBasePath+"/users/"), "/") {
		t.Fatalf("wallet directory %q is not one entry under users/", e.WalletDir)
	}
	if k := loginKey("  ALICE@example.COM "); k != "alice@example.com" {
		t.Fatalf("login key of an address = %q", k)
	}
	if k := loginKey("legacy_user"); k != "legacy_user" {
		t.Fatalf("a legacy username was changed to %q", k)
	}
}

// Characters that could leave the users/ directory are not part of any
// accepted address.
func TestEmailsThatAreNoSafeDirectoryName(t *testing.T) {
	for _, bad := range []string{"a/b@example.com", `a\b@example.com`, "a%2f@example.com", "a!b@example.com"} {
		if _, err := normalizeEmail(bad); err == nil {
			t.Errorf("normalizeEmail(%q) accepted", bad)
		}
	}
}

func TestRegisterRequiresAnEmail(t *testing.T) {
	newEmailTestEnv(t)
	rr := postRegister(t, `{"password":"password123"}`)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("registration without an email: status %d, want 400", rr.Code)
	}
}

// Registering sends the confirmation link and pays nothing yet; following the
// link pays the welcome QWD once.
func TestVerifiedEmailIsPaidOnce(t *testing.T) {
	env := newEmailTestEnv(t)
	rr := postRegister(t, `{"email":"Alice@Example.com","password":"password123"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("registration failed: %d %s", rr.Code, rr.Body.String())
	}
	if env.paidCount() != 0 {
		t.Fatal("the welcome QWD was paid before the email was confirmed")
	}
	mail := env.lastMail(t)
	if mail.to != "alice@example.com" {
		t.Fatalf("verification mail went to %q", mail.to)
	}
	m := tokenInLink.FindStringSubmatch(mail.body)
	if m == nil || !strings.Contains(mail.body, "https://wallet.example/api/verify-email?token=") {
		t.Fatalf("no verification link on the public URL in the mail: %q", mail.body)
	}
	if rr := verify(t, m[1]); rr.Code != http.StatusOK {
		t.Fatalf("verification failed: %d %s", rr.Code, rr.Body.String())
	}
	if env.paidCount() != 1 {
		t.Fatalf("paid %d times after verification, want 1", env.paidCount())
	}
	if e := Users.GetEntry("alice@example.com"); e == nil || !e.EmailVerified || !e.WelcomePaid {
		t.Fatalf("user entry after verification: %+v", e)
	}
	if rr := verify(t, m[1]); rr.Code == http.StatusOK {
		t.Fatal("a used token verified again")
	}
	if env.paidCount() != 1 {
		t.Fatal("reusing the link paid again")
	}
}

// One address, one account: a second registration with the same address (in
// any case) is refused with the generic message, so it is no oracle either.
func TestAnEmailRegistersOnlyOnce(t *testing.T) {
	env := newEmailTestEnv(t)
	if rr := postRegister(t, `{"email":"alice@example.com","password":"password123"}`); rr.Code != http.StatusOK {
		t.Fatalf("first registration failed: %d", rr.Code)
	}
	if rr := verify(t, tokenOf(t, env)); rr.Code != http.StatusOK {
		t.Fatalf("confirmation failed: %d", rr.Code)
	}
	rr := postRegister(t, `{"email":"ALICE@example.com","password":"password123"}`)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("second registration with the same email: status %d, want 400", rr.Code)
	}
	var resp map[string]string
	_ = json.NewDecoder(rr.Body).Decode(&resp)
	if resp["error"] != "Registration could not be completed. Please try different details." {
		t.Fatalf("the refusal discloses the address is taken: %q", resp["error"])
	}
}

func TestExpiredOrUnknownTokenDoesNotVerify(t *testing.T) {
	env := newEmailTestEnv(t)
	postRegister(t, `{"email":"alice@example.com","password":"password123"}`)
	token := tokenInLink.FindStringSubmatch(env.lastMail(t).body)[1]
	if rr := verify(t, strings.Repeat("0", 64)); rr.Code == http.StatusOK {
		t.Fatal("an unknown token verified")
	}
	Verifications.mu.Lock()
	for k, p := range Verifications.pending {
		p.ExpiresAt = time.Now().Add(-time.Minute).Unix()
		Verifications.pending[k] = p
	}
	Verifications.mu.Unlock()
	if rr := verify(t, token); rr.Code == http.StatusOK {
		t.Fatal("an expired token verified")
	}
	if env.paidCount() != 0 {
		t.Fatal("an expired token paid")
	}
}

// A logged-in user whose email is not confirmed can ask for a new link; one
// whose payment could not be made (hourly cap) gets it on the retry.
func TestResendVerificationAndRetryPayment(t *testing.T) {
	env := newEmailTestEnv(t)
	postRegister(t, `{"email":"alice@example.com","password":"password123"}`)
	before := len(env.mails)
	ctx := context.WithValue(context.Background(), sessionContextKey, &Session{Username: "alice@example.com"})
	resend := func() *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		ResendVerification(rr, httptest.NewRequest(http.MethodPost, "/api/email/resend", nil).WithContext(ctx))
		return rr
	}
	if rr := resend(); rr.Code != http.StatusOK || len(env.mails) != before+1 {
		t.Fatalf("resend: status %d, mails %d -> %d", rr.Code, before, len(env.mails))
	}
	// Fill the hourly cap, then verify: no payment yet, but the address is confirmed.
	for i := 0; i < maxWelcomePerHour; i++ {
		welcomeLimiter.allow("global", maxWelcomePerHour, time.Hour)
	}
	token := tokenInLink.FindStringSubmatch(env.lastMail(t).body)[1]
	if rr := verify(t, token); rr.Code != http.StatusOK {
		t.Fatalf("verification under the hourly cap failed: %d", rr.Code)
	}
	if env.paidCount() != 0 || Users.GetEntry("alice@example.com").WelcomePaid {
		t.Fatal("paid despite the hourly cap")
	}
	welcomeLimiter = newRateLimiter()
	if rr := resend(); rr.Code != http.StatusOK || env.paidCount() != 1 {
		t.Fatalf("retry after the cap: status %d, paid %d", rr.Code, env.paidCount())
	}
	if rr := resend(); env.paidCount() != 1 {
		t.Fatalf("a further retry paid again (status %d)", rr.Code)
	}
}

// Aliases that reach one mailbox count as one address: a "+tag" anywhere, and
// dots in a Gmail local part - otherwise each alias farms another payout.
func TestEmailAliasesShareOneAccount(t *testing.T) {
	for a, b := range map[string]string{
		"alice+1@example.com":     "alice@example.com",
		"a.lice@gmail.com":        "alice@gmail.com",
		"A.Lice+x@googlemail.com": "alice@gmail.com",
	} {
		if emailKey(a) != emailKey(b) {
			t.Errorf("emailKey(%q) = %q, emailKey(%q) = %q; want equal", a, emailKey(a), b, emailKey(b))
		}
	}
	if emailKey("a.lice@example.com") == emailKey("alice@example.com") {
		t.Error("dots were dropped outside Gmail, where they matter")
	}
	newEmailTestEnv(t)
	if rr := postRegister(t, `{"email":"alice@gmail.com","password":"password123"}`); rr.Code != http.StatusOK {
		t.Fatalf("first registration failed: %d", rr.Code)
	}
	postRegister(t, `{"email":"a.lice+2@gmail.com","password":"password123"}`)
	if Users.Exists("a.lice+2@gmail.com") {
		t.Fatal("an alias of a registered address registered again")
	}
}
