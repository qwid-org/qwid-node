package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func contactPost(h http.Handler, remote, origin string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "http://explorer.example.test/api/contact",
		strings.NewReader(`{"name":"a","email":"a@example.com","message":"m"}`))
	r.RemoteAddr = remote
	r.Header.Set("Content-Type", "application/json")
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// WEB-08 (adopted from TestResearchWeb08_ContactBudgetIsPerSlash128,
// inverted): the contact budget holds per IPv6 /64, not per address.
func TestResearchWeb08_ContactBudgetIsPerSlash128(t *testing.T) {
	reached := 0
	h := rateLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached++
		w.WriteHeader(http.StatusOK)
	}))
	for i := 0; i < defaultContactLimit+1; i++ {
		if w := contactPost(h, "[2001:db8:0:2::1]:40000", ""); i == defaultContactLimit && w.Code != http.StatusTooManyRequests {
			t.Fatalf("control: POST %d from one address: %d", i+1, w.Code)
		}
	}
	reached = 0
	for i := 0; i < 1000; i++ {
		for j := 0; j < defaultContactLimit; j++ {
			contactPost(h, fmt.Sprintf("[2001:db8:0:3::%x]:40000", i+1), "")
		}
	}
	if reached > defaultContactLimit {
		t.Fatalf("WEB-08: one IPv6 /64 got %d contact POSTs (= mails) past a budget of %d per 10 minutes", reached, defaultContactLimit)
	}
	// The /48 holds four times the limit over its /64s.
	reached = 0
	for i := 0; i < 10; i++ {
		for j := 0; j < defaultContactLimit; j++ {
			contactPost(h, fmt.Sprintf("[2001:db8:1:%x::1]:40000", i+1), "")
		}
	}
	if reached != 4*defaultContactLimit {
		t.Fatalf("WEB-08: one /48 got %d contact POSTs, want %d", reached, 4*defaultContactLimit)
	}
}

// WEB-08: at most contactSiteLimit accepted mails an hour from all sources
// together; the refusal names support@.
func TestContactSiteCeiling(t *testing.T) {
	h := rateLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	for i := 0; i < contactSiteLimit; i++ {
		if w := contactPost(h, fmt.Sprintf("192.0.2.%d:40000", i+1), ""); w.Code != http.StatusOK {
			t.Fatalf("mail %d: %d", i+1, w.Code)
		}
	}
	w := contactPost(h, "198.51.100.1:40000", "")
	if w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), "support@") || w.Header().Get("Retry-After") == "" {
		t.Fatalf("WEB-08: mail %d of the hour: %d %s", contactSiteLimit+1, w.Code, w.Body.String())
	}
}

// WEB-08: the contact limiter fails closed when its table is full of live
// windows; the read limiters keep failing open.
func TestContactLimiterFailsClosedWhenFull(t *testing.T) {
	for _, closed := range []bool{true, false} {
		rl := newRateLimiter(defaultContactLimit, defaultContactWindow)
		rl.failClosed = closed
		now := time.Now()
		for i := 0; i < maxTrackedClients; i++ {
			rl.buckets[fmt.Sprint(i)] = &bucket{count: 1, start: now}
		}
		if got := rl.allowKeys([]string{"new"}, []int{defaultContactLimit}); got == closed {
			t.Fatalf("full table, failClosed %v: a new key allowed %v", closed, got)
		}
		if !rl.allowKeys([]string{"7"}, []int{defaultContactLimit}) {
			t.Fatalf("full table, failClosed %v: a tracked key under its limit refused", closed)
		}
	}
}

// WEB-08: /api/contact answers Access-Control-Allow-Origin only for an origin
// CORS_ALLOWED_ORIGINS lists, on its 429 too; the read API stays public.
func TestContactCORSOnlyForListedOrigins(t *testing.T) {
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://qwid.org")
	h := rateLimit(corsMiddleware(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	for i := 0; i <= defaultContactLimit; i++ {
		listed := contactPost(h, "192.0.2.7:40000", "https://qwid.org")
		other := contactPost(h, "192.0.2.8:40000", "https://evil.example")
		if got := listed.Header().Get("Access-Control-Allow-Origin"); got != "https://qwid.org" {
			t.Fatalf("listed origin, POST %d (%d): ACAO %q", i+1, listed.Code, got)
		}
		if got := other.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Fatalf("WEB-08: another origin, POST %d (%d): ACAO %q", i+1, other.Code, got)
		}
	}
	r := httptest.NewRequest("GET", "http://explorer.example.test/api/stats", nil)
	r.RemoteAddr = "192.0.2.9:40000"
	r.Header.Set("Origin", "https://evil.example")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("read API: ACAO %q, want *", got)
	}
}

// A POST the handler refuses unread is no mail: another site's page, run by
// many visitors, must not use up the site-wide mail budget.
func TestRefusedContactPostsLeaveTheMailBudget(t *testing.T) {
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://qwid.org")
	h := rateLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	for i := 0; i < 3*contactSiteLimit; i++ {
		contactPost(h, fmt.Sprintf("198.51.%d.%d:40000", i/200, i%200+1), "https://evil.example")
	}
	if w := contactPost(h, "192.0.2.77:40000", "https://qwid.org"); w.Code != http.StatusOK {
		t.Fatalf("a visitor of qwid.org got %d after refused posts of another site", w.Code)
	}
}
