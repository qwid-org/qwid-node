package handlers

import (
	"context"
	"net/http"
	"time"
)

// S7-02: /api/stats and /api/details are public and each request costs the
// node RPC calls (an account lookup is 41 DETS calls), so they are limited per
// client address.
const publicReadPerMinute = 60

var publicReadLimiter = &rateLimiter{entries: make(map[string][]time.Time)}

func PublicReadRateLimit(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !publicReadLimiter.allow(getClientIP(r), publicReadPerMinute, time.Minute) {
			JsonError(w, "Too many requests. Please slow down.", http.StatusTooManyRequests)
			return
		}
		next(w, r)
	}
}

// S7-03: registration, login and password change each run bcrypt and
// Argon2id (64 MiB). Per-IP limits do not bound the total, so parallel
// requests from many addresses could exhaust the process's memory. At most
// maxConcurrentKDF run at once; the rest wait, or give up with the request.
const (
	maxConcurrentKDF = 4
	kdfWaitLimit     = 15 * time.Second
)

var kdfSlots = make(chan struct{}, maxConcurrentKDF)

func acquireKDF(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, kdfWaitLimit)
	defer cancel()
	select {
	case kdfSlots <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func releaseKDF() { <-kdfSlots }

// S7-03: change-password verifies the current password, so it is a guessing
// oracle for whoever holds a session; limit it per user.
const (
	maxPasswordChangeAttempts = 5
	passwordChangeWindow      = 15 * time.Minute
)

var changePasswordLimiter = &rateLimiter{entries: make(map[string][]time.Time)}

// S7-04: a lockout keyed by username alone let anyone keep a chosen account
// locked. Failures now lock out the (account, source) pair; a much higher
// per-account ceiling still stops guessing spread over many addresses.
const maxFailedLoginsGlobal = 50

var loginLockoutGlobal = &rateLimiter{entries: make(map[string][]time.Time)}

func lockoutKey(username, ip string) string { return username + "\x00" + ip }

func loginLockedOut(username, ip string) bool {
	return loginLockout.lockedOutAfter(lockoutKey(username, ip), maxFailedLogins) ||
		loginLockoutGlobal.lockedOutAfter(username, maxFailedLoginsGlobal)
}

func recordLoginFailure(username, ip string) {
	loginLockout.recordFailure(lockoutKey(username, ip))
	loginLockoutGlobal.recordFailure(username)
}

func clearLoginFailures(username, ip string) {
	loginLockout.clearFailures(lockoutKey(username, ip))
	loginLockoutGlobal.clearFailures(username)
}

// Audit 2026-12-05 WEB-05: every /api/dex/info call makes the node run a
// contract view (GTBL) on a contract the caller names. A session gets
// dexViewsPerMinute of them a minute. The key is the session's account: one
// session per account (a login ends the old one, WH-H8), and logging in again
// does not reset the count. allow() counts under its lock before the handler
// runs, so parallel requests cannot pass the limit; entries older than an hour
// are purged with the other limiters'.
const dexViewsPerMinute = 30

var dexViewLimiter = &rateLimiter{entries: make(map[string][]time.Time)}

func DexViewRateLimit(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := "ip\x00" + getClientIP(r)
		if sess := GetSession(r.Context()); sess != nil {
			key = "user\x00" + sess.Username
		}
		if !dexViewLimiter.allow(key, dexViewsPerMinute, time.Minute) {
			JsonError(w, "Too many requests. Please slow down.", http.StatusTooManyRequests)
			return
		}
		next(w, r)
	}
}

// Task 10 fix round 1: /api/account makes four node requests (DETS, ACCS and
// the cached STAT and VALS). A session gets accountViewsPerMinute a minute,
// keyed like DexViewRateLimit. The page asks for it when the dashboard opens
// and after a send or a stake - never on a timer - so normal use stays far
// below the limit.
const accountViewsPerMinute = 60

var accountViewLimiter = &rateLimiter{entries: make(map[string][]time.Time)}

func AccountViewRateLimit(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := "ip\x00" + getClientIP(r)
		if sess := GetSession(r.Context()); sess != nil {
			key = "user\x00" + sess.Username
		}
		if !accountViewLimiter.allow(key, accountViewsPerMinute, time.Minute) {
			JsonError(w, "Too many requests. Please slow down.", http.StatusTooManyRequests)
			return
		}
		next(w, r)
	}
}
