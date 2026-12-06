package keyactions

import (
	"runtime/debug"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// BlockInterval is how long a cached node view (STAT, VALS) is served: one
// block, common.BlockTimeInterval.
var BlockInterval = time.Duration(common.BlockTimeInterval * float32(time.Second))

// ReplyCache keeps one node reply for a window (task 10 fix round 1: the
// account views read STAT and VALS on every refresh; VALS walks every
// delegated account under the node's staking lock). Every caller shares the
// cached reply; at most one refresh is in flight - while it runs, callers get
// the stale reply, or, with none, wait for it and share its answer. A reply
// valid rejects (a timeout, an error text) is answered but never cached.
type ReplyCache struct {
	ttl   time.Duration
	valid func([]byte) bool

	mu         sync.Mutex
	value      []byte
	at         time.Time
	have       bool
	refreshing chan struct{} // closed when the refresh in flight ends
	last       []byte        // the last refresh's reply, for its waiters
}

// NewReplyCache keeps a valid reply for ttl.
func NewReplyCache(ttl time.Duration, valid func([]byte) bool) *ReplyCache {
	return &ReplyCache{ttl: ttl, valid: valid}
}

// Get returns the cached reply, refreshing it with fetch when it is older
// than the window.
func (c *ReplyCache) Get(fetch func() []byte) []byte {
	c.mu.Lock()
	if c.have && time.Since(c.at) < c.ttl {
		v := c.value
		c.mu.Unlock()
		return v
	}
	if done := c.refreshing; done != nil {
		if c.have {
			v := c.value
			c.mu.Unlock()
			return v
		}
		c.mu.Unlock()
		<-done
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.have {
			return c.value
		}
		return c.last
	}
	done := make(chan struct{})
	c.refreshing = done
	c.mu.Unlock()

	r := c.fetchRecovered(fetch)

	c.mu.Lock()
	if c.valid(r) {
		c.value, c.at, c.have = r, time.Now(), true
	}
	c.last = r
	c.refreshing = nil
	close(done)
	c.mu.Unlock()
	return r
}

// RefreshFailedReply answers the caller whose fetch panicked and the callers
// waiting for it (stage 2C final, M-4): an error reply, never cached. Left to
// propagate, the panic skipped the release and every later caller with
// nothing cached waited for the refresh forever.
var RefreshFailedReply = []byte("node view refresh failed")

func (c *ReplyCache) fetchRecovered(fetch func() []byte) (r []byte) {
	defer func() {
		if p := recover(); p != nil {
			logger.GetLogger().Printf("PANIC in node view refresh: %v\n%s", p, debug.Stack())
			r = RefreshFailedReply
		}
	}()
	return fetch()
}

// Reset forgets the cached reply (tests; a front end switching nodes).
func (c *ReplyCache) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.value, c.have, c.last = nil, false, nil
}

// ValidVALS accepts a VALS reply ParseVALS reads.
func ValidVALS(r []byte) bool {
	_, err := ParseVALS(r)
	return err == nil
}
