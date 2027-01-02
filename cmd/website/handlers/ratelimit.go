package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"net/http"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/internal/clientip"
)

// The website's rate limiters (audit 2026-12-09 WEB-02). Each key holds a
// sliding-window counter - the counts of the previous and the current window
// - so a key costs O(1) whatever its rate, and the estimate
// prev x (1 - elapsed/window) + cur has no 2x burst at a window's edge. Keys
// are bounded: an account is "a:" + 32 hex of SHA-256 of its login name
// (accountKey), a source its address or its IPv6 /64 and /48
// (clientip.Keys). A table holds at most maxLimiterKeys keys; a new key
// arriving at the cap first purges expired keys and, if the table is still
// full, is refused (limitFull) - it fails closed. One source range (an IPv6
// /32, an IPv4 /16) holds at most 1/64 of a table; past that its new keys are
// refused the same way, its known ones go on. Every limiter is made by
// newRateLimiter, which registers it with the periodic sweep.

// maxLimiterKeys bounds each limiter table.
const maxLimiterKeys = 50000

// tooManyNewVisitors answers a request refused because a table is full.
const tooManyNewVisitors = "Too many new visitors. Try again in a few minutes."

type windowCount struct {
	start     time.Time
	span      time.Duration
	prev, cur int
	rng       string // the source range the key is booked to; "" for none
}

func (c *windowCount) roll(now time.Time) {
	switch el := now.Sub(c.start); {
	case el >= 2*c.span:
		c.start, c.prev, c.cur = now, 0, 0
	case el >= c.span:
		c.start, c.prev, c.cur = c.start.Add(c.span), c.cur, 0
	}
}

func (c *windowCount) estimate(now time.Time) float64 {
	return float64(c.prev)*(1-float64(now.Sub(c.start))/float64(c.span)) + float64(c.cur)
}

func (c *windowCount) expired(now time.Time) bool { return now.Sub(c.start) >= 2*c.span }

type rateLimiter struct {
	mu      sync.Mutex
	entries map[string]*windowCount
	ranges  map[string]int // entries per source range
	purged  time.Time      // the last purge a range past its share caused
}

var (
	limitersMu  sync.Mutex
	allLimiters []*rateLimiter
)

// newRateLimiter makes a limiter and registers it with the sweep.
func newRateLimiter() *rateLimiter {
	rl := &rateLimiter{entries: make(map[string]*windowCount), ranges: map[string]int{}}
	limitersMu.Lock()
	allLimiters = append(allLimiters, rl)
	limitersMu.Unlock()
	return rl
}

type limitVerdict int

const (
	limitOK limitVerdict = iota
	limitOver
	limitFull
)

// take charges one request to every key, each against its own limit in one
// window, or to none: a key at its limit refuses the request (limitOver), a
// new key the full table cannot take refuses it (limitFull).
func (rl *rateLimiter) take(keys []string, limits []int, window time.Duration) limitVerdict {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()
	fresh := 0
	booked := map[string]int{}
	for i, k := range keys {
		c, ok := rl.entries[k]
		if !ok {
			fresh++
			if rng := clientip.KeyRange(k); rng != "" {
				booked[rng]++
			}
			continue
		}
		c.roll(now)
		if c.estimate(now) >= float64(limits[i]) {
			return limitOver
		}
	}
	if fresh > 0 && len(rl.entries)+fresh > maxLimiterKeys {
		rl.purgeLocked(now)
		if len(rl.entries)+fresh > maxLimiterKeys {
			return limitFull
		}
	}
	if rl.overShareLocked(booked) {
		// Once a second at most: the requests refused here must stay cheap.
		if now.Sub(rl.purged) < time.Second {
			return limitFull
		}
		rl.purged = now
		rl.purgeLocked(now)
		if rl.overShareLocked(booked) {
			return limitFull
		}
	}
	for _, k := range keys {
		c, ok := rl.entries[k]
		if !ok {
			c = &windowCount{start: now, span: window, rng: clientip.KeyRange(k)}
			rl.entries[k] = c
			if c.rng != "" {
				rl.ranges[c.rng]++
			}
		}
		c.cur++
	}
	return limitOK
}

// overShareLocked: with booked more entries a source range would hold more than
// its share of the table.
func (rl *rateLimiter) overShareLocked(booked map[string]int) bool {
	for rng, n := range booked {
		if rl.ranges[rng]+n > maxLimiterKeys/clientip.RangeShareDivisor {
			return true
		}
	}
	return false
}

// dropLocked removes key and its place in its range's share.
func (rl *rateLimiter) dropLocked(key string) {
	c, ok := rl.entries[key]
	if !ok {
		return
	}
	delete(rl.entries, key)
	if c.rng == "" {
		return
	}
	if rl.ranges[c.rng]--; rl.ranges[c.rng] <= 0 {
		delete(rl.ranges, c.rng)
	}
}

// allow charges one request to key within maxCount per window.
func (rl *rateLimiter) allow(key string, maxCount int, window time.Duration) bool {
	return rl.take([]string{key}, []int{maxCount}, window) == limitOK
}

// allowSource charges one request to source ip: its /64 (or IPv4 address)
// at maxCount, its /48 at four times that.
func (rl *rateLimiter) allowSource(ip string, maxCount int, window time.Duration) limitVerdict {
	keys, limits := sourceLimits(ip, maxCount)
	return rl.take(keys, limits, window)
}

func sourceLimits(ip string, maxCount int) ([]string, []int) {
	keys := clientip.Keys(ip)
	limits := []int{maxCount}
	if len(keys) > 1 {
		limits = append(limits, 4*maxCount)
	}
	return keys, limits
}

// recordFailure counts a failed login under key, in lockoutWindow. A full
// table records nothing: lockout then refuses keys it does not hold.
func (rl *rateLimiter) recordFailure(key string) {
	rl.take([]string{key}, []int{math.MaxInt}, lockoutWindow)
}

// refund takes back one count of key that was charged in advance.
func (rl *rateLimiter) refund(key string) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if c, ok := rl.entries[key]; ok && c.cur > 0 {
		c.cur--
	}
}

func (rl *rateLimiter) clearFailures(key string) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	rl.dropLocked(key)
}

// lockout reports whether key's failures reached limit (limitOver), or
// whether key is unknown while the table is full of live keys (limitFull).
func (rl *rateLimiter) lockout(key string, limit int) limitVerdict {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()
	c, ok := rl.entries[key]
	if !ok {
		if len(rl.entries) >= maxLimiterKeys {
			rl.purgeLocked(now)
			if len(rl.entries) >= maxLimiterKeys {
				return limitFull
			}
		}
		return limitOK
	}
	c.roll(now)
	if c.estimate(now) >= float64(limit) {
		return limitOver
	}
	return limitOK
}

func (rl *rateLimiter) isLockedOut(key string) bool {
	return rl.lockout(key, maxFailedLogins) != limitOK
}

// count is key's current estimate, rounded down.
func (rl *rateLimiter) count(key string) int {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	c, ok := rl.entries[key]
	if !ok {
		return 0
	}
	now := time.Now()
	c.roll(now)
	return int(c.estimate(now))
}

func (rl *rateLimiter) purgeLocked(now time.Time) {
	for k, c := range rl.entries {
		if c.expired(now) {
			rl.dropLocked(k)
		}
	}
}

// sweepLimiters drops expired keys of every limiter (WH-M8): each key's
// horizon is its own window, twice (the previous and the current one).
func sweepLimiters() {
	limitersMu.Lock()
	all := append([]*rateLimiter(nil), allLimiters...)
	limitersMu.Unlock()
	now := time.Now()
	for _, rl := range all {
		rl.mu.Lock()
		rl.purgeLocked(now)
		rl.mu.Unlock()
	}
}

func init() {
	go func() {
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			sweepLimiters()
		}
	}()
}

// accountKey is the limiter key of the account a login name names: bounded
// whatever the name's length (WEB-02).
func accountKey(name string) string {
	sum := sha256.Sum256([]byte(name))
	return "a:" + hex.EncodeToString(sum[:])[:32]
}

// refuseLimited answers a refused request with 429: msg when over a limit,
// tooManyNewVisitors when a table, or the source range's share of it, is full. It reports whether it answered.
func refuseLimited(w http.ResponseWriter, v limitVerdict, msg string) bool {
	switch v {
	case limitOK:
		return false
	case limitFull:
		msg = tooManyNewVisitors
	}
	JsonError(w, msg, http.StatusTooManyRequests)
	return true
}
