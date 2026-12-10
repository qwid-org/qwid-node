package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/qwid-org/qwid-node/internal/clientip"
)

// S7-02: /api/stats and /api/details are public and each request costs the
// node RPC calls (an account lookup is 41 DETS calls), so they are limited per
// client address.
const publicReadPerMinute = 60

var publicReadLimiter = newRateLimiter()

func PublicReadRateLimit(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if refuseLimited(w, publicReadLimiter.allowSource(getClientIP(r), publicReadPerMinute, time.Minute), "Too many requests. Please slow down.") {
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

var changePasswordLimiter = newRateLimiter()

// S7-04: a lockout keyed by username alone let anyone keep a chosen account
// locked. Failures now lock out the (account, source) pair; a much higher
// per-account ceiling still stops guessing spread over many addresses.
const maxFailedLoginsGlobal = 50

var loginLockoutGlobal = newRateLimiter()

// maxLoginNameBytes bounds a login name (WEB-02), as normalizeEmail bounds
// an address.
const maxLoginNameBytes = 254

// lockoutKey is the (account, source) pair - the account's key and the
// source's narrowest key (its /64 for IPv6) - hashed to 34 bytes (WEB-02).
func lockoutKey(username, ip string) string {
	return "l:" + accountKey(username + "|" + clientip.Keys(ip)[0])[2:]
}

func loginLockedOut(username, ip string) limitVerdict {
	if v := loginLockout.lockout(lockoutKey(username, ip), maxFailedLogins); v != limitOK {
		return v
	}
	return loginLockoutGlobal.lockout(accountKey(username), maxFailedLoginsGlobal)
}

func recordLoginFailure(username, ip string) {
	loginLockout.recordFailure(lockoutKey(username, ip))
	loginLockoutGlobal.recordFailure(accountKey(username))
}

func clearLoginFailures(username, ip string) {
	loginLockout.clearFailures(lockoutKey(username, ip))
	loginLockoutGlobal.clearFailures(accountKey(username))
}

// Audit 2026-12-05 WEB-05: every /api/dex/info call makes the node run a
// contract view (GTBL) on a contract the caller names. A session gets
// dexViewsPerMinute of them a minute. The key is the session's account: one
// session per account (a login ends the old one, WH-H8), and logging in again
// does not reset the count. allow() counts under its lock before the handler
// runs, so parallel requests cannot pass the limit; entries older than an hour
// are purged with the other limiters'.
const dexViewsPerMinute = 30

var dexViewLimiter = newRateLimiter()

func DexViewRateLimit(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if refuseLimited(w, sessionOrSourceTake(r, dexViewLimiter, dexViewsPerMinute), "Too many requests. Please slow down.") {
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

var accountViewLimiter = newRateLimiter()

func AccountViewRateLimit(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if refuseLimited(w, sessionOrSourceTake(r, accountViewLimiter, accountViewsPerMinute), "Too many requests. Please slow down.") {
			return
		}
		next(w, r)
	}
}

// sessionOrSourceTake charges a view to the session's account, or, without a
// session, to the request's source keys.
func sessionOrSourceTake(r *http.Request, rl *rateLimiter, perMinute int) limitVerdict {
	if sess := GetSession(r.Context()); sess != nil {
		return rl.take([]string{accountKey(sess.Username)}, []int{perMinute}, time.Minute)
	}
	return rl.allowSource(getClientIP(r), perMinute, time.Minute)
}
