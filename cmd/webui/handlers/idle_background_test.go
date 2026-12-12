package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The page's timers read the account, key info and DEX view every few
// seconds. Those reads must not count as use: an open tab nobody touches
// still locks after sessionIdleTimeout.

func idleFor(d time.Duration) time.Time {
	at := time.Now().Add(-d)
	sessionMu.Lock()
	sessionLastSeen = at
	sessionMu.Unlock()
	return at
}

func lastSeen() time.Time {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	return sessionLastSeen
}

func authedRequest(method, path string, cookies []*http.Cookie, background bool) *http.Request {
	r := httptest.NewRequest(method, path, nil)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	if background {
		r.Header.Set("X-QWID-Background", "1")
	}
	return r
}

func TestBackgroundPollingDoesNotKeepSessionUnlocked(t *testing.T) {
	resetWalletState(t)
	a := newTestWallet(t, 1)
	s := startRPCStub(t)
	close(s.release)
	testInstallWallet(a)
	cookies := sessionCookies()
	ok := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }

	// Accepted while the session lives, but no renewal: the account poll and
	// the DEX view's refresh (an open route that checks the session itself).
	at := idleFor(sessionIdleTimeout - time.Minute)
	rec := httptest.NewRecorder()
	RequireAuth(ok)(rec, authedRequest("GET", "/api/account", cookies, true))
	if rec.Code != http.StatusOK {
		t.Fatalf("background poll of a live session: got %d, want 200", rec.Code)
	}
	GetDexInfo(httptest.NewRecorder(), authedRequest("GET", "/api/dex/info?token="+a.MainAddress.GetHex(), cookies, true))
	if !lastSeen().Equal(at) {
		t.Fatal("a background poll renewed the session's idle clock")
	}

	// Past the timeout the poll is refused and the wallet is wiped.
	idleFor(sessionIdleTimeout + time.Second)
	rec = httptest.NewRecorder()
	RequireAuth(ok)(rec, authedRequest("GET", "/api/account", cookies, true))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("background poll after the idle timeout: got %d, want 401", rec.Code)
	}
	deadline := time.Now().Add(3 * time.Second)
	for testCurrentWallet() == a && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if testCurrentWallet() == a || testKeysPresent(a) {
		t.Fatal("the idled-out wallet is still published or holds its keys")
	}

	// The next signing request is refused and reaches no node.
	before, _ := s.snapshot()
	rec = httptest.NewRecorder()
	RequireAuth(CancelTransaction)(rec, cancelRequest(cookies))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("signing request after the idle timeout: got %d, want 401", rec.Code)
	}
	if after, _ := s.snapshot(); len(after) != len(before) {
		t.Fatal("a signing request after the idle timeout reached the node")
	}
}

// A user's request renews the session as before, and so do the Recovery
// tab's polls of a waiting bind or reveal: the session holds the wallet that
// signs them, and an idle-out would stop the recovery.
func TestUserRequestsAndRecoveryPollsRenewSession(t *testing.T) {
	resetWalletState(t)
	testInstallWallet(newTestWallet(t, 1))
	cookies := sessionCookies()
	ok := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }
	for _, path := range []string{"/api/account", "/api/recovery/bind?poll=1", "/api/recovery/reveal?hash=ab"} {
		at := idleFor(sessionIdleTimeout - time.Minute)
		rec := httptest.NewRecorder()
		RequireAuth(ok)(rec, authedRequest("POST", path, cookies, false))
		if rec.Code != http.StatusOK || !lastSeen().After(at) {
			t.Fatalf("%s: status %d, the idle clock was not renewed", path, rec.Code)
		}
	}
}
