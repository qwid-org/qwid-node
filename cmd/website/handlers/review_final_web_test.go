package handlers

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Final review (2026-12-09-731543a) WEB-1, adopted from the rev-web probe.

// deviceCookieIssued is name's device cookie as issued at the unix time
// issued: distinct cookies of one account.
func deviceCookieIssued(name string, issued uint64) *http.Cookie {
	v := binary.BigEndian.AppendUint64(nil, issued)
	return &http.Cookie{Name: deviceCookieName,
		Value: base64.RawURLEncoding.EncodeToString(append(v, deviceMAC(name, Users.GetEntry(name).CreatedAt, issued)...))}
}

// WEB-1: every login carrying a trusted-device cookie is charged before
// credLock and the KDF - a success too - per cookie and per account, and the
// cookie's failure lockout is taken with the attempt, so a concurrent burst
// of wrong passwords cannot run past it.
func TestTrustedLoginAttemptsCharged(t *testing.T) {
	device := newLockoutEnv(t)
	const ip = "203.0.113.60"
	ok := 0
	for i := 0; i < maxTrustedAttempts+2; i++ {
		if loginAt(lockOwner, lockOwnerPw, ip, device).Code == http.StatusOK {
			ok++
		}
	}
	if ok > maxTrustedAttempts {
		t.Fatalf("WEB-1: %d successful logins with one trusted cookie (bound %d)", ok, maxTrustedAttempts)
	}

	// A concurrent burst of wrong passwords with a fresh cookie of its own.
	deviceLockout = newRateLimiter()
	burstCookie := deviceCookieIssued(lockOwner, uint64(time.Now().Unix()-5))
	const burst = 12
	codes := make([]int, burst)
	var wg sync.WaitGroup
	for i := 0; i < burst; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i] = loginAt(lockOwner, "wrong guess", ip, burstCookie).Code
		}(i)
	}
	wg.Wait()
	ran := 0
	for _, c := range codes {
		if c == http.StatusUnauthorized {
			ran++
		}
	}
	if ran > maxFailedLogins {
		t.Fatalf("WEB-1: %d of %d concurrent wrong passwords ran with one trusted cookie (lockout %d): %v",
			ran, burst, maxFailedLogins, codes)
	}

	// Many cookies of one account share one bound.
	deviceLockout = newRateLimiter()
	ran = 0
	now := uint64(time.Now().Unix())
	for i := 0; i < maxTrustedAttemptsPerAccount+5; i++ {
		if loginAt(lockOwner, "wrong guess", ip, deviceCookieIssued(lockOwner, now-uint64(i))).Code == http.StatusUnauthorized {
			ran++
		}
	}
	if ran > maxTrustedAttemptsPerAccount {
		t.Fatalf("WEB-1: %d trusted attempts ran on one account over many cookies (bound %d)", ran, maxTrustedAttemptsPerAccount)
	}

	// An attempt the server was too busy to judge is no failure.
	deviceLockout = newRateLimiter()
	var held []func()
	for i := 0; i < maxConcurrentKDF-1; i++ {
		held = append(held, acquireKDF(context.Background(), false))
	}
	held = append(held, acquireKDF(context.Background(), true))
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	code := loginAtCtx(ctx, lockOwner, "wrong guess", ip, device).Code
	cancel()
	for _, release := range held {
		release()
	}
	lock, _ := trustedDevice(requestWith(device), lockOwner)
	if n := deviceLockout.count(lock); code != http.StatusServiceUnavailable || n != 0 {
		t.Fatalf("WEB-1: a trusted login refused as busy: %d, %d failures counted", code, n)
	}
}

// WEB-1 follow-up: trusted attempts are charged per source too
// (clientip.Keys, as the untrusted limiter keys it), so the cookies of many
// accounts from one address stop at maxTrustedAttemptsPerSource; another
// address is not held.
func TestTrustedAttemptsBoundedPerSource(t *testing.T) {
	newLockoutEnv(t)
	// Cheap hashes: the bound is under test, not bcrypt.
	hash, err := bcrypt.GenerateFromPassword([]byte(lockOwnerPw), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	Users.mu.Lock()
	for i := 0; i < 4; i++ {
		n := fmt.Sprintf("src%d@example.com", i)
		Users.users[n] = &UserEntry{PasswordHash: string(hash), CreatedAt: "gen"}
		names = append(names, n)
	}
	Users.mu.Unlock()
	const ip = "203.0.113.61"
	now := uint64(time.Now().Unix())
	ran := 0
	for i := 0; i < maxTrustedAttemptsPerSource+10; i++ {
		n := names[i%len(names)] // under every per-account bound
		if loginAt(n, "wrong guess", ip, deviceCookieIssued(n, now-uint64(i))).Code == http.StatusUnauthorized {
			ran++
		}
	}
	if ran != maxTrustedAttemptsPerSource {
		t.Fatalf("WEB-1: %d trusted attempts of %d accounts ran from one source (bound %d)", ran, len(names), maxTrustedAttemptsPerSource)
	}
	if code := loginAt(names[0], "wrong guess", "198.51.100.61", deviceCookieIssued(names[0], now-100)).Code; code != http.StatusUnauthorized {
		t.Fatalf("WEB-1: a trusted attempt from another source: %d, want 401", code)
	}
}

// DELTA-1 (delta review, adopted from the rev-delta probe): a guess judged
// against an earlier candidate stays a failure when a later candidate (a
// released id) finds the request cancelled and answers 503 - trusted or not;
// only an attempt nothing judged is refunded. A success on a released id
// takes back its own advance failure and nothing of the owner's.
func TestJudgedGuessStaysAFailure(t *testing.T) {
	newLockoutEnv(t)
	const name = "probe@example.com"
	// Cost 12: the first candidate's bcrypt outlasts the 40 ms context.
	hash, err := bcrypt.GenerateFromPassword([]byte(lockOwnerPw), bcryptCost)
	if err != nil {
		t.Fatal(err)
	}
	Users.mu.Lock()
	Users.users[name] = &UserEntry{PasswordHash: string(hash), CreatedAt: "gen"}
	Users.users[name+"#1700000000"] = &UserEntry{PasswordHash: string(hash), CreatedAt: "old",
		ReleasedName: name, ReleasedEmail: name}
	Users.indexEmailsLocked()
	Users.mu.Unlock()
	cookie := deviceCookieIssued(name, uint64(time.Now().Unix()-5))
	lock, _ := trustedDevice(requestWith(cookie), name)
	const ip = "203.0.113.90"
	for _, c := range []struct {
		device  *http.Cookie
		counted func() int
	}{
		{cookie, func() int { return deviceLockout.count(lock) }},
		{nil, func() int { return loginLockout.count(lockoutKey(name, ip)) }},
	} {
		judged := 0
		for i := 0; i < 3; i++ {
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
			start := time.Now()
			code := loginAtCtx(ctx, name, "wrong guess", ip, c.device).Code
			if code == http.StatusServiceUnavailable && time.Since(start) > 120*time.Millisecond {
				judged++ // the first candidate's bcrypt ran before the 503
			}
			cancel()
		}
		if judged == 0 || c.counted() != judged {
			t.Fatalf("DELTA-1 (trusted %v): %d wrong guesses judged before a 503, %d failures counted",
				c.device != nil, judged, c.counted())
		}
	}
}

// DELTA-1: a trusted login that succeeds on a released id refunds its own
// advance failure and leaves the owner's failures as they were (AUD-M5).
func TestTrustedReleasedLoginRefundsItsAdvanceFailure(t *testing.T) {
	newLockoutEnv(t)
	const addr = "vic@example.com"
	m3Register(t, addr, "squatter-pw1")
	releaseByMailbox(t, addr)
	mustRegister(t, addr, "owner-pw-22")
	t.Cleanup(func() { Sessions.DeleteByUsername(addr) })
	w := loginAt(addr, "owner-pw-22", "198.51.100.40", nil)
	var owner *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == deviceCookieName {
			owner = c
		}
	}
	if owner == nil {
		t.Fatalf("owner login set no device cookie: %d %s", w.Code, w.Body.String())
	}
	lock, _ := trustedDevice(requestWith(owner), addr)
	deviceLockout.recordFailure(lock)
	deviceLockout.recordFailure(lock)
	w = loginAt(addr, "squatter-pw1", "198.51.100.40", owner)
	if w.Code != http.StatusOK {
		t.Fatalf("released login with a trusted cookie: %d %s", w.Code, w.Body.String())
	}
	var s struct{ Username string }
	_ = json.NewDecoder(w.Body).Decode(&s)
	t.Cleanup(func() { Sessions.DeleteByUsername(s.Username) })
	if s.Username == addr {
		t.Fatal("the login did not match the released id")
	}
	if n := deviceLockout.count(lock); n != 2 {
		t.Fatalf("DELTA-1: failures of the owner's cookie after a released-id success: %d, want 2", n)
	}
}
