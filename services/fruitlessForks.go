package services

import (
	"slices"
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
// Applying a block takes off what was counted for that very block, so rewinding
// for an honest block, or waiting long for it, and taking it leaves nothing.
// Another block of the account takes nothing off: a producer that made a good
// block for each bad one was never set aside (review of 4e2ed16c).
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
	// holdOf is the account whose header, of block holdBlock at holdHeight, holds
	// production since holdSince; 0 once a block was applied.
	holdOf     int
	holdBlock  common.Hash
	holdHeight int64
	holdSince  time.Time
)

type fruitlessCount struct {
	blocks []common.Hash // the block of each attempt, fruitlessLimit at most
	last   time.Time
	aside  bool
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

// NoteFruitless counts one attempt for block of delegated account n; why is
// for the log.
func NoteFruitless(n int, block common.Hash, why string) {
	if n < 1 || n > 255 {
		return
	}
	fruitlessMutex.Lock()
	if holdOf == n && holdBlock == block {
		holdOf = 0 // tried: the wait for it is over, and counted here
	}
	c, now := &fruitless[n], fruitlessClock()
	if now.Sub(c.last) > fruitlessPause {
		*c = fruitlessCount{}
	}
	if c.aside {
		fruitlessMutex.Unlock()
		return // the pause runs from the attempt that began it
	}
	c.blocks, c.last = append(c.blocks, block), now
	c.aside = len(c.blocks) >= fruitlessLimit
	aside := c.aside
	fruitlessMutex.Unlock()
	if aside {
		// A header of it may be holding our production.
		common.ExpireVerifiedAhead(n)
		logger.GetLogger().Printf("WARNING: %d attempts at blocks of delegated account %d brought none (last: %s) - for %v this node neither rewinds nor waits for its blocks",
			fruitlessLimit, n, why, fruitlessPause)
	}
}

// lapsedHold ends a hold that has run out and returns what it waited for, 0
// when there is none. The caller holds fruitlessMutex.
func lapsedHold() (int, common.Hash) {
	if holdOf == 0 || fruitlessClock().Sub(holdSince) < common.VerifiedAheadTTL {
		return 0, common.Hash{}
	}
	n := holdOf
	holdOf = 0
	return n, holdBlock
}

const waitedInVain = "waited for its block"

// SettleHold counts a hold that has run out with no block applied. It comes
// before new headers are recorded: they are judged with that count, and what
// it ends is the old record, not theirs (audit 2026-12-28 AUD-01).
func SettleHold() {
	fruitlessMutex.Lock()
	n, block := lapsedHold()
	fruitlessMutex.Unlock()
	NoteFruitless(n, block, waitedInVain)
}

// NoteHold records that the header of block, of delegated account n at height,
// holds production from now on. A hold still running goes on; when it ran out
// with no block applied, it was fruitless.
func NoteHold(n int, block common.Hash, height int64) {
	SettleHold()
	fruitlessMutex.Lock()
	defer fruitlessMutex.Unlock()
	if holdOf == 0 {
		holdOf, holdBlock, holdHeight, holdSince = n, block, height, fruitlessClock()
	}
}

// BlockTaken is told, on the live path and in sync, that block of delegated
// account n was applied at height. It takes off what was counted for that
// block, unless the account is set aside: a pause runs out by itself. The hold
// ends: it did its work if this is the block waited for, however long that
// took. It was fruitless if it had run out, or if this is another block of the
// same producer in the place of the one waited for - without that, a good block
// in time hid every bad one.
func BlockTaken(n int, block common.Hash, height int64) {
	fruitlessMutex.Lock()
	if n >= 1 && n <= 255 && !fruitless[n].aside {
		c := &fruitless[n]
		c.blocks = slices.DeleteFunc(c.blocks, func(b common.Hash) bool { return b == block })
	}
	waited, first := 0, holdBlock
	if holdOf != 0 && holdBlock != block {
		if waited, _ = lapsedHold(); waited == 0 && holdOf == n && holdHeight == height && holdBlock != (common.Hash{}) {
			waited = n
		}
	}
	holdOf = 0
	fruitlessMutex.Unlock()
	NoteFruitless(waited, first, waitedInVain)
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
