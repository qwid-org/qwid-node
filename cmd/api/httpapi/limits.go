//go:build !qwid256

package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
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

	limitWindow = 60 // seconds
	limitKeys   = 50000
	keyFactor   = 10
	wideFactor  = 4 // an IPv6 /48 beside its /64
)

type class int

const (
	classRead class = iota
	classSubmit
	classDeposit
	classes
)

var classLimit = [classes]int{readLimit, submitLimit, depositLimit}

// limiter counts requests per key in fixed windows. A table full of live
// keys refuses a new key (fails closed); tracked keys go on.
type limiter struct {
	mu      sync.Mutex
	limit   int
	maxKeys int
	window  int64
	counts  map[string]int
	now     func() int64
}

func newLimiter(limit, maxKeys int) *limiter {
	return &limiter{limit: limit, maxKeys: maxKeys, counts: map[string]int{},
		now: func() int64 { return time.Now().Unix() }}
}

// allow takes one request for keys, narrowest first: the first key at the
// limit, each wider one at wideFactor times it. All or nothing.
func (l *limiter) allow(keys []string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if w := l.now() / limitWindow; w != l.window {
		l.window, l.counts = w, map[string]int{}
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
	l, keys := s.limits.bySource[c], clientip.Keys(clientip.FromRequest(r, s.cfg.TrustProxy))
	if k := r.Header.Get("X-API-Key"); k != "" && len(k) <= 256 {
		sum := sha256.Sum256([]byte(k))
		if name, ok := s.cfg.APIKeyHashes[hex.EncodeToString(sum[:])]; ok {
			l, keys = s.limits.byKey[c], []string{"k:" + name}
		}
	}
	if l.allow(keys) {
		return true
	}
	w.Header().Set("Retry-After", strconv.Itoa(l.retryAfter()))
	writeError(w, http.StatusTooManyRequests, "rate_limited", "too many requests - retry after the time in Retry-After")
	return false
}
