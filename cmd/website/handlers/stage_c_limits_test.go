package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// S7-02: the public, unauthenticated read endpoints are rate limited per IP.
func TestPublicReadRateLimit(t *testing.T) {
	publicReadLimiter = newRateLimiter()
	h := PublicReadRateLimit(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	call := func(ip string) int {
		r := httptest.NewRequest("GET", "/api/details?hash=1", nil)
		r.RemoteAddr = ip + ":1234"
		w := httptest.NewRecorder()
		h(w, r)
		return w.Code
	}
	for i := 0; i < publicReadPerMinute; i++ {
		if c := call("198.51.100.1"); c != http.StatusOK {
			t.Fatalf("request %d rejected with %d", i, c)
		}
	}
	if c := call("198.51.100.1"); c != http.StatusTooManyRequests {
		t.Fatalf("request over the limit got %d", c)
	}
	if c := call("198.51.100.2"); c != http.StatusOK {
		t.Fatal("another client must not be affected")
	}
}

// S7-03: no more than maxConcurrentKDF password hashings run at once.
// WEB-04: one slot is reserved - a general caller gives up after
// generalKDFWait while a reserved caller still gets it.
func TestKDFSlotsBoundConcurrency(t *testing.T) {
	var running, peak atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 3*maxConcurrentKDF; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release := acquireKDF(context.Background(), true)
			if release == nil {
				t.Error("slot not granted")
				return
			}
			defer release()
			n := running.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(20 * time.Millisecond)
			running.Add(-1)
		}()
	}
	wg.Wait()
	if peak.Load() > maxConcurrentKDF {
		t.Fatalf("%d KDFs ran concurrently, limit %d", peak.Load(), maxConcurrentKDF)
	}

	var held []func()
	for i := 0; i < maxConcurrentKDF-1; i++ {
		held = append(held, acquireKDF(context.Background(), false))
	}
	start := time.Now()
	if acquireKDF(context.Background(), false) != nil {
		t.Fatal("a general caller took the reserved slot")
	}
	if waited := time.Since(start); waited < generalKDFWait || waited > generalKDFWait+time.Second {
		t.Fatalf("a general caller waited %v, want about %v", waited, generalKDFWait)
	}
	reservedRelease := acquireKDF(context.Background(), true)
	if reservedRelease == nil {
		t.Fatal("a reserved caller did not get the reserved slot")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if acquireKDF(ctx, true) != nil {
		t.Fatal("a cancelled request must not wait for a slot")
	}
	reservedRelease()
	for _, r := range held {
		r()
	}
}

// S7-03: password-change attempts are limited per user.
func TestChangePasswordAttemptsAreLimited(t *testing.T) {
	changePasswordLimiter = newRateLimiter()
	for i := 0; i < maxPasswordChangeAttempts; i++ {
		if !changePasswordLimiter.allow("alice", maxPasswordChangeAttempts, passwordChangeWindow) {
			t.Fatalf("attempt %d refused", i)
		}
	}
	if changePasswordLimiter.allow("alice", maxPasswordChangeAttempts, passwordChangeWindow) {
		t.Fatal("unbounded password guessing through change-password")
	}
}

// S7-04: failures from one source lock that source out of the account, not
// everyone; a much higher per-account ceiling still stops distributed
// guessing.
func TestLoginLockoutIsPerSourceWithGlobalCeiling(t *testing.T) {
	loginLockout = newRateLimiter()
	loginLockoutGlobal = newRateLimiter()
	for i := 0; i < maxFailedLogins; i++ {
		recordLoginFailure("bob", "203.0.113.1")
	}
	if loginLockedOut("bob", "203.0.113.1") == limitOK {
		t.Fatal("the guessing source must be locked out")
	}
	if loginLockedOut("bob", "203.0.113.2") != limitOK {
		t.Fatal("the account owner from another address must still get in")
	}
	for i := 0; i < maxFailedLoginsGlobal; i++ {
		recordLoginFailure("bob", "203.0.113.9")
	}
	if loginLockedOut("bob", "203.0.113.3") == limitOK {
		t.Fatal("distributed guessing must hit the per-account ceiling")
	}
	clearLoginFailures("bob", "203.0.113.2")
}

// With TRUST_PROXY the client controls the first X-Forwarded-For entry; the
// proxy appends the address it saw.
func TestGetClientIPUsesProxyAppendedAddress(t *testing.T) {
	t.Setenv("TRUST_PROXY", "true")
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 198.51.100.7")
	if got := getClientIP(r); got != "198.51.100.7" {
		t.Fatalf("getClientIP = %q", got)
	}
}
