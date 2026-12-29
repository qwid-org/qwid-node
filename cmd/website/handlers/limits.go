package handlers

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/internal/clientip"
	"github.com/qwid-org/qwid-node/wallet"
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
// maxConcurrentKDF run at once. WEB-04: one of the slots is reserved for
// sessions (ChangePassword) and trusted-device logins (WEB-01), which may wait
// kdfWaitLimit for a slot; every other caller waits at most generalKDFWait
// and then gets 503, so a flood of strangers cannot queue ahead of an owner.
const (
	maxConcurrentKDF = 4
	kdfWaitLimit     = 15 * time.Second
	generalKDFWait   = 2 * time.Second
)

var (
	kdfGeneral  = make(chan struct{}, maxConcurrentKDF-1)
	kdfReserved = make(chan struct{}, 1)
)

// acquireKDF takes a KDF slot - a general one, or for a reserved caller
// either kind - and returns its release, or nil when none was free in time.
func acquireKDF(ctx context.Context, reserved bool) func() {
	if ctx.Err() != nil {
		return nil
	}
	wait, res := generalKDFWait, chan struct{}(nil) // a nil channel never sends
	if reserved {
		wait, res = kdfWaitLimit, kdfReserved
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case kdfGeneral <- struct{}{}:
		return func() { <-kdfGeneral }
	case res <- struct{}{}:
		return func() { <-kdfReserved }
	case <-ctx.Done():
	case <-t.C:
	}
	return nil
}

// maxQueuedUntrustedLogins is how many logins without a trusted-device cookie
// may wait for or hold one account's credential lock at a time (audit
// 2026-12-19 round 4, C-1).
const maxQueuedUntrustedLogins = 2

var (
	untrustedQueueMu sync.Mutex
	untrustedQueue   = map[string]int{}
)

// enterUntrustedLogin takes one of account's places for a login without a
// trusted-device cookie and returns its release, or nil when they are taken.
// Such logins are charged to their sources only, so any number of sources
// could queue on one account's credential lock, each holding it for a
// password hash or for the whole wait for a KDF slot, with the owner's
// trusted login behind them all. A refused login judged no password: it is
// answered busy and counts as no failure.
func enterUntrustedLogin(account string) func() {
	untrustedQueueMu.Lock()
	defer untrustedQueueMu.Unlock()
	if untrustedQueue[account] >= maxQueuedUntrustedLogins {
		return nil
	}
	untrustedQueue[account]++
	return func() {
		untrustedQueueMu.Lock()
		defer untrustedQueueMu.Unlock()
		if untrustedQueue[account]--; untrustedQueue[account] <= 0 {
			delete(untrustedQueue, account)
		}
	}
}

// maxLoginChecks is the most bcrypt comparisons one login can run: the
// address's own entry and its released ones, each with a pending hash.
const maxLoginChecks = 2 * (1 + maxReleasedPerAddress)

// failedLoginPad is how long a login that ran checks comparisons in spent
// waits before it is refused: the time of the comparisons it did not run. A
// refusal used to take one comparison for an ordinary or an unknown account,
// two during a password change and one more for each released entry, so its
// time told a stranger the account's state. Waiting costs no CPU, and the
// pace is this login's own, so it holds under load.
func failedLoginPad(checks int, spent time.Duration) time.Duration {
	if checks <= 0 || checks >= maxLoginChecks {
		return 0
	}
	return spent / time.Duration(checks) * time.Duration(maxLoginChecks-checks)
}

// waitFailedLogin is realWaitFailedLogin; a variable for tests.
var waitFailedLogin = realWaitFailedLogin

// realWaitFailedLogin waits d, or until the client is gone.
func realWaitFailedLogin(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}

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

// WEB-06: one /api/history request makes up to ~102 node calls (ACCT, 50+50
// DETS, SHIS): historyPerMinute per account, historySiteWidePerMinute for the
// whole site.
const (
	historyPerMinute         = 3
	historySiteWidePerMinute = 300
)

var historyLimiter = newRateLimiter()

func HistoryRateLimit(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		keys, limits := []string{"site"}, []int{historySiteWidePerMinute}
		if sess := GetSession(r.Context()); sess != nil {
			keys, limits = append(keys, accountKey(sess.Username)), append(limits, historyPerMinute)
		}
		v := historyLimiter.take(keys, limits, time.Minute)
		if v != limitOK {
			w.Header().Set("Retry-After", "60")
		}
		if refuseLimited(w, v, "Too many history views. Try again in a minute.") {
			return
		}
		next(w, r)
	}
}

// accountEstablished (R2-WEB-03): an account whose address is confirmed, or
// one from before email registration (no address, never released). A sign-up
// costs nothing, so the node-costly read routes wait for the confirmation.
func accountEstablished(e *UserEntry) bool {
	return e != nil && (e.EmailVerified || (e.Email == "" && e.ReleasedEmail == ""))
}

// EstablishedAccount refuses the session of an account that is not
// established.
func EstablishedAccount(next http.HandlerFunc) http.HandlerFunc {
	return establishedOr("Confirm your email address first: this view opens once it is confirmed.", next)
}

// establishedOr is EstablishedAccount with its own refusal text.
func establishedOr(refusal string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess := GetSession(r.Context())
		if sess == nil || !accountEstablished(Users.GetEntry(sess.Username)) {
			JsonError(w, refusal, http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// NodeViewRoutes are the read routes that make the node work (WEB-06,
// R2-WEB-03), each behind a session, an established account and its limits.
func NodeViewRoutes() map[string]http.HandlerFunc {
	gated := func(h http.HandlerFunc) http.HandlerFunc {
		return CorsMiddleware(AuthMiddleware(EstablishedAccount(h)))
	}
	return map[string]http.HandlerFunc{
		"/api/history":    gated(AccountViewRateLimit(HistoryRateLimit(GetHistory))),
		"/api/pending":    gated(AccountViewRateLimit(GetPending)),
		"/api/dex/tokens": gated(AccountViewRateLimit(GetTokens)),
		"/api/dex/info":   gated(DexViewRateLimit(GetDexInfo)),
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

// WEB-01: a browser that logged in to an account before holds a trusted-device
// cookie for it. A login from it skips the per-source login limiter and the
// account-wide failure ceiling (which strangers can fill with wrong
// passwords) and may wait for the reserved KDF slot; it has its own lockout,
// maxFailedLogins per lockoutWindow per (account, cookie), and every attempt
// counts against maxTrustedAttempts per cookie, maxTrustedAttemptsPerAccount
// per account and maxTrustedAttemptsPerSource per source in that window. The
// cookie is base64url(issued u64 BE || first 16 bytes of
// HMAC-SHA256(deviceKey, "qwid-device-v3" || accountKey ||
// SHA-256(password hash) || CreatedAt || issued)); deviceKey is 32 random bytes in <basePath>/device_key, made at start - deleting the file
// revokes every cookie. CreatedAt is the account generation (final review
// WEB-2): a release or a new registration under the name voids every older
// cookie for it, and so does a password change (the hash). One cookie per browser: logging in to another account
// replaces it.
const (
	deviceCookieName   = "qwid_device"
	deviceCookieMaxAge = 180 * 24 * time.Hour
	deviceKeyFile      = "device_key"
)

var (
	deviceKey     []byte
	deviceLockout = newRateLimiter()
)

// loadDeviceKey reads <basePath>/device_key, or makes it (mode 0600).
func loadDeviceKey(basePath string) error {
	p := filepath.Join(basePath, deviceKeyFile)
	k, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		k = make([]byte, 32)
		if _, err := rand.Read(k); err != nil {
			return err
		}
		if err := written(writeFileAtomic(p, k, 0600)); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if len(k) != 32 {
		return fmt.Errorf("%s holds %d bytes, want 32: delete it to make a new one (every trusted-device cookie is revoked)", p, len(k))
	}
	deviceKey = k
	return nil
}

func deviceMAC(loginName string, e *UserEntry, issued uint64) []byte {
	m := hmac.New(sha256.New, deviceKey)
	m.Write([]byte("qwid-device-v3"))
	m.Write([]byte(accountKey(loginName)))
	pw := sha256.Sum256([]byte(e.PasswordHash))
	m.Write(pw[:])
	m.Write([]byte(e.CreatedAt))
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], issued)
	m.Write(b[:])
	return m.Sum(nil)[:16]
}

// setDeviceCookie marks this browser as trusted for loginName's account as the
// registry holds it now: its generation (CreatedAt) and its password. While a
// password change is not settled it marks none: trustedDevice takes none.
func setDeviceCookie(w http.ResponseWriter, loginName string) {
	e := Users.GetEntry(loginName)
	if deviceKey == nil || e == nil || e.PendingPasswordHash != "" {
		return
	}
	issued := uint64(time.Now().Unix())
	v := binary.BigEndian.AppendUint64(nil, issued)
	http.SetCookie(w, &http.Cookie{
		Name:     deviceCookieName,
		Value:    base64.RawURLEncoding.EncodeToString(append(v, deviceMAC(loginName, e, issued)...)),
		Path:     "/",
		HttpOnly: true,
		Secure:   os.Getenv("COOKIE_INSECURE") != "true",
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(deviceCookieMaxAge.Seconds()),
	})
}

// trustedDevice reports whether r carries a device cookie for loginName's
// current account generation and password issued within deviceCookieMaxAge, and the key of
// its own lockout. It is the
// one gate for the lockout, the login limiter and the KDF reservation.
// While a password change is not settled no browser is trusted: the entry still
// names the old password, whose cookies the change was to end (audit
// 2026-12-28 AUD-03). The next login settles it.
func trustedDevice(r *http.Request, loginName string) (string, bool) {
	c, err := r.Cookie(deviceCookieName)
	if err != nil || deviceKey == nil {
		return "", false
	}
	b, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || len(b) != 24 {
		return "", false
	}
	e := Users.GetEntry(loginName)
	if e == nil || e.PendingPasswordHash != "" {
		return "", false
	}
	issued := binary.BigEndian.Uint64(b[:8])
	age := time.Now().Unix() - int64(issued)
	if age < -60 || age > int64(deviceCookieMaxAge.Seconds()) || !hmac.Equal(b[8:], deviceMAC(loginName, e, issued)) {
		return "", false
	}
	return "d:" + accountKey(loginName + "|" + c.Value)[2:], true
}

// takeTrustedAttempt charges a trusted login from ip before credLock and the
// KDF (final review WEB-1), in one take: the cookie's failure count - counted
// as a failure in advance and cleared by a success, so a concurrent burst
// cannot run past the lockout -, the cookie's attempts, the account's trusted
// attempts and the source's (its /64 or IPv4 address, its /48 at four times
// that), successes included, so neither repeated logins nor many cookies of
// one account, nor the cookies of many accounts from one source, escape a
// bound.
const (
	maxTrustedAttempts           = 10
	maxTrustedAttemptsPerAccount = 20
	maxTrustedAttemptsPerSource  = 60
)

func takeTrustedAttempt(deviceLock, loginName, ip string) limitVerdict {
	keys := []string{deviceLock, "t" + deviceLock, "t" + accountKey(loginName)}
	limits := []int{maxFailedLogins, maxTrustedAttempts, maxTrustedAttemptsPerAccount}
	sk, sl := sourceLimits(ip, maxTrustedAttemptsPerSource)
	for i, k := range sk {
		keys, limits = append(keys, "ts:"+k), append(limits, sl[i])
	}
	return deviceLockout.take(keys, limits, lockoutWindow)
}

// maxPasswordBytes is bcrypt's input bound (WEB-10).
const maxPasswordBytes = 72

// websitePassword is the website's password rule: the shared minimum
// strength, and at most maxPasswordBytes (bcrypt refuses longer input, which
// used to fail a registration only after its KDF work - a timing oracle).
func websitePassword(p string) error {
	if err := wallet.ValidatePasswordStrength(p); err != nil {
		return err
	}
	if len(p) > maxPasswordBytes {
		return fmt.Errorf("password must be at most %d bytes", maxPasswordBytes)
	}
	return nil
}
