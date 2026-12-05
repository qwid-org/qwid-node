package common

import (
	"sync"
	"sync/atomic"
	"time"
)

var height int64
var heightMax int64

// heightMaxAt is when heightMax was last refreshed from live peer claims. The
// sync service refreshes it on every peer "hi" while some claim is live; a
// value nobody has confirmed for heightMaxTTL (no peers, or none reachable) is
// stale and is no longer reported.
var heightMaxAt time.Time

const heightMaxTTL = 3 * time.Minute

// syncTarget is the height the network is believed to be at, derived from live
// peer height claims by the sync service. Unlike heightMax it is the raw
// observed network height, not the throttled per-round sync target. Being
// claims, it steers what the node asks for, never whether it may produce
// (IsBehindNetwork).
var syncTarget int64

// verifiedAhead is the top of a header run this node VERIFIED above its own
// tip (audit 2026-12-05 NETWORK-01): headers of a sync batch that link to our
// block and pass the producer signature, lottery and producer-eligibility
// checks. Together with the operator's HEIGHT_OF_NETWORK it is the only thing
// that makes this node "behind" and so stops it producing; a peer's height
// claim never does. It lapses at verifiedAheadUntil or once our height reaches
// it. verifiedAheadArmedAt is our height when it was set (see SetVerifiedAhead).
var verifiedAhead int64
var verifiedAheadUntil time.Time
var verifiedAheadArmedAt int64

// VerifiedAheadTTL is how long one verified header batch keeps this node
// "behind": a peer that shows valid headers and then withholds the blocks
// cannot stop production for longer per batch. A variable so tests can
// shorten it.
var VerifiedAheadTTL = 90 * time.Second

var heightMutex sync.RWMutex
var BlockMutex sync.Mutex
var NonceMutex sync.Mutex
var IsSyncing = atomic.Bool{}

func GetHeight() int64 {
	heightMutex.RLock()
	defer heightMutex.RUnlock()
	return height
}

func SetHeight(h int64) {
	heightMutex.Lock()
	defer heightMutex.Unlock()
	height = h
}

// GetHeightMax is the network height last reported by live peer claims -
// the PEERS' height, never this node's own. A value no peer has confirmed for
// heightMaxTTL is no longer reported: 0 means "no peer height known", so a
// wrong claim cannot stay on display (or steer the rewind depth) indefinitely.
func GetHeightMax() int64 {
	heightMutex.RLock()
	defer heightMutex.RUnlock()
	if heightMaxAt.IsZero() || time.Since(heightMaxAt) > heightMaxTTL {
		return 0
	}
	return heightMax
}

// SetHeightMax records the peers' current network height (not a running
// maximum: it may go down when a claim expires).
func SetHeightMax(hmax int64) {
	heightMutex.Lock()
	defer heightMutex.Unlock()
	heightMax = hmax
	heightMaxAt = time.Now()
}

// GetSyncTarget returns the height this node must reach to be considered synced.
//
// CurrentHeightOfNetwork (the HEIGHT_OF_NETWORK setting) overrides the height
// derived from peers for as long as this node is below it - the operator's
// explicit figure wins even when peers claim something different. Once the local
// chain reaches that height the setting is spent and the live peer view takes
// over, so a stale value cannot pin the target below the real network height
// forever.
//
// Consequence worth knowing: while the local height is below the setting, a
// HEIGHT_OF_NETWORK that is lower than the real network height lets this node
// declare itself synced early and start producing. Keep the value at or above
// the true network height.
func GetSyncTarget() int64 {
	heightMutex.RLock()
	defer heightMutex.RUnlock()
	if CurrentHeightOfNetwork > height {
		return CurrentHeightOfNetwork
	}
	return syncTarget
}

// SetSyncTarget records the network height observed from peers.
func SetSyncTarget(h int64) {
	heightMutex.Lock()
	defer heightMutex.Unlock()
	syncTarget = h
}

// SetVerifiedAhead records that this node verified headers up to h above its
// tip, valid until until. It is refused - the record is left as it is - for
// a height at or below our own, and for a height not above the one already
// recorded while our height has not advanced since it was recorded: the same
// headers shown again (or a lower branch) cannot extend the lapse of a record,
// only new headers above it or our own progress can. A real header chain
// above the recorded one is a chain we are behind, so it re-arms the record.
func SetVerifiedAhead(h int64, until time.Time) {
	heightMutex.Lock()
	defer heightMutex.Unlock()
	if h <= height {
		return
	}
	if h <= verifiedAhead && height <= verifiedAheadArmedAt {
		return
	}
	verifiedAhead, verifiedAheadUntil, verifiedAheadArmedAt = h, until, height
}

// VerifiedAhead returns the live verified-ahead height (see verifiedAhead),
// or 0 when there is none: never set, lapsed, or reached by our height.
func VerifiedAhead() int64 {
	heightMutex.RLock()
	defer heightMutex.RUnlock()
	return liveVerifiedAhead()
}

// liveVerifiedAhead is VerifiedAhead for a caller holding heightMutex.
func liveVerifiedAhead() int64 {
	if verifiedAhead <= height || !time.Now().Before(verifiedAheadUntil) {
		return 0
	}
	return verifiedAhead
}

// ClearVerifiedAhead forgets the verified-ahead record, refusal memory
// included. For tests, which share this process-wide state.
func ClearVerifiedAhead() {
	heightMutex.Lock()
	defer heightMutex.Unlock()
	verifiedAhead, verifiedAheadUntil, verifiedAheadArmedAt = 0, time.Time{}, 0
}

// IsBehindNetwork reports whether this node is too far behind the network to act
// as a block producer. It is the single source of truth for that question; block
// production, nonce emission and the IsSyncing flag derive from it.
//
// It gates only on evidence a peer cannot fake (audit 2026-12-05 NETWORK-01):
// headers this node verified above its tip (VerifiedAhead) and the operator's
// explicit HEIGHT_OF_NETWORK while the local height is below it. Peers' height
// claims are NOT consulted: they drive syncTarget and the header requests, so a
// lone, lying or NAT-collapsed peer - or any number of them - can make this
// node ASK for headers but never STOP PRODUCING. A node really behind stops as
// soon as the first header batch from an honest peer verifies (a few seconds
// after its 'hi'), and cold start below HEIGHT_OF_NETWORK stops at once.
func IsBehindNetwork() bool {
	heightMutex.RLock()
	defer heightMutex.RUnlock()
	target := liveVerifiedAhead()
	if CurrentHeightOfNetwork > height && CurrentHeightOfNetwork > target {
		target = CurrentHeightOfNetwork
	}
	return target-height > SyncedTolerance
}
