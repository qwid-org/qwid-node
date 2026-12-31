package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/internal/clientip"
)

// Requests a source may make per window, by class. A known API key is
// limited per key at keyFactor times these.
const (
	readLimit    = 120
	submitLimit  = 10
	depositLimit = 60
	// contractLimit is lower: each request makes the node run a contract.
	contractLimit = 30
	// simulateLimit is lower still: up to three runs of a whole transaction's
	// gas. A wallet asks once per transaction.
	simulateLimit = 10

	limitWindow = 60 // seconds
	limitKeys   = 50000
	keyFactor   = 10
	wideFactor  = 4 // an IPv6 /48 beside its /64
	// rangeShareDivisor: one source range (an IPv6 /32, an IPv4 /16) holds
	// at most 1/64 of a table's entries (audit 2026-12-15 S8).
	rangeShareDivisor = 64
)

type class int

const (
	classRead class = iota
	classSubmit
	classDeposit
	classContract
	classSimulate
	classes
)

var classLimit = [classes]int{readLimit, submitLimit, depositLimit, contractLimit, simulateLimit}

// limiter counts requests per key in fixed windows. A table full of live
// keys refuses a new key (fails closed); tracked keys go on. One source
// range takes at most its share of the table (S8): addresses rotated inside
// one IPv6 allocation used to fill it, and every source not seen yet was
// then refused. Past its share a range gets no NEW key this window - its
// tracked keys go on, and other ranges are not affected.
type limiter struct {
	mu      sync.Mutex
	limit   int
	maxKeys int
	window  int64
	counts  map[string]int
	ranges  map[string]int // table entries per source range, this window
	now     func() int64
}

func newLimiter(limit, maxKeys int) *limiter {
	return &limiter{limit: limit, maxKeys: maxKeys, counts: map[string]int{}, ranges: map[string]int{},
		now: func() int64 { return time.Now().Unix() }}
}

// sourceRange is the range a source's table entries are booked to: the /32
// of an IPv6 address (what one provider or hosting customer is commonly
// allocated), the /16 of an IPv4 one, "?" for anything else.
func sourceRange(ip string) string {
	a := net.ParseIP(ip)
	if a == nil {
		return "?"
	}
	if v4 := a.To4(); v4 != nil {
		return (&net.IPNet{IP: v4.Mask(net.CIDRMask(16, 32)), Mask: net.CIDRMask(16, 32)}).String()
	}
	return (&net.IPNet{IP: a.Mask(net.CIDRMask(32, 128)), Mask: net.CIDRMask(32, 128)}).String()
}

// allow takes one request for keys, narrowest first: the first key at the
// limit, each wider one at wideFactor times it. All or nothing. rng is the
// source range new keys are booked to; "" books them to none (API keys).
func (l *limiter) allow(keys []string, rng string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if w := l.now() / limitWindow; w != l.window {
		l.window, l.counts, l.ranges = w, map[string]int{}, map[string]int{}
	}
	fresh := 0
	for i, k := range keys {
		lim := l.limit
		if i > 0 {
			lim *= wideFactor
		}
		n, tracked := l.counts[k]
		if n >= lim {
			return false
		}
		if !tracked {
			fresh++
		}
	}
	if len(l.counts)+fresh > l.maxKeys {
		return false
	}
	if rng != "" && fresh > 0 {
		if l.ranges[rng]+fresh > max(l.maxKeys/rangeShareDivisor, len(keys)) {
			return false
		}
		l.ranges[rng] += fresh
	}
	for _, k := range keys {
		l.counts[k]++
	}
	return true
}

// retryAfter is the seconds until the window ends.
func (l *limiter) retryAfter() int {
	return int(limitWindow - l.now()%limitWindow)
}

type limits struct {
	bySource, byKey [classes]*limiter
}

func newLimits() *limits {
	var ls limits
	for c := class(0); c < classes; c++ {
		ls.bySource[c] = newLimiter(classLimit[c], limitKeys)
		ls.byKey[c] = newLimiter(classLimit[c]*keyFactor, limitKeys)
	}
	return &ls
}

// admit charges the request to its API key, when it carries a known one, or
// to its source. It answers 429 itself.
func (s *server) admit(w http.ResponseWriter, r *http.Request, c class) bool {
	ip := clientip.FromRequest(r, s.cfg.TrustProxy)
	l, keys, rng := s.limits.bySource[c], clientip.Keys(ip), sourceRange(ip)
	if k := r.Header.Get("X-API-Key"); k != "" && len(k) <= 256 {
		sum := sha256.Sum256([]byte(k))
		if name, ok := s.cfg.APIKeyHashes[hex.EncodeToString(sum[:])]; ok {
			l, keys, rng = s.limits.byKey[c], []string{"k:" + name}, ""
		}
	}
	if l.allow(keys, rng) {
		return true
	}
	w.Header().Set("Retry-After", strconv.Itoa(l.retryAfter()))
	writeError(w, http.StatusTooManyRequests, "rate_limited", "too many requests - retry after the time in Retry-After")
	return false
}
