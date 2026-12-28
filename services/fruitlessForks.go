package services

import (
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// Fruitless attempts per delegated account: this node held its production for
// a block of the account until the hold lapsed, rewound its own chain for one,
// or applied one and refused it. A header can be sound - signature, lottery,
// producer - and its block still never apply: a forbidden transaction, a bad
// signature, a body nobody serves. One such block, kept and served by any
// peer, stopped the network for good, and one winning ticket gives its
// producer any number of them, so the count is the account's, not the block's.
// Applying a block of the account takes one off, so rewinding for an honest
// block and taking it leaves nothing.
//
// At fruitlessLimit the account is set aside for fruitlessPause: no rewind for
// a branch starting with its block, no hold of production for its header -
// unless the verified headers lead more than common.SyncedTolerance above our
// tip (PassOver): one producer does not make those alone while the others
// produce, and a node really behind must know it. Its block on our own tip is
// still fetched and applied, so nothing valid is ever refused.
//
// A transaction's failed signature is not counted: the body, not covered by
// its hash, may have been spoilt by whoever served it.
var (
	fruitlessMutex sync.Mutex
	fruitless      [256]fruitlessCount
	// holdOf is the account whose header holds production, since holdSince; 0 once
	// a block was applied.
	holdOf    int
	holdSince time.Time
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
	fruitlessClock, fruitless, holdOf = now, [256]fruitlessCount{}, 0
	return func() {
		fruitlessMutex.Lock()
		defer fruitlessMutex.Unlock()
		fruitlessClock, fruitless, holdOf = time.Now, [256]fruitlessCount{}, 0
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
		// A header of it may be holding our production.
		common.ExpireVerifiedAhead(n)
		logger.GetLogger().Printf("WARNING: %d attempts at blocks of delegated account %d brought none (last: %s) - for %v this node neither rewinds nor waits for its blocks",
			fruitlessLimit, n, why, fruitlessPause)
	}
}

// HoldEnded is told that a block was applied, on any path. A hold that had run
// out by then was fruitless; one still running did its work. The live path
// calls it alone: it credits nobody (BlockTaken), or the good blocks a producer
// makes in turn would pay for its bad ones.
func HoldEnded() {
	fruitlessMutex.Lock()
	lapsed := 0
	if holdOf != 0 && fruitlessClock().Sub(holdSince) >= common.VerifiedAheadTTL {
		lapsed = holdOf
	}
	holdOf = 0
	fruitlessMutex.Unlock()
	NoteFruitless(lapsed, "waited for its block")
}

// SettleHold counts a hold that has run out with no block applied. It comes
// before new headers are recorded: they are judged with that count, and what
// it ends is the old record, not theirs (audit 2026-12-28 AUD-01).
func SettleHold() {
	fruitlessMutex.Lock()
	lapsed := 0
	if holdOf != 0 && fruitlessClock().Sub(holdSince) >= common.VerifiedAheadTTL {
		lapsed, holdOf = holdOf, 0
	}
	fruitlessMutex.Unlock()
	NoteFruitless(lapsed, "waited for its block")
}

// NoteHold records that a header of delegated account n holds production from
// now on. When the hold before it ran out with no block applied, that one was
// fruitless.
func NoteHold(n int) {
	fruitlessMutex.Lock()
	now, lapsed := fruitlessClock(), 0
	if holdOf != 0 && now.Sub(holdSince) < common.VerifiedAheadTTL {
		fruitlessMutex.Unlock()
		return
	}
	lapsed, holdOf, holdSince = holdOf, n, now
	fruitlessMutex.Unlock()
	NoteFruitless(lapsed, "waited for its block")
}

// BlockTaken takes one off the count of delegated account n: sync applied a
// block of it, however long this node waited for it. A pause runs out by itself, or one good block in between would buy
// its producer three more bad ones.
func BlockTaken(n int) {
	if n < 1 || n > 255 {
		return
	}
	fruitlessMutex.Lock()
	if holdOf == n {
		holdOf = 0
	}
	if c := &fruitless[n]; !c.aside && c.n > 0 {
		c.n--
	}
	fruitlessMutex.Unlock()
	HoldEnded()
}

// PassOver reports whether headers starting with a block of delegated account
// n and verified up to top are to be left alone at our height h.
func PassOver(n int, top, h int64) bool {
	return top <= h+common.SyncedTolerance && SetAside(n)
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
