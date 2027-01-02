package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Addresses rotated inside one IPv6 /32 do not shut other visitors out of the
// explorer's API.
func TestOneRangeCannotFillTheAPILimiter(t *testing.T) {
	h := rateLimit(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	get := func(addr string) int {
		r := httptest.NewRequest("GET", "/api/stats", nil)
		r.RemoteAddr = addr + ":5"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for i := range 25_100 {
		get(fmt.Sprintf("[2001:db8:%x::1]", i))
	}
	if c := get("[2001:db8:ffff::1]"); c != http.StatusTooManyRequests {
		t.Fatalf("a new source of the full range: %d", c)
	}
	for _, addr := range []string{"198.51.100.10", "[2001:db9::1]", "[2001:db8:0::1]"} {
		if c := get(addr); c != http.StatusOK {
			t.Fatalf("%s: %d", addr, c)
		}
	}
}

// The share is counted right across expired windows, and the table that fails
// open has none.
func TestLimiterShareFollowsItsBuckets(t *testing.T) {
	rl := newAPILimiter(5)
	for range 3 {
		if !rl.allow("198.51.100.1") {
			t.Fatal("refused")
		}
		rl.buckets["198.51.100.1"].start = time.Now().Add(-2 * time.Minute)
	}
	if n := rl.ranges["198.51.0.0/16"]; n != 1 {
		t.Fatalf("one source is booked %d times", n)
	}
	rl.sweep()
	if len(rl.ranges) != 0 || len(rl.buckets) != 0 {
		t.Fatalf("after the sweep: %v", rl.ranges)
	}
	static := newRateLimiter(5, time.Minute)
	for i := range 2_000 {
		if !static.allow(fmt.Sprintf("198.51.%d.%d", i/256, i%256)) {
			t.Fatal("static files are refused to a new source")
		}
	}
}
