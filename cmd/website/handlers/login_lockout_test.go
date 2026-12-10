package handlers

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// WEB-01 / WEB-04: the account-wide failure ceiling and the KDF slots no
// longer let strangers shut an account's owner out.

const (
	lockOwner   = "owner@example.com"
	lockOwnerPw = "correct horse battery"
)

// newLockoutEnv registers lockOwner and returns the trusted-device cookie of
// one earlier login, with every login limiter fresh.
func newLockoutEnv(t *testing.T) *http.Cookie {
	t.Helper()
	newRotationEnv(t)
	saved := deviceLockout
	t.Cleanup(func() { deviceLockout = saved })
	deviceLockout = newRateLimiter()
	m3Register(t, lockOwner, lockOwnerPw)
	w := loginAt(lockOwner, lockOwnerPw, "198.51.100.77", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("setup login: %d %s", w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == deviceCookieName {
			if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.MaxAge != int(deviceCookieMaxAge.Seconds()) {
				t.Fatalf("device cookie attributes: %+v", c)
			}
			// Fresh limiters again: the setup login must not count.
			loginLimiter, loginLockout, loginLockoutGlobal = newRateLimiter(), newRateLimiter(), newRateLimiter()
			return c
		}
	}
	t.Fatal("a successful login set no device cookie")
	return nil
}

func loginAt(email, password, ip string, device *http.Cookie) *httptest.ResponseRecorder {
	return loginAtCtx(context.Background(), email, password, ip, device)
}

func loginAtCtx(ctx context.Context, email, password, ip string, device *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/login",
		strings.NewReader(`{"email":"`+email+`","password":"`+password+`"}`)).WithContext(ctx)
	r.RemoteAddr = net.JoinHostPort(ip, "40000")
	if device != nil {
		r.AddCookie(device)
	}
	w := httptest.NewRecorder()
	Login(w, r)
	return w
}

// WEB-01 (adopted from TestResearchWeb01_AnyAccountCanBeLockedOutByItsEmail):
// fifty wrong passwords from ten addresses fill the account-wide ceiling; the
// owner on a browser that logged in before still gets in. Without the cookie
// the owner is refused - the documented residual.
func TestTrustedOwnerOutlastsAccountLockout(t *testing.T) {
	device := newLockoutEnv(t)
	for i := 1; i <= maxFailedLoginsGlobal/maxFailedLogins; i++ {
		for j := 0; j < maxFailedLogins; j++ {
			if w := loginAt(lockOwner, "wrong guess", fmt.Sprintf("203.0.113.%d", i), nil); w.Code != http.StatusUnauthorized {
				t.Fatalf("attacker login: %d %s", w.Code, w.Body.String())
			}
		}
	}
	w := loginAt(lockOwner, lockOwnerPw, "198.51.100.78", device)
	if w.Code != http.StatusOK {
		t.Fatalf("WEB-01: the owner's trusted browser is refused with the correct password: %d %s", w.Code, w.Body.String())
	}
	// Residual: an untrusted browser of the owner waits out the ceiling.
	if w := loginAt(lockOwner, lockOwnerPw, "198.51.100.79", nil); w.Code != http.StatusTooManyRequests {
		t.Fatalf("untrusted owner under the ceiling: %d %s", w.Code, w.Body.String())
	}
	// A trusted browser has its own lockout: five failures shut it.
	for j := 0; j < maxFailedLogins; j++ {
		loginAt(lockOwner, "wrong guess", "198.51.100.80", device)
	}
	if w := loginAt(lockOwner, lockOwnerPw, "198.51.100.80", device); w.Code != http.StatusTooManyRequests {
		t.Fatalf("trusted browser after %d failures: %d", maxFailedLogins, w.Code)
	}
	// A cookie for another account, or a forged one, is not trusted.
	if _, ok := trustedDevice(requestWith(device), "other@example.com"); ok {
		t.Fatal("a device cookie is trusted for another account")
	}
	forged := *device
	forged.Value = forged.Value[:len(forged.Value)-2] + "AA"
	if _, ok := trustedDevice(requestWith(&forged), lockOwner); ok {
		t.Fatal("a forged device cookie is trusted")
	}
}

func requestWith(c *http.Cookie) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/login", nil)
	r.AddCookie(c)
	return r
}

// WEB-01: trustedDevice is the one gate for the account-wide ceiling, the
// per-source login limiter and the KDF reservation: each gate passes the
// trusted request and refuses the untrusted one.
func TestTrustedDeviceGates(t *testing.T) {
	device := newLockoutEnv(t)
	const ip = "203.0.113.50"
	gates := []struct {
		name    string
		setup   func() func()
		refusal int
	}{
		{"account-wide ceiling", func() func() {
			for i := 0; i < maxFailedLoginsGlobal; i++ {
				loginLockoutGlobal.recordFailure(accountKey(lockOwner))
			}
			return func() { loginLockoutGlobal = newRateLimiter() }
		}, http.StatusTooManyRequests},
		{"per-source login limiter", func() func() {
			for loginLimiter.allowSource(ip, 10, 10*time.Minute) == limitOK {
			}
			return func() { loginLimiter = newRateLimiter() }
		}, http.StatusTooManyRequests},
		{"KDF reservation", func() func() {
			var held []func()
			for i := 0; i < maxConcurrentKDF-1; i++ {
				held = append(held, acquireKDF(context.Background(), false))
			}
			return func() {
				for _, r := range held {
					r()
				}
			}
		}, http.StatusServiceUnavailable},
	}
	for _, g := range gates {
		undo := g.setup()
		trusted := loginAt(lockOwner, "wrong guess", ip, device).Code
		untrusted := loginAt(lockOwner, "wrong guess", ip, nil).Code
		undo()
		loginLockout, deviceLockout = newRateLimiter(), newRateLimiter()
		if trusted != http.StatusUnauthorized || untrusted != g.refusal {
			t.Errorf("%s: trusted %d (want 401, the gate passed), untrusted %d (want %d)", g.name, trusted, untrusted, g.refusal)
		}
	}
}

// WEB-04 (adopted from TestResearchWeb04_FailedLoginsFromOneSlash64ShutLoginForEveryone):
// 300 failed logins from distinct addresses of one IPv6 /64 are refused at
// its limit within the general KDF wait, and the owner's trusted browser is
// served at once.
func TestSlash64FloodDoesNotHoldTheOwner(t *testing.T) {
	device := newLockoutEnv(t)
	const flood = 300
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	var passed, slow atomic.Int32
	for i := 0; i < flood; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s := time.Now()
			w := loginAtCtx(ctx, fmt.Sprintf("nobody%d@example.com", i), "wrong guess", fmt.Sprintf("2001:db8:0:1::%x", i+1), nil)
			if time.Since(s) > generalKDFWait+500*time.Millisecond {
				slow.Add(1)
			}
			switch w.Code {
			case http.StatusTooManyRequests, http.StatusServiceUnavailable:
			default:
				passed.Add(1)
			}
		}(i)
	}
	time.Sleep(300 * time.Millisecond)
	start := time.Now()
	w := loginAt(lockOwner, lockOwnerPw, "198.51.100.77", device)
	waited := time.Since(start)
	wg.Wait()
	if w.Code != http.StatusOK || waited > time.Second {
		t.Fatalf("WEB-04: the owner's trusted login under a /64 flood: %d after %v", w.Code, waited.Round(time.Millisecond))
	}
	if passed.Load() > 10 || slow.Load() > 0 {
		t.Fatalf("WEB-04: %d of %d flood logins from one /64 got past its limit (10), %d waited past %v",
			passed.Load(), flood, slow.Load(), generalKDFWait)
	}
}

// WEB-2 (final review, adopted from the rev-web probe): a device cookie belongs to the account generation it was issued
// for: a squatter's cookies are void for the owner's account registered
// after the release, and do not reach past its account-wide ceiling.
func TestSquatterCookieVoidedByRelease(t *testing.T) {
	newRotationEnv(t)
	saved := deviceLockout
	t.Cleanup(func() { deviceLockout = saved })
	deviceLockout = newRateLimiter()
	const addr = "vic@example.com"
	m3Register(t, addr, "squatter-pw1")
	// The squatter's sign-up is older than the owner's registration.
	ageEntry(t, addr, time.Hour)
	w := loginAt(addr, "squatter-pw1", "198.51.100.90", nil)
	var squat *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == deviceCookieName {
			squat = c
		}
	}
	if squat == nil {
		t.Fatalf("squatter login set no device cookie: %d %s", w.Code, w.Body.String())
	}
	if _, ok := trustedDevice(requestWith(squat), addr); !ok {
		t.Fatal("a cookie is not trusted for the account it was issued for")
	}
	releaseByMailbox(t, addr)
	mustRegister(t, addr, "owner-pw-22")
	t.Cleanup(func() { Sessions.DeleteByUsername(addr) })
	if _, ok := trustedDevice(requestWith(squat), addr); ok {
		t.Fatal("WEB-2: the squatter's cookie is trusted for the owner's new account")
	}
	for i := 0; i < maxFailedLoginsGlobal; i++ {
		loginLockoutGlobal.recordFailure(accountKey(addr))
	}
	if code := loginAt(addr, "a guess 123", "198.51.100.92", squat).Code; code != http.StatusTooManyRequests {
		t.Fatalf("WEB-2: the squatter's guess under the owner's full ceiling: %d, want 429", code)
	}
}
