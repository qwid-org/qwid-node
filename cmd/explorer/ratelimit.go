package main

import (
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/cmd/explorer/handlers"
	"github.com/qwid-org/qwid-node/internal/clientip"
)

// Per-IP request limiting for the public explorer.
//
// Every /api/* request turns into an RPC round-trip to the node, so an
// unthrottled public endpoint lets one client saturate the node itself rather
// than merely this process. Static assets are served from an embedded
// filesystem and cost almost nothing, so they get a much looser ceiling that
// exists only to bound bandwidth.
//
// The counters are fixed-window rather than the sliding window used by
// cmd/website/handlers/auth.go. That limiter records a timestamp per request,
// which is fine at five attempts per ten minutes but would store hundreds of
// timestamps per IP at the volumes a browsing UI generates — turning the
// defence into its own memory-exhaustion vector under exactly the flood it is
// meant to survive. A fixed window costs O(1) per client.

const (
	// The dashboard issues two API calls every ten seconds while it is open,
	// i.e. twelve per minute. This leaves an order of magnitude of headroom
	// for a visitor clicking through blocks with several tabs open.
	defaultAPILimit = 120

	// A contract's source can be megabytes, and a page asks for it once.
	defaultSourceLimit = 20

	// Static files are cheap; this only bounds bandwidth abuse.
	defaultStaticLimit = 600

	// The contact form is not an API call — each accepted POST sends a real
	// email through SES. At the API ceiling one address could send two emails
	// a second, which is a mail-bombing channel against support@, a bill, and
	// a threat to the domain's sending reputation all at once. Five per ten
	// minutes matches the registration limiter in
	// cmd/website/handlers/auth.go and is far above what a person submitting a
	// form actually needs.
	defaultContactLimit  = 5
	defaultContactWindow = 10 * time.Minute

	// Every source together: accepted contact mails per hour (WEB-08).
	contactSiteLimit  = 60
	contactSiteWindow = time.Hour

	// Upper bound on tracked clients, so the limiter itself cannot be made to
	// exhaust memory by spraying requests from forged or botnet addresses.
	maxTrackedClients = 50000
)

type bucket struct {
	count int
	start time.Time
	rng   string // the source range the key is booked to; "" for none
}

type rateLimiter struct {
	mu         sync.Mutex
	limit      int
	window     time.Duration
	buckets    map[string]*bucket
	failClosed bool
	ranges     map[string]int // buckets per source range, when failClosed
	swept      time.Time      // the last sweep a range past its share caused
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{
		limit:   limit,
		window:  window,
		buckets: make(map[string]*bucket),
		ranges:  map[string]int{},
	}
}

// newAPILimiter is the read API's limiter. A request there costs up to ~50
// node calls, so a table full of live windows refuses a NEW source (tracked
// ones go on) instead of serving it unthrottled (audit 2026-12-19 round 4,
// H-M1).
func newAPILimiter(limit int) *rateLimiter {
	rl := newRateLimiter(limit, time.Minute)
	rl.failClosed = true
	return rl
}

// allow records a request from ip and reports whether it is within the limit.
func (rl *rateLimiter) allow(ip string) bool {
	return rl.allowKeys([]string{ip}, []int{rl.limit})
}

// allowKeys charges every key at once when each is under its limit. A table
// full of live windows serves a new key (fail open: static files cost almost
// nothing) unless the limiter fails closed - the contact form's, where a
// request is a mail (WEB-08), and the read API's, where it is node calls. There
// one source range (an IPv6 /32, an IPv4 /16) holds at most 1/64 of the table;
// past that its new keys are refused, its known ones go on.
func (rl *rateLimiter) allowKeys(keys []string, limits []int) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	newKeys := 0
	booked := map[string]int{}
	for i, k := range keys {
		b, ok := rl.buckets[k]
		if !ok {
			newKeys++
			if rng := rl.rangeOf(k); rng != "" {
				booked[rng]++
			}
		} else if now.Sub(b.start) < rl.window && b.count >= limits[i] {
			return false
		}
	}
	if newKeys > 0 && len(rl.buckets)+newKeys > maxTrackedClients {
		rl.sweepLocked(now)
		if len(rl.buckets)+newKeys > maxTrackedClients {
			return !rl.failClosed
		}
	}
	if rl.overShareLocked(booked) {
		// Once a second at most: the requests refused here must stay cheap.
		if now.Sub(rl.swept) < time.Second {
			return false
		}
		rl.swept = now
		rl.sweepLocked(now)
		if rl.overShareLocked(booked) {
			return false
		}
	}
	for _, k := range keys {
		if b, ok := rl.buckets[k]; ok && now.Sub(b.start) < rl.window {
			b.count++
		} else {
			rl.dropLocked(k)
			b = &bucket{count: 1, start: now, rng: rl.rangeOf(k)}
			rl.buckets[k] = b
			if b.rng != "" {
				rl.ranges[b.rng]++
			}
		}
	}
	return true
}

// rangeOf is the source range key is booked to; "" in a table that fails open.
func (rl *rateLimiter) rangeOf(key string) string {
	if !rl.failClosed {
		return ""
	}
	return clientip.KeyRange(key)
}

// overShareLocked: with booked more buckets a source range would hold more than
// its share of the table.
func (rl *rateLimiter) overShareLocked(booked map[string]int) bool {
	for rng, n := range booked {
		if rl.ranges[rng]+n > maxTrackedClients/clientip.RangeShareDivisor {
			return true
		}
	}
	return false
}

// dropLocked removes key and its place in its range's share.
func (rl *rateLimiter) dropLocked(key string) {
	b, ok := rl.buckets[key]
	if !ok {
		return
	}
	delete(rl.buckets, key)
	if b.rng == "" {
		return
	}
	if rl.ranges[b.rng]--; rl.ranges[b.rng] <= 0 {
		delete(rl.ranges, b.rng)
	}
}

// sweepLocked drops windows that have already expired. Caller holds rl.mu.
func (rl *rateLimiter) sweepLocked(now time.Time) {
	for ip, b := range rl.buckets {
		if now.Sub(b.start) >= rl.window {
			rl.dropLocked(ip)
		}
	}
}

func (rl *rateLimiter) sweep() {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	rl.sweepLocked(time.Now())
}

// retryAfter returns the seconds until ip's current window closes.
func (rl *rateLimiter) retryAfter(ip string) int {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	b, ok := rl.buckets[ip]
	if !ok {
		return int(rl.window.Seconds())
	}
	remaining := rl.window - time.Since(b.start)
	if remaining < time.Second {
		return 1
	}
	return int(remaining.Seconds()) + 1
}

// clientIP resolves the address a request is attributed to.
//
// Two paths reach this process with different truths about who the peer is.
// Over HTTPS the peer is nginx on loopback, and the real client address is only
// in X-Real-IP — the header its vhost sets. On WAN port 80, which the router
// forwards straight here, the transport peer IS the client and any such header
// is attacker-supplied.
//
// So proxy headers are honoured only when the connection actually came from
// loopback. Trusting them unconditionally would let anyone reset their own
// counter, or worse, forge another visitor's address and spend that visitor's
// quota. Ignoring them unconditionally would be just as bad in the other
// direction: every HTTPS request would be attributed to 127.0.0.1 and the whole
// internet would share a single bucket, so one busy visitor would lock out
// everyone. TRUST_PROXY=true extends the same trust to a non-loopback proxy,
// matching cmd/website/handlers/auth.go.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}

	trusted := os.Getenv("TRUST_PROXY") == "true"
	if !trusted {
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			trusted = true
		}
	}
	if !trusted {
		return host
	}

	if real := strings.TrimSpace(r.Header.Get("X-Real-IP")); real != "" {
		return real
	}
	// S8-02: the client controls everything it sent in X-Forwarded-For; our
	// proxy APPENDS the address it saw. Take the last entry, never the first,
	// over every header line (WEB-03).
	return clientip.FromRequest(r, true)
}

// envLimit reads a per-minute override, falling back to def.
func envLimit(name string, def int) int {
	if v := os.Getenv(name); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

// rateLimit throttles requests per client IP, with a tighter ceiling on the
// API than on static assets.
func rateLimit(next http.Handler) http.Handler {
	apiLimiter := newAPILimiter(envLimit("RATE_LIMIT_API", defaultAPILimit))
	sourceLimiter := newAPILimiter(defaultSourceLimit)
	staticLimiter := newRateLimiter(envLimit("RATE_LIMIT_STATIC", defaultStaticLimit), time.Minute)
	contactLimiter := newRateLimiter(envLimit("RATE_LIMIT_CONTACT", defaultContactLimit), defaultContactWindow)
	contactLimiter.failClosed = true
	contactSite := newRateLimiter(contactSiteLimit, contactSiteWindow)

	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			apiLimiter.sweep()
			sourceLimiter.sweep()
			staticLimiter.sweep()
			contactLimiter.sweep()
			contactSite.sweep()
		}
	}()

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limiter := staticLimiter
		if strings.HasPrefix(r.URL.Path, "/api/") {
			limiter = apiLimiter
		}
		if r.URL.Path == "/api/source" {
			limiter = sourceLimiter
		}
		ip := clientIP(r)
		key := ip
		allowed := true
		// Only the POST is charged to the contact budget. The CORS preflight
		// that precedes it is not an email, and counting it would halve a
		// legitimate visitor's allowance. WEB-08: per source as the website
		// keys it (an IPv4 address; an IPv6 /64, and its /48 at four times
		// the limit), then the whole site.
		// A POST the handler refuses unread sends no mail: it is charged as
		// any API call, so another site cannot use up the mail budget.
		_, refused := handlers.ContactRefusal(r)
		if r.URL.Path == "/api/contact" && r.Method == http.MethodPost && refused == 0 {
			keys := clientip.Keys(ip)
			limits := []int{contactLimiter.limit, 4 * contactLimiter.limit}[:len(keys)]
			limiter, key = contactLimiter, keys[0]
			allowed = contactLimiter.allowKeys(keys, limits)
			if allowed && !contactSite.allow("site") {
				limiter, key, allowed = contactSite, "site", false
			}
		} else if limiter != staticLimiter {
			// H-M1: per source as the contact form keys it - an IPv4
			// address; an IPv6 /64, and its /48 at four times the limit.
			// Per whole address, one host rotating inside its /64 was
			// never throttled.
			keys := clientip.Keys(ip)
			limits := []int{limiter.limit, 4 * limiter.limit}[:len(keys)]
			key = keys[0]
			allowed = limiter.allowKeys(keys, limits)
		} else {
			allowed = limiter.allow(ip)
		}
		if !allowed {
			w.Header().Set("Retry-After", strconv.Itoa(limiter.retryAfter(key)))
			// A throttled request never reaches corsMiddleware, so the
			// cross-origin headers it would have set must be repeated here.
			// Without them a rate-limited caller on qwid.org sees an opaque
			// CORS failure instead of the 429 explaining what happened.
			setCORS(w, r)
			// Written as JSON because /api/* is the path that realistically
			// trips this, and its callers parse JSON.
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			if r.URL.Path == "/api/contact" {
				w.Write([]byte(`{"error":"Too many messages right now. Try again later, or write to support@qwid.org directly."}`))
				return
			}
			w.Write([]byte(`{"error":"Too many requests"}`))
			return
		}

		next.ServeHTTP(w, r)
	})
}
