package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func apiCodeFrom(h http.Handler, addr string) int {
	r := httptest.NewRequest(http.MethodGet, "/api/stats", nil)
	r.RemoteAddr = addr
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

// Audit 2026-12-19 round 4 (H-M1): the read API was limited per whole
// address, so one host rotating addresses inside its IPv6 /64 was never
// throttled, each request costing up to ~50 node calls. It is limited per
// /64 now (and per /48 at four times that), as the contact form already was.
func TestAPILimitCountsAnIPv6Slash64AsOneSource(t *testing.T) {
	t.Setenv("RATE_LIMIT_API", "20")
	h := rateLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	served := 0
	for i := range 60 {
		if apiCodeFrom(h, fmt.Sprintf("[2001:db8:1:1::%x]:4000", i+1)) == http.StatusOK {
			served++
		}
	}
	if served != 20 {
		t.Fatalf("60 requests from 60 addresses of one /64 with a limit of 20: %d served, want 20", served)
	}
	// Another /64 of the same /48 has its own allowance, up to the /48's 80.
	if code := apiCodeFrom(h, "[2001:db8:1:2::1]:4000"); code != http.StatusOK {
		t.Fatalf("a first request from another /64: %d, want 200", code)
	}
	// An IPv4 address is one source, as before.
	for range 20 {
		apiCodeFrom(h, "198.51.100.7:4000")
	}
	if code := apiCodeFrom(h, "198.51.100.7:4000"); code != http.StatusTooManyRequests {
		t.Fatalf("the 21st request of an IPv4 address: %d, want 429", code)
	}
	if code := apiCodeFrom(h, "198.51.100.8:4000"); code != http.StatusOK {
		t.Fatalf("another IPv4 address: %d, want 200", code)
	}
}

// A full table used to serve every new address of the API unthrottled.
func TestAPILimiterRefusesNewSourcesWhenItsTableIsFull(t *testing.T) {
	api := newAPILimiter(5)
	for i := range maxTrackedClients {
		api.buckets[fmt.Sprintf("filler-%d", i)] = &bucket{count: 1, start: time.Now()}
	}
	if api.allowKeys([]string{"new-source"}, []int{5}) {
		t.Fatal("a new source was served by the API limiter with its table full of live windows")
	}
	if !api.allowKeys([]string{"filler-1"}, []int{5}) {
		t.Fatal("a tracked source under its limit was refused")
	}
}

// A source is up to 2 MiB: it has a smaller allowance, apart from the API's.
func TestSourceHasALimitOfItsOwn(t *testing.T) {
	h := rateLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	served := 0
	for range defaultSourceLimit + 5 {
		r := httptest.NewRequest("GET", "/api/source?address=x", nil)
		r.RemoteAddr = "198.51.100.9:4000"
		w := httptest.NewRecorder()
		if h.ServeHTTP(w, r); w.Code == http.StatusOK {
			served++
		}
	}
	if served != defaultSourceLimit {
		t.Errorf("%d served, want %d", served, defaultSourceLimit)
	}
	if code := apiCodeFrom(h, "198.51.100.9:4000"); code != http.StatusOK {
		t.Errorf("the API after it: %d, want 200", code)
	}
}
