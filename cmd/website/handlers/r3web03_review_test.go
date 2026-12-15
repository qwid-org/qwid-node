package handlers

// Adopted from the independent review of R3-WEB-03 (per-account sale voucher
// budget, commit 0e2268b2; Low-1 to Low-4, Info-1). The reviewer's Low-1 and
// Low-3 finding tests are inverted; the others pin a rule that held.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func revBudget(t *testing.T) *big.Int {
	b, ok := new(big.Int).SetString(saleTestBudget, 10)
	if !ok {
		t.Fatal("budget")
	}
	return b
}

// A failed users.json save signs nothing and leaves no charge, in memory or on
// disk; the next request (save working) is charged normally. The commit has no
// test for this path.
func TestRevWeb03SaveFailureSignsNothing(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	body := signedCheckout(t, env, map[string]string{"buyer": saleTestBuyer, "maxUsd": "100000000000"})
	atomicBeforeRename = func() error { return errors.New("disk full") }
	rec := saleRequest(t, "/api/sale/voucher", "POST", body, env.cookie)
	atomicBeforeRename = nil
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "\"voucher\"") {
		t.Fatalf("save failure: %d %s", rec.Code, rec.Body.String())
	}
	if got := Users.GetEntry(env.user).SaleVoucherUsd; got != "" {
		t.Fatalf("in-memory spend %q after a failed save", got)
	}
	if data, _ := os.ReadFile(Users.filePath); strings.Contains(string(data), "sale_voucher_usd") {
		t.Fatalf("users.json holds a spend after a failed save: %s", data)
	}
	if rec := voucherAt(t, env, env.cookie, "/api/sale/voucher", "100000000000"); rec.Code != http.StatusOK {
		t.Fatalf("after the disk recovered: %d %s", rec.Code, rec.Body.String())
	}
	if got := Users.GetEntry(env.user).SaleVoucherUsd; got != "100000000000" {
		t.Fatalf("spend %q", got)
	}
}

// The early check exists so that a refused request keeps its challenge: the
// same signed proof with a fitting maxUsd still gets a voucher. The commit
// has no test for it.
func TestRevWeb03OverBudgetKeepsChallenge(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	over := new(big.Int).Add(revBudget(t), big.NewInt(1)).String()
	body := signedCheckout(t, env, map[string]string{"buyer": saleTestBuyer, "maxUsd": over})
	if rec := saleRequest(t, "/api/sale/voucher", "POST", body, env.cookie); rec.Code != http.StatusForbidden {
		t.Fatalf("over budget: %d %s", rec.Code, rec.Body.String())
	}
	body["maxUsd"] = saleTestBudget
	if rec := saleRequest(t, "/api/sale/voucher", "POST", body, env.cookie); rec.Code != http.StatusOK {
		t.Fatalf("same challenge, fitting maxUsd: %d %s", rec.Code, rec.Body.String())
	}
}

// The budget is per account: one account spending its whole budget leaves
// another's untouched.
func TestRevWeb03BudgetIsPerAccount(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	bob := "bob@example.com"
	Users.users[bob] = &UserEntry{Address: "00000000000000000000000000000000000000b0", Email: bob, EmailVerified: true, KycApproved: true}
	token, err := Sessions.Create(bob, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Sessions.Delete(token) })
	bobCookie := &http.Cookie{Name: sessionCookieName, Value: token}
	if rec := voucherAt(t, env, env.cookie, "/api/sale/voucher", saleTestBudget); rec.Code != http.StatusOK {
		t.Fatalf("alice: %d %s", rec.Code, rec.Body.String())
	}
	if rec := voucherAt(t, env, bobCookie, "/api/sale/voucher", saleTestBudget); rec.Code != http.StatusOK {
		t.Fatalf("bob after alice spent hers: %d %s", rec.Code, rec.Body.String())
	}
	if a, b := Users.GetEntry(env.user).SaleVoucherUsd, Users.GetEntry(bob).SaleVoucherUsd; a != saleTestBudget || b != saleTestBudget {
		t.Fatalf("spends alice %q bob %q", a, b)
	}
}

// Many sessions of one account race for 30% vouchers: exactly three are
// signed each round and the spend is 90%. Rounds repeat to give a race a
// chance the commit's two-request test may not.
func TestRevWeb03ConcurrentManySessions(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	const n = 8
	cookies := []*http.Cookie{env.cookie}
	for i := 1; i < n; i++ {
		token, err := Sessions.Create(env.user, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { Sessions.Delete(token) })
		cookies = append(cookies, &http.Cookie{Name: sessionCookieName, Value: token})
	}
	const thirty = "60000000000"
	for round := 0; round < 5; round++ {
		Users.mu.Lock()
		Users.users[env.user].SaleVoucherUsd = ""
		Users.mu.Unlock()
		financialLimiter = newRateLimiter()
		bodies := make([]map[string]interface{}, n)
		for i, c := range cookies {
			e := *env
			e.cookie = c
			bodies[i] = signedCheckout(t, &e, map[string]string{"buyer": saleTestBuyer, "maxUsd": thirty})
			env.external = e.external
		}
		financialLimiter = newRateLimiter()
		codes := make([]int, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range cookies {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				codes[i] = saleRequest(t, "/api/sale/voucher", "POST", bodies[i], cookies[i]).Code
			}(i)
		}
		close(start)
		wg.Wait()
		ok := 0
		for _, c := range codes {
			if c == http.StatusOK {
				ok++
			}
		}
		if got := Users.GetEntry(env.user).SaleVoucherUsd; ok != 3 || got != "180000000000" {
			t.Fatalf("round %d: %d signed (codes %v), spend %q; want 3 and 180000000000", round, ok, codes, got)
		}
	}
}

// firstReadHook runs hook before the first byte of r is read.
type firstReadHook struct {
	r     io.Reader
	hook  func()
	fired bool
}

func (f *firstReadHook) Read(p []byte) (int, error) {
	if !f.fired {
		f.fired = true
		f.hook()
	}
	return f.r.Read(p)
}

// Low-1: the KYC check runs on the session's name before the body is read;
// if the name's entry stops being approved while the request runs (the
// review's case: an unconfirmed sign-up released and the name registered
// again), the charge re-checks KYC on the entry it charges and refuses. The
// voucher routes now open only for an established account, which is never
// released, so the re-check is defence in depth: the test takes the approval
// away directly.
func TestRevWeb03ChargeRechecksKyc(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	body := signedCheckout(t, env, map[string]string{"buyer": saleTestBuyer, "maxUsd": saleTestBudget})
	raw, _ := json.Marshal(body)
	slow := &firstReadHook{r: bytes.NewReader(raw), hook: func() {
		Users.mu.Lock()
		Users.users[env.user].KycApproved = false
		Users.mu.Unlock()
	}}
	r := httptest.NewRequest("POST", "http://wallet.example/api/sale/voucher", slow)
	r.Host = "wallet.example"
	r.Header.Set("Origin", "http://wallet.example")
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(env.cookie)
	rec := httptest.NewRecorder()
	SaleRoutes()["/api/sale/voucher"](rec, r)
	if !slow.fired {
		t.Fatal("the handler never read the body")
	}
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not KYC-approved") {
		t.Fatalf("voucher charged to an unapproved entry: %d %s", rec.Code, rec.Body.String())
	}
	if e := Users.GetEntry(env.user); e.SaleVoucherUsd != "" {
		t.Fatalf("charged: %q", e.SaleVoucherUsd)
	}
}

// R3-WEB-03 (team lead): the challenge and voucher routes refuse an account
// that is not established, with the node views' 403: a KYC approval of an
// unconfirmed sign-up signs nothing and charges nothing.
func TestVoucherRoutesNeedEstablishedAccount(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	Users.users[env.user].EmailVerified = false
	refused := func(path string) {
		t.Helper()
		rec := saleRequest(t, path, "POST", map[string]string{"buyer": saleTestBuyer, "qwid": "0x" + saleTestQwid, "maxUsd": saleTestBudget}, env.cookie)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "Confirm your email address before buying QWD") {
			t.Fatalf("%s for an unconfirmed sign-up: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	for _, path := range []string{"/api/sale/challenge", "/api/sale/checkout", "/api/sale/voucher"} {
		refused(path)
	}
	t.Run("gate off", func(t *testing.T) {
		t.Setenv("SALE_VOUCHER_KEY_FILE", "")
		refused("/api/sale/challenge")
		refused("/api/sale/checkout")
	})
	if e := Users.GetEntry(env.user); e.SaleVoucherUsd != "" {
		t.Fatalf("charged: %q", e.SaleVoucherUsd)
	}
	Users.users[env.user].EmailVerified = true
	if rec := voucherAt(t, env, env.cookie, "/api/sale/voucher", saleTestBudget); rec.Code != http.StatusOK {
		t.Fatalf("confirmed: %d %s", rec.Code, rec.Body.String())
	}
}

// Low-3: an admin's hand edit of sale_voucher_usd never stops the site. A
// bare JSON number of digits is that spend, null none; any other value loads,
// is kept as written and refuses that account's vouchers only.
func TestRevWeb03HandEditedSpendLoads(t *testing.T) {
	for raw, want := range map[string]string{`0`: "0", `150000000000`: "150000000000", `"7"`: "7", `null`: "",
		`-1`: "-1", `1.5`: "1.5", `1e9`: "1e9", `true`: "true", `{}`: "{}", `[1]`: "[1]"} {
		var e UserEntry
		if err := json.Unmarshal([]byte(`{"sale_voucher_usd":`+raw+`}`), &e); err != nil || string(e.SaleVoucherUsd) != want {
			t.Fatalf("%s: %q %v, want %q", raw, e.SaleVoucherUsd, err, want)
		}
		if _, ok := saleSpend(e.SaleVoucherUsd); ok != (want == "" || want == "0" || want == "7" || want == "150000000000") {
			t.Fatalf("%s reads %v", raw, ok)
		}
	}
	env := newSaleTestEnv(t)
	env.approve()
	bob := "bob@example.com"
	Users.users[bob] = &UserEntry{Address: "00000000000000000000000000000000000000b0", Email: bob, EmailVerified: true, KycApproved: true}
	if err := Users.save(bob); err != nil {
		t.Fatal(err)
	}
	if err := Users.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(Users.filePath)
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]map[string]json.RawMessage
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	file[env.user]["sale_voucher_usd"] = json.RawMessage(`1e9`)
	file[bob]["sale_voucher_usd"] = json.RawMessage(`0`)
	if data, err = json.Marshal(file); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Users.filePath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := InitUserRegistry(filepath.Dir(Users.filePath)); err != nil {
		t.Fatalf("a hand-edited spend stopped the registry: %v", err)
	}
	if rec := voucherAt(t, env, env.cookie, "/api/sale/voucher", "1"); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "unreadable") {
		t.Fatalf("spend 1e9: %d %s", rec.Code, rec.Body.String())
	}
	token, err := Sessions.Create(bob, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Sessions.Delete(token) })
	if rec := voucherAt(t, env, &http.Cookie{Name: sessionCookieName, Value: token}, "/api/sale/voucher", saleTestBudget); rec.Code != http.StatusOK {
		t.Fatalf("bob, spend 0: %d %s", rec.Code, rec.Body.String())
	}
	if a, b := Users.GetEntry(env.user).SaleVoucherUsd, Users.GetEntry(bob).SaleVoucherUsd; a != "1e9" || b != saleTestBudget {
		t.Fatalf("spends %q %q", a, b)
	}
}

// prevUserEntry is UserEntry as of dcfd294e (the binary before R3-WEB-03).
type prevUserEntry struct {
	PasswordHash        string `json:"password_hash"`
	PendingPasswordHash string `json:"pending_password_hash,omitempty"`
	WalletDir           string `json:"wallet_dir"`
	Address             string `json:"address"`
	CreatedAt           string `json:"created_at"`
	Email               string `json:"email,omitempty"`
	EmailVerified       bool   `json:"email_verified,omitempty"`
	WelcomePaid         bool   `json:"welcome_paid,omitempty"`
	WelcomeTxHash       string `json:"welcome_tx_hash,omitempty"`
	WelcomeTxHeight     int64  `json:"welcome_tx_height,omitempty"`
	KycApproved         bool   `json:"kyc_approved,omitempty"`
	ReleasedEmail       string `json:"released_email,omitempty"`
	ReleasedName        string `json:"released_name,omitempty"`
	KeysIncomplete      bool   `json:"keys_incomplete,omitempty"`
}

// Info-1, kept as a rule: the previous binary reads a users.json with
// sale_voucher_usd (unknown field, ignored) and its first save writes the
// registry without it - so the runbook keeps a copy of users.json across a
// rollback.
func TestRevWeb03PreviousBinaryDropsSpend(t *testing.T) {
	cur := map[string]*UserEntry{"alice@example.com": {KycApproved: true, SaleVoucherUsd: saleTestBudget}}
	data, err := json.Marshal(cur)
	if err != nil {
		t.Fatal(err)
	}
	var old map[string]*prevUserEntry
	if err := json.Unmarshal(data, &old); err != nil {
		t.Fatalf("previous binary cannot read the new registry: %v", err)
	}
	rewritten, _ := json.Marshal(old)
	var back map[string]*UserEntry
	if err := json.Unmarshal(rewritten, &back); err != nil {
		t.Fatal(err)
	}
	if back["alice@example.com"].SaleVoucherUsd != "" {
		t.Fatal("spend survived the old binary's save")
	}
}

// Low-2, kept as the server's rule: every voucher issued is charged, so a
// second request after an abandoned 1,020 USD attempt is refused with 980 USD
// left. The page (sale.js) reuses its unexpired voucher on a retry instead of
// asking again.
func TestRevWeb03EachVoucherIsCharged(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	if rec := voucherAt(t, env, env.cookie, "/api/sale/checkout", "102000000000"); rec.Code != http.StatusOK {
		t.Fatalf("first attempt: %d %s", rec.Code, rec.Body.String())
	}
	rec := voucherAt(t, env, env.cookie, "/api/sale/checkout", "102000000000")
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "$980.00 left") {
		t.Fatalf("retry: %d %s", rec.Code, rec.Body.String())
	}
}

// maxUsd and SALE_USER_BUDGET_USD parse fail closed: nothing malformed is
// clamped, accepted or charged.
func TestRevWeb03Parsing(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	post := func(maxUsd interface{}) *httptest.ResponseRecorder {
		financialLimiter = newRateLimiter()
		return saleRequest(t, "/api/sale/voucher", "POST", map[string]interface{}{"buyer": saleTestBuyer, "maxUsd": maxUsd}, env.cookie)
	}
	for _, bad := range []interface{}{"", " ", "0", "00", "-1", "+1", "1e3", "1.5", "0x10", "NaN", "Inf", "１", "1 000", "1_000",
		"1" + strings.Repeat("0", 32), 5, 5.0, nil, true} {
		if rec := post(bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("maxUsd %#v: %d %s", bad, rec.Code, rec.Body.String())
		}
	}
	if rec := post(strings.Repeat("9", 32)); rec.Code != http.StatusForbidden {
		t.Fatalf("32 nines: %d %s", rec.Code, rec.Body.String())
	}
	if got := Users.GetEntry(env.user).SaleVoucherUsd; got != "" {
		t.Fatalf("charged %q by malformed requests", got)
	}
	if rec := voucherAt(t, env, env.cookie, "/api/sale/voucher", " 0000000001 "); rec.Code != http.StatusOK {
		t.Fatalf("padded 1: %d %s", rec.Code, rec.Body.String())
	}
	if got := Users.GetEntry(env.user).SaleVoucherUsd; got != "1" {
		t.Fatalf("spend %q, want 1", got)
	}
	for _, b := range []string{"2e11", "200000000000.0", "+200000000000", "0x2E90EDD000", "-5", "１", strings.Repeat("9", 33)} {
		t.Setenv("SALE_USER_BUDGET_USD", b)
		if rec := post("1"); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("budget %q: %d %s", b, rec.Code, rec.Body.String())
		}
	}
	t.Setenv("SALE_USER_BUDGET_USD", " 200000000000 ")
	if rec := voucherAt(t, env, env.cookie, "/api/sale/voucher", "1"); rec.Code != http.StatusOK {
		t.Fatalf("budget with spaces: %d %s", rec.Code, rec.Body.String())
	}
}

// Both voucher routes refuse a POST without Origin or Referer before anything
// is judged or charged.
func TestRevWeb03VoucherRoutesNeedSameOrigin(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	for _, path := range []string{"/api/sale/voucher", "/api/sale/checkout"} {
		r := httptest.NewRequest("POST", "http://wallet.example"+path, strings.NewReader(`{"buyer":"`+saleTestBuyer+`","maxUsd":"1"}`))
		r.Host = "wallet.example"
		r.AddCookie(env.cookie)
		rec := httptest.NewRecorder()
		SaleRoutes()[path](rec, r)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "cross-origin") {
			t.Fatalf("%s without Origin: %d %s", path, rec.Code, rec.Body.String())
		}
	}
}

// Every other registry writer keeps sale_voucher_usd: password rotation,
// address change, email confirmation, the welcome claim, and a release
// (the spend moves with the released entry, the new registrant starts at 0
// and unapproved); all of it survives a reload from disk.
func TestRevWeb03SpendSurvivesOtherWriters(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	if rec := voucherAt(t, env, env.cookie, "/api/sale/voucher", "150000000000"); rec.Code != http.StatusOK {
		t.Fatalf("voucher: %d %s", rec.Code, rec.Body.String())
	}
	check := func(id, step string) {
		t.Helper()
		if got := Users.GetEntry(id); got == nil || got.SaleVoucherUsd != "150000000000" {
			t.Fatalf("after %s: %+v", step, got)
		}
	}
	if err := Users.SetPendingPasswordHash(env.user, "h2"); err != nil {
		t.Fatal(err)
	}
	if err := Users.CommitPendingPassword(env.user, "h2"); err != nil {
		t.Fatal(err)
	}
	check(env.user, "password rotation")
	if err := Users.SetIdentityAddress(env.user, "00000000000000000000000000000000000a11cf"); err != nil {
		t.Fatal(err)
	}
	check(env.user, "address change")
	if _, err := Users.ClaimWelcome(env.user, "ab", 7); err != nil {
		t.Fatal(err)
	}
	check(env.user, "welcome claim")
	if err := InitUserRegistry(filepath.Dir(Users.filePath)); err != nil {
		t.Fatal(err)
	}
	check(env.user, "reload")
	// Release needs an unconfirmed sign-up without a welcome claim (the
	// voucher routes need a confirmed one, so this is the registry rule alone).
	Users.users[env.user].WelcomePaid = false
	Users.users[env.user].EmailVerified = false
	if ok, err := Users.ReleaseUnconfirmed(env.user, env.user, ""); err != nil || !ok {
		t.Fatalf("release: %v %v", ok, err)
	}
	ids := Users.ReleasedIDs(env.user)
	if len(ids) != 1 {
		t.Fatalf("released ids %v", ids)
	}
	check(ids[0], "release")
	if err := Users.Create(env.user, "new-registrant-pw", t.TempDir(), "00000000000000000000000000000000000beef0", env.user); err != nil {
		t.Fatal(err)
	}
	if e := Users.GetEntry(env.user); e.SaleVoucherUsd != "" || e.KycApproved {
		t.Fatalf("new registrant inherits: %+v", e)
	}
	if err := InitUserRegistry(filepath.Dir(Users.filePath)); err != nil {
		t.Fatal(err)
	}
	check(ids[0], "release and reload")
	if ok, err := Users.MarkEmailVerifiedIfGen(env.user, Users.GetEntry(env.user).CreatedAt); err != nil || !ok {
		t.Fatalf("verify: %v %v", ok, err)
	}
	check(ids[0], "new registrant's confirmation")
}
