package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/logger"
)

const limitTestHost = "wallet.example.test"

// limitPost sends body to h as main.go wires it (CorsMiddleware outermost),
// from ip, as a same-origin browser request.
func limitPost(h http.HandlerFunc, path, body, ip string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "http://"+limitTestHost+path, strings.NewReader(body))
	r.Host = limitTestHost
	r.Header.Set("Origin", ownOrigin(r)) // the site's own page (WEBSITE_PUBLIC_URL's origin when a test sets it)
	r.Header.Set("Content-Type", "application/json")
	r.RemoteAddr = ip + ":40000"
	w := httptest.NewRecorder()
	CorsMiddleware(h)(w, r)
	return w
}

func freshLoginLimiters(t *testing.T) {
	t.Helper()
	saved := []*rateLimiter{loginLimiter, loginLockout, loginLockoutGlobal}
	t.Cleanup(func() { loginLimiter, loginLockout, loginLockoutGlobal = saved[0], saved[1], saved[2] })
	loginLimiter, loginLockout, loginLockoutGlobal = newRateLimiter(), newRateLimiter(), newRateLimiter()
}

func (rl *rateLimiter) keys() []string {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	var ks []string
	for k := range rl.entries {
		ks = append(ks, k)
	}
	return ks
}

// WEB-02 (adopted from TestResearchWeb02_FailedLoginsPinAttackerSizedKeys):
// a 2 MiB login name gets the generic 401 and adds no key; a failed login of
// a name within the bound stores keys of at most 40 bytes.
func TestFailedLoginsStoreBoundedKeys(t *testing.T) {
	logger.InitLogger()
	if err := InitUserRegistry(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	freshLoginLimiters(t)

	const n = 12
	name := strings.Repeat("a", maxRequestBodyBytes-200)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body := `{"username":"` + name + fmt.Sprint(i) + `","password":"x"}`
			if w := limitPost(Login, "/api/login", body, fmt.Sprintf("192.0.2.%d", i+1)); w.Code != http.StatusUnauthorized {
				t.Errorf("request %d: %d %s", i, w.Code, w.Body.String())
			}
		}(i)
	}
	wg.Wait()
	if k := append(loginLockout.keys(), loginLockoutGlobal.keys()...); len(k) != 0 {
		t.Fatalf("WEB-02: %d oversized login names left %d lockout keys", n, len(k))
	}

	body := `{"username":"` + strings.Repeat("b", maxLoginNameBytes) + `","password":"x"}`
	if w := limitPost(Login, "/api/login", body, "2001:db8:ffff:ffff:ffff:ffff:ffff:ffff"); w.Code != http.StatusUnauthorized {
		t.Fatalf("bounded name: %d %s", w.Code, w.Body.String())
	}
	for _, rl := range []*rateLimiter{loginLimiter, loginLockout, loginLockoutGlobal} {
		ks := rl.keys()
		if len(ks) == 0 {
			t.Fatal("a failed login of a bounded name recorded nothing")
		}
		for _, k := range ks {
			if len(k) > 40 {
				t.Fatalf("WEB-02: stored key of %d bytes: %.60q", len(k), k)
			}
		}
	}
}

// WEB-02: a table full of live keys refuses a new key (429 "too many new
// visitors") and keeps serving the keys it tracks; expired keys make room.
func TestFullLimiterTableFailsClosed(t *testing.T) {
	rl := newRateLimiter()
	for i := 0; i < maxLimiterKeys; i++ {
		if !rl.allow(fmt.Sprint(i), 5, time.Minute) {
			t.Fatalf("key %d refused while filling", i)
		}
	}
	if v := rl.take([]string{"new"}, []int{5}, time.Minute); v != limitFull {
		t.Fatalf("new key at the cap: verdict %d, want limitFull", v)
	}
	if !rl.allow("7", 5, time.Minute) {
		t.Fatal("a tracked key was refused at the cap")
	}
	if v := rl.lockout("new", maxFailedLogins); v != limitFull {
		t.Fatalf("lockout of an untracked key at the cap: verdict %d, want limitFull", v)
	}
	w := httptest.NewRecorder()
	if !refuseLimited(w, limitFull, "x") || w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), tooManyNewVisitors) {
		t.Fatalf("full-table answer: %d %s", w.Code, w.Body.String())
	}

	rl.mu.Lock()
	rl.entries["0"].start = time.Now().Add(-2 * time.Minute)
	rl.mu.Unlock()
	if !rl.allow("new", 5, time.Minute) {
		t.Fatal("an expired key did not make room for a new one")
	}
}

// WEB-02: the counter is a sliding window, so the previous window still
// counts after its edge (no 2x burst).
func TestSlidingWindowHasNoEdgeBurst(t *testing.T) {
	rl := newRateLimiter()
	for i := 0; i < 10; i++ {
		rl.allow("k", 10, time.Minute)
	}
	rl.mu.Lock()
	rl.entries["k"].start = time.Now().Add(-61 * time.Second)
	rl.mu.Unlock()
	passed := 0
	for i := 0; i < 10; i++ {
		if rl.allow("k", 10, time.Minute) {
			passed++
		}
	}
	if passed > 1 {
		t.Fatalf("%d requests passed one second after the edge of a full window, want at most 1", passed)
	}
	rl.mu.Lock()
	rl.entries["k"].start = time.Now().Add(-2 * time.Minute)
	rl.mu.Unlock()
	if !rl.allow("k", 10, time.Minute) {
		t.Fatal("a key idle for two windows is still limited")
	}
}

// WEB-02: every limiter of the package is swept.
func TestEveryLimiterIsSwept(t *testing.T) {
	limitersMu.Lock()
	registered := map[*rateLimiter]bool{}
	for _, rl := range allLimiters {
		registered[rl] = true
	}
	limitersMu.Unlock()
	for name, rl := range map[string]*rateLimiter{
		"registerLimiter": registerLimiter, "loginLimiter": loginLimiter, "loginLockout": loginLockout,
		"loginLockoutGlobal": loginLockoutGlobal, "financialLimiter": financialLimiter, "welcomeLimiter": welcomeLimiter,
		"publicReadLimiter": publicReadLimiter, "changePasswordLimiter": changePasswordLimiter,
		"dexViewLimiter": dexViewLimiter, "accountViewLimiter": accountViewLimiter,
		"verificationMailLimiter": verificationMailLimiter, "welcomeReconcileLimiter": welcomeReconcileLimiter,
	} {
		if !registered[rl] {
			t.Errorf("%s is not swept", name)
		}
	}
}

// WEB-02: an IPv6 source is charged on its /64 at the limit and its /48 at
// four times the limit.
func TestAllowSourceChargesSlash64AndSlash48(t *testing.T) {
	rl := newRateLimiter()
	for i := 0; i < 2; i++ {
		if rl.allowSource("2001:db8:0:1::5", 2, time.Minute) != limitOK {
			t.Fatalf("request %d refused", i)
		}
	}
	if rl.allowSource("2001:db8:0:1::99", 2, time.Minute) != limitOver {
		t.Fatal("a third request from the same /64 passed")
	}
	for s := 2; s <= 4; s++ {
		for i := 0; i < 2; i++ {
			if rl.allowSource(fmt.Sprintf("2001:db8:0:%x::1", s), 2, time.Minute) != limitOK {
				t.Fatalf("/64 %d request %d refused", s, i)
			}
		}
	}
	if rl.allowSource("2001:db8:0:5::1", 2, time.Minute) != limitOver {
		t.Fatal("a fresh /64 passed although its /48 used 4x the limit")
	}
}

// WEB-03 (adopted from TestResearchWeb03_ForwardedForSecondLineIsIgnored): a
// proxy that adds its own X-Forwarded-For line is read, not the client's.
func TestForwardedForEveryLineIsRead(t *testing.T) {
	t.Setenv("TRUST_PROXY", "true")
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Add("X-Forwarded-For", "192.0.2.66")   // sent by the client
	r.Header.Add("X-Forwarded-For", "198.51.100.7") // added by the proxy
	if got := getClientIP(r); got != "198.51.100.7" {
		t.Fatalf("WEB-03: rate limits key on the client-chosen %q instead of the proxy-appended address", got)
	}
}
