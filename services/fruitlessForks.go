package services

import (
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// Fruitless attempts per delegated account: this node held its production for
// a block of the account, rewound its own chain for one, or applied one and
// refused it, and took none since. A header can be sound - signature, lottery,
// producer - and its block still never apply: a forbidden transaction, a bad
// signature, a body nobody serves. One such block, kept and served by any
// peer, stopped the network for good, and one winning ticket gives its
// producer any number of them, so the count is the account's, not the block's.
// Applying a block of the account clears a count that has not reached the limit.
//
// At fruitlessLimit the account is set aside for fruitlessPause: no rewind for
// a branch starting with its block, no hold of production for its header. Its
// block on our own tip is still fetched and applied, so nothing valid is ever
// refused.
var (
	fruitlessMutex sync.Mutex
	fruitless      [256]fruitlessCount
)

type fruitlessCount struct {
	n     int
	last  time.Time
	aside bool
}

const (
	fruitlessLimit = 3
	// fruitlessPause: about 60 blocks, well below common.MaxForkRewindDepth, so
	// a branch passed over meanwhile can still be adopted.
	fruitlessPause = 10 * time.Minute
)

var fruitlessClock = time.Now

// SetFruitlessClockForTest replaces the clock, clears the counts and returns
// what undoes both.
func SetFruitlessClockForTest(now func() time.Time) func() {
	fruitlessMutex.Lock()
	defer fruitlessMutex.Unlock()
	fruitlessClock, fruitless = now, [256]fruitlessCount{}
	return func() {
		fruitlessMutex.Lock()
		defer fruitlessMutex.Unlock()
		fruitlessClock, fruitless = time.Now, [256]fruitlessCount{}
	}
}

// NoteFruitless counts one attempt for a block of delegated account n; why is
// for the log.
func NoteFruitless(n int, why string) {
	if n < 1 || n > 255 {
		return
	}
	fruitlessMutex.Lock()
	c, now := &fruitless[n], fruitlessClock()
	if now.Sub(c.last) > fruitlessPause {
		*c = fruitlessCount{}
	}
	if c.aside {
		fruitlessMutex.Unlock()
		return // the pause runs from the attempt that began it
	}
	c.n, c.last = c.n+1, now
	c.aside = c.n >= fruitlessLimit
	aside := c.aside
	fruitlessMutex.Unlock()
	if aside {
		// The header holding our production is of a block that does not apply.
		common.ExpireVerifiedAhead()
		logger.GetLogger().Printf("WARNING: %d attempts at blocks of delegated account %d brought none (last: %s) - for %v this node neither rewinds nor waits for its blocks",
			fruitlessLimit, n, why, fruitlessPause)
	}
}

// BlockTaken clears the count of delegated account n: a block of it was
// applied. A pause runs out by itself, or one good block in between would buy
// its producer three more bad ones.
func BlockTaken(n int) {
	if n < 1 || n > 255 {
		return
	}
	fruitlessMutex.Lock()
	defer fruitlessMutex.Unlock()
	if !fruitless[n].aside {
		fruitless[n] = fruitlessCount{}
	}
}

// SetAside reports whether delegated account n is set aside now.
func SetAside(n int) bool {
	if n < 1 || n > 255 {
		return false
	}
	fruitlessMutex.Lock()
	defer fruitlessMutex.Unlock()
	c := fruitless[n]
	return c.aside && fruitlessClock().Sub(c.last) <= fruitlessPause
}
