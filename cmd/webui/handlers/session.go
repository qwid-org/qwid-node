package handlers

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/wallet"
)

// WH-C3: the WebUI previously had no authentication on any endpoint. Because it
// holds an unlocked wallet in-process, any local page/process able to reach the
// port could send funds or read the mnemonic. A session token is minted when the
// wallet is unlocked (LoadWallet/CreateWallet) and required on state-changing and
// sensitive endpoints. The cookie is HttpOnly + SameSite=Strict so other origins
// and non-browser scripts cannot read or forge it.

const sessionCookieName = "qwid_webui_session"

var (
	sessionToken    string
	sessionLastSeen time.Time
	sessionMu       sync.RWMutex
	// sessionIdleTimeout ends an unlocked session nobody uses (S8-03).
	sessionIdleTimeout = 30 * time.Minute
	// sessionGen counts sessions, so a late idle check of an ended session
	// cannot retire the wallet of the one that replaced it. Under sessionMu.
	sessionGen uint64
	// idleTimer retires the session's wallet once it idles out, even when no
	// request arrives to notice (WH-M9). Under sessionMu.
	idleTimer *time.Timer
)

// AUD-H4 / WH-M9: the unlocked wallet is bound to its session.
//
// walletMu orders the wallet's use against its replacement and retirement:
//   - RequireAuth holds the READ lock for the whole authenticated handler and
//     checks the session token under it, so the wallet a request was authorised
//     for stays published, and unwiped, until the request finishes;
//   - LoadWallet/CreateWallet (publishWallet), Logout and idle expiry
//     (retireIdleSession) take the WRITE lock, and Wipe() the wallet they
//     replace or end. They are never wrapped in RequireAuth.
//
// A handler reads the wallet ONCE (currentWallet) and passes that pointer to
// every helper and to SignMessage; nothing under the read lock takes walletMu
// again (a recursive RLock deadlocks against a waiting writer).
//
// Lock order: walletMu, then sessionMu, then the wallet's own lock.
var (
	walletMu   sync.RWMutex
	mainWallet atomic.Pointer[wallet.Wallet]
)

// currentWallet is the published wallet, nil when no session holds one.
func currentWallet() *wallet.Wallet { return mainWallet.Load() }

// retireWalletLocked unpublishes and wipes the wallet. The caller holds
// walletMu for writing, so no handler is using it.
func retireWalletLocked() {
	clearRecoverySubmission()
	if old := mainWallet.Swap(nil); old != nil {
		old.Wipe()
	}
}

// publishWallet installs wl as the session's wallet and starts the session
// that may use it, wiping the wallet it replaces. It re-checks, under the
// write lock, that no other browser's live session is being displaced: the
// earlier check ran before the (slow) decryption. On refusal wl is wiped and
// false returned, the response already written.
func publishWallet(w http.ResponseWriter, r *http.Request, wl *wallet.Wallet) bool {
	walletMu.Lock()
	defer walletMu.Unlock()
	if sessionActive() && !isAuthed(r) {
		wl.Wipe()
		jsonError(w, "Another session has the wallet unlocked; log out there or wait for it to expire", http.StatusConflict)
		return false
	}
	if old := mainWallet.Swap(wl); old != nil && old != wl {
		clearRecoverySubmission()
		old.Wipe()
	}
	startSession(w)
	return true
}

// armIdleTimerLocked (re)schedules the idle check of session gen. The caller
// holds sessionMu.
func armIdleTimerLocked(gen uint64, d time.Duration) {
	if idleTimer != nil {
		idleTimer.Stop()
	}
	idleTimer = time.AfterFunc(d, func() { retireIdleSession(gen) })
}

// retireIdleSession ends session gen if it has idled out (or was already
// found expired) and wipes its wallet. It runs on its own goroutine (timer or
// lazy expiry), so waiting for the write lock while a long request holds the
// read lock delays it but cannot deadlock.
func retireIdleSession(gen uint64) {
	walletMu.Lock()
	defer walletMu.Unlock()
	sessionMu.Lock()
	if gen != sessionGen {
		sessionMu.Unlock() // a newer session owns the wallet now
		return
	}
	if sessionToken != "" {
		if idle := time.Since(sessionLastSeen); idle <= sessionIdleTimeout {
			armIdleTimerLocked(gen, sessionIdleTimeout-idle+time.Millisecond)
			sessionMu.Unlock()
			return
		}
		sessionToken = ""
	}
	if idleTimer != nil {
		idleTimer.Stop()
		idleTimer = nil
	}
	sessionMu.Unlock()
	retireWalletLocked()
}

func newSessionToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

// startSession mints a new session token, invalidating any previous one, and
// sets it as a cookie.
func startSession(w http.ResponseWriter) {
	token := newSessionToken()
	sessionMu.Lock()
	sessionToken = token
	sessionLastSeen = time.Now()
	sessionGen++
	armIdleTimerLocked(sessionGen, sessionIdleTimeout)
	sessionMu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

// isAuthed reports whether the request carries the current, unexpired session
// token, and refreshes its idle clock for a request the user made.
func isAuthed(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return false
	}
	sessionMu.Lock()
	defer sessionMu.Unlock()
	if !sessionLiveLocked() {
		return false
	}
	if subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(sessionToken)) != 1 {
		return false
	}
	// A read the page's timers make is not use, nor is the reveal poll: an open
	// tab nobody touches must still lock (RF-5). The recovery bind poll is not
	// marked and keeps the session, which holds the wallet that signs it.
	if r.Header.Get(backgroundHeader) == "" && (r.URL.Path != "/api/recovery/reveal" || r.URL.Query().Get("hash") == "") {
		sessionLastSeen = time.Now()
	}
	return true
}

// backgroundHeader marks a request the page's timers make (index.html api()).
// It only withholds the renewal: whoever sets it can at most lock the session
// sooner.
const backgroundHeader = "X-QWID-Background"

// sessionLiveLocked reports whether a session exists and has not idled out,
// ending it if it has. The caller holds sessionMu.
func sessionLiveLocked() bool {
	if sessionToken == "" {
		return false
	}
	if time.Since(sessionLastSeen) > sessionIdleTimeout {
		sessionToken = ""
		// The caller may hold walletMu for reading: retire the wallet on
		// another goroutine, once the lock is free (WH-M9).
		go retireIdleSession(sessionGen)
		return false
	}
	return true
}

// sessionActive reports whether some browser holds a live session.
func sessionActive() bool {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	return sessionLiveLocked()
}

// endSession revokes the session token. Callers that also end the wallet
// hold walletMu for writing and call retireWalletLocked.
func endSession() {
	sessionMu.Lock()
	sessionToken = ""
	if idleTimer != nil {
		idleTimer.Stop()
		idleTimer = nil
	}
	sessionMu.Unlock()
}

// Logout ends the current session (S8-03) and wipes its wallet (WH-M9), after
// any request that session has in flight finishes.
func Logout(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		jsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	walletMu.Lock()
	if isAuthed(r) {
		endSession()
		retireWalletLocked()
	}
	walletMu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	jsonResponse(w, map[string]string{"success": "true"})
}

// refuseIfAnotherSession stops a wallet load or creation from replacing the
// wallet of a live session held by another browser or process (S8-03).
func refuseIfAnotherSession(w http.ResponseWriter, r *http.Request) bool {
	if sessionActive() && !isAuthed(r) {
		jsonError(w, "Another session has the wallet unlocked; log out there or wait for it to expire", http.StatusConflict)
		return true
	}
	return false
}

// RequireAuth wraps a handler so it only runs for an authenticated session,
// holding walletMu for reading for the whole handler (AUD-H4): the session's
// wallet can be neither replaced nor wiped while the request uses it, and a
// token revoked before the lock was taken cannot start an operation.
func RequireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		walletMu.RLock()
		defer walletMu.RUnlock()
		if !isAuthed(r) || currentWallet() == nil {
			jsonError(w, "Authentication required: unlock the wallet first", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}
