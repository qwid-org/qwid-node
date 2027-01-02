package common

import (
	"github.com/qwid-org/qwid-node/internal/lockrank"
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
// claim never does. It lapses at verifiedAheadUntil - VerifiedAheadTTL after it
// was set or last renewed by progress (RenewVerifiedAhead) - or once our height
// reaches it, which may open the catch-up grace (StartCatchUpGrace).
// verifiedAheadArmedAt is our height when it was set (see SetVerifiedAhead),
// verifiedAheadOf the delegated account that produced its first header (0: not
// named), the one that can end it early (ExpireVerifiedAhead), and
// verifiedAheadFirst that header's block.
var verifiedAhead int64
var verifiedAheadUntil time.Time
var verifiedAheadArmedAt int64
var verifiedAheadOf int
var verifiedAheadFirst Hash

// verifiedAheadBodies holds the transaction hashes the record's verified
// headers list: only a body for one of them is progress on the record
// (RenewVerifiedAheadForBody). Replaced when the record is re-armed, dropped
// when it lapses, is reached, or is cleared.
var verifiedAheadBodies map[Hash]struct{}

// verifiedAheadBodyCeiling is the latest time body arrivals alone can keep
// the record alive to: VerifiedBodyFetchLimit after it was armed or after the
// last block of it was applied, whichever is later.
var verifiedAheadBodyCeiling time.Time

// catchUpGraceUntil / catchUpGracePeer: after a verified batch brought our
// height to the record's top, the node stays behind until catchUpGraceUntil
// unless catchUpGracePeer, the peer that served the batch, answers a header
// request with nothing above our height first (EndCatchUpGraceAnswering), or
// a new verified batch re-arms the record (SetVerifiedAhead) - in both cases
// only for a request made since the grace opened.
// catchUpGraceStart is when the grace opened: an EMPTY answer ends it only
// for a request made at or after it (stage 3B design section 5 item 3), so a
// stale or delayed empty answer to an earlier request cannot.
var catchUpGraceUntil time.Time
var catchUpGraceStart time.Time
var catchUpGracePeer [4]byte

// verifiedAheadClock is the time source of the verified-ahead record and the
// catch-up grace (SetVerifiedAheadClockForTest).
var verifiedAheadClock = time.Now

// VerifiedAheadTTL is how long verified headers keep this node "behind" after
// they arrived or after the last progress on them (a block of their batch
// applied, a body for it stored): a peer that shows valid headers and then
// withholds the blocks cannot stop production for longer.
const VerifiedAheadTTL = 90 * time.Second

// CatchUpGrace is how long a node that applied a verified batch up to its top
// stays behind, so the request for the next batch can be answered before it
// counts itself synced (otherwise every batch boundary of a long catch-up
// would let it produce on a stale tip).
const CatchUpGrace = 20 * time.Second

// VerifiedBodyFetchLimit bounds how long body arrivals alone, with no block
// of the verified batch applied, keep one record alive: an eligible producer
// that withholds its own blocks' bodies and drips them out holds a node
// behind for at most this long per verified batch.
const VerifiedBodyFetchLimit = 5 * time.Minute

// MaxBatchBodies is how many transaction hashes one sync batch of full blocks
// lists: a header request spans at most NumberOfHashesInBucket+1 heights
// (syncService.headerRequestRange), each with at most MaxTransactionsPerBlock.
// It bounds every per-batch body set: the verified-ahead bodies, the expected
// bodies and the missing-transaction bookkeeping (stage 2C task 9).
func MaxBatchBodies() int {
	return int(NumberOfHashesInBucket+1) * int(MaxTransactionsPerBlock)
}

// SolicitedBodyWindow is how long a requested transaction body is expected,
// and how long the D0 sweep keeps a stored solicited body that no block has
// included since it was stored or its window last renewed (stage 2C task 9).
const SolicitedBodyWindow = 10 * time.Minute

// MaxSolicitedBodyLifetime caps renewals: a solicited body is kept at most
// this long after it was first stored, however often its header is acted on
// again; a later need fetches it again (stage 2C task 9, fix round 1).
const MaxSolicitedBodyLifetime = 3 * SolicitedBodyWindow

// maxVerifiedAheadBodies bounds verifiedAheadBodies: one batch.
func maxVerifiedAheadBodies() int { return MaxBatchBodies() }

var heightMutex sync.RWMutex

// BlockMutex serializes block work and tip views. A view may finish if it
// already holds the mutex when a blocking caller arrives.
var BlockMutex blockMutex

type blockMutex struct {
	lockrank.BlockMutex
	waiting atomic.Int64
}

func (m *blockMutex) Lock() {
	m.waiting.Add(1)
	defer m.waiting.Add(-1)
	m.BlockMutex.Lock()
}

// TryLockForView prevents new RPC views from overtaking a queued Lock.
// Check again after taking the mutex: another view could have finished and
// a writer arrived since the first check.
func (m *blockMutex) TryLockForView() bool {
	if m.waiting.Load() != 0 || !m.TryLock() {
		return false
	}
	if m.waiting.Load() != 0 {
		m.Unlock()
		return false
	}
	return true
}

// Waiting reports whether a Lock is queued.
func (m *blockMutex) Waiting() bool { return m.waiting.Load() != 0 }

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
//
// bodies are the transaction hashes the verified headers list (at most
// maxVerifiedAheadBodies are kept): the bodies whose arrival renews it.
//
// requestAt is when the request these headers answer was made: re-arming
// the record ends a running catch-up grace only for a request made at or
// after the grace opened (stage 3B ruling R16) - a late answer to an earlier
// request may show a chain the network has since extended.
func SetVerifiedAhead(requestAt time.Time, h int64, until time.Time, bodies ...Hash) {
	SetVerifiedAheadOf(0, Hash{}, requestAt, h, until, bodies...)
}

// SetVerifiedAheadOf is SetVerifiedAhead for headers the first of which, of
// block first, delegated account producer made. A refused record keeps its own
// producer and block.
func SetVerifiedAheadOf(producer int, first Hash, requestAt time.Time, h int64, until time.Time, bodies ...Hash) {
	heightMutex.Lock()
	defer heightMutex.Unlock()
	if h <= height {
		return
	}
	if h <= verifiedAhead && height <= verifiedAheadArmedAt {
		return
	}
	verifiedAhead, verifiedAheadUntil, verifiedAheadArmedAt = h, until, height
	verifiedAheadOf, verifiedAheadFirst = producer, first
	verifiedAheadBodyCeiling = verifiedAheadClock().Add(VerifiedBodyFetchLimit)
	limit := maxVerifiedAheadBodies()
	verifiedAheadBodies = make(map[Hash]struct{}, min(len(bodies), limit))
	for _, b := range bodies {
		if len(verifiedAheadBodies) >= limit {
			break
		}
		verifiedAheadBodies[b] = struct{}{}
	}
	// New verified headers are the answer the catch-up grace waited for -
	// when they answer a request made since it opened.
	if !requestAt.Before(catchUpGraceStart) {
		catchUpGraceUntil, catchUpGraceStart = time.Time{}, time.Time{}
	}
}

// VerifiedAheadNow is the record's clock: callers compute SetVerifiedAhead's
// until from it.
func VerifiedAheadNow() time.Time {
	heightMutex.RLock()
	defer heightMutex.RUnlock()
	return verifiedAheadClock()
}

// SetVerifiedAheadClockForTest replaces the record's clock and returns the
// function that restores it. For tests only.
func SetVerifiedAheadClockForTest(now func() time.Time) (restore func()) {
	heightMutex.Lock()
	defer heightMutex.Unlock()
	saved := verifiedAheadClock
	verifiedAheadClock = now
	return func() {
		heightMutex.Lock()
		defer heightMutex.Unlock()
		verifiedAheadClock = saved
	}
}

// RenewVerifiedAhead extends a live record to VerifiedAheadTTL from now: the
// node applied a block of the verified batch. That also restarts the
// body-only ceiling (VerifiedBodyFetchLimit). A lapsed or reached record is
// not revived.
func RenewVerifiedAhead() {
	heightMutex.Lock()
	defer heightMutex.Unlock()
	if liveVerifiedAhead() > 0 {
		now := verifiedAheadClock()
		verifiedAheadUntil = now.Add(VerifiedAheadTTL)
		verifiedAheadBodyCeiling = now.Add(VerifiedBodyFetchLimit)
	} else {
		verifiedAheadBodies = nil
	}
}

// RenewVerifiedAheadForBody renews a live record when a body the node stored
// is one its verified headers list - progress on them - to VerifiedAheadTTL
// from now, but never past the body-only ceiling (verifiedAheadBodyCeiling).
// A body for any other hash, even a requested one (a header that is merely
// signed, not verified ahead, also fills the request set), renews nothing.
// It reports whether it renewed.
func RenewVerifiedAheadForBody(hash Hash) bool {
	heightMutex.Lock()
	defer heightMutex.Unlock()
	if liveVerifiedAhead() == 0 {
		verifiedAheadBodies = nil
		return false
	}
	if _, ok := verifiedAheadBodies[hash]; !ok {
		return false
	}
	delete(verifiedAheadBodies, hash)
	until := verifiedAheadClock().Add(VerifiedAheadTTL)
	if until.After(verifiedAheadBodyCeiling) {
		until = verifiedAheadBodyCeiling
	}
	if until.After(verifiedAheadUntil) {
		verifiedAheadUntil = until
	}
	return true
}

// StartCatchUpGrace opens the catch-up grace (CatchUpGrace, see
// catchUpGraceUntil) once a verified batch served by peer brought our height
// to the record's top - only for a record that made the node behind when it
// was set (more than SyncedTolerance above our height then), and only once
// per record. It reports whether the grace started.
func StartCatchUpGrace(peer [4]byte) bool {
	heightMutex.Lock()
	defer heightMutex.Unlock()
	now := verifiedAheadClock()
	if verifiedAhead == 0 || height < verifiedAhead || !now.Before(verifiedAheadUntil) ||
		verifiedAhead-verifiedAheadArmedAt <= SyncedTolerance {
		return false
	}
	verifiedAheadUntil = time.Time{} // spent: one grace per record
	verifiedAheadBodies = nil
	catchUpGraceUntil, catchUpGraceStart, catchUpGracePeer = now.Add(CatchUpGrace), now, peer
	return true
}

// EndCatchUpGraceAnswering ends a live catch-up grace when peer is the one it
// waits for and has answered a header request made at requestAt with nothing
// above our height (an empty sh, or headers that stop at or below it) - only
// if that request was made at or after the grace opened (stage 3B design
// section 5 item 3, ruling R16: every answer that ends the grace). An answer
// matched to an earlier request, made before the grace or during a previous
// one, may be stale or delayed and leaves the grace running. Compared under
// heightMutex, so a grace re-armed meanwhile is judged on its own start. It
// reports whether it ended one.
func EndCatchUpGraceAnswering(peer [4]byte, requestAt time.Time) bool {
	heightMutex.Lock()
	defer heightMutex.Unlock()
	if !liveCatchUpGrace() || peer != catchUpGracePeer || requestAt.Before(catchUpGraceStart) {
		return false
	}
	catchUpGraceUntil, catchUpGraceStart = time.Time{}, time.Time{}
	return true
}

// CatchUpGraceStartFor returns the start of a live catch-up grace that waits
// for peer, and whether there is one. It only guides which of peer's request
// records an answer is matched to (a record made inside the grace is
// preferred, so an honest answer to the grace's own request is not matched to
// an older twin); whether the answer ends the grace is decided atomically by
// EndCatchUpGraceAnswering / SetVerifiedAhead, so a grace re-armed after this
// read is never ended by it.
func CatchUpGraceStartFor(peer [4]byte) (time.Time, bool) {
	heightMutex.RLock()
	defer heightMutex.RUnlock()
	if !liveCatchUpGrace() || peer != catchUpGracePeer {
		return time.Time{}, false
	}
	return catchUpGraceStart, true
}

// liveCatchUpGrace reports a running catch-up grace; caller holds heightMutex.
func liveCatchUpGrace() bool {
	return verifiedAheadClock().Before(catchUpGraceUntil)
}

// VerifiedAhead returns the live verified-ahead height (see verifiedAhead),
// or 0 when there is none: never set, lapsed, or reached by our height.
func VerifiedAhead() int64 {
	heightMutex.RLock()
	defer heightMutex.RUnlock()
	return liveVerifiedAhead()
}

// VerifiedAheadOf is the delegated account whose header the live record starts
// with (0 when unknown), that header's block, and whether a record is live.
func VerifiedAheadOf() (producer int, first Hash, live bool) {
	heightMutex.RLock()
	defer heightMutex.RUnlock()
	if liveVerifiedAhead() == 0 {
		return 0, Hash{}, false
	}
	return verifiedAheadOf, verifiedAheadFirst, true
}

// liveVerifiedAhead is VerifiedAhead for a caller holding heightMutex.
func liveVerifiedAhead() int64 {
	if verifiedAhead <= height || !verifiedAheadClock().Before(verifiedAheadUntil) {
		return 0
	}
	return verifiedAhead
}

// ExpireVerifiedAhead ends the verified-ahead record and the catch-up grace
// now, as their own time would, if the record is of delegated account producer:
// its headers lead to a block that does not apply (services.NoteFruitless).
// Another producer's record stays - it is proof of its own that this node is
// behind (audit 2026-12-28 AUD-01) - and so does one more than SyncedTolerance
// above our height, which services.PassOver never hides either. What the record
// remembers stays, so the same headers do not arm it again while our height
// stands still.
func ExpireVerifiedAhead(producer int) {
	heightMutex.Lock()
	defer heightMutex.Unlock()
	if producer != verifiedAheadOf || verifiedAhead > height+SyncedTolerance {
		return
	}
	verifiedAheadUntil, verifiedAheadBodyCeiling = time.Time{}, time.Time{}
	catchUpGraceUntil, catchUpGraceStart = time.Time{}, time.Time{}
}

// ClearVerifiedAhead forgets the verified-ahead record, refusal memory
// included. For tests, which share this process-wide state.
func ClearVerifiedAhead() {
	heightMutex.Lock()
	defer heightMutex.Unlock()
	verifiedAhead, verifiedAheadUntil, verifiedAheadArmedAt = 0, time.Time{}, 0
	verifiedAheadOf, verifiedAheadFirst = 0, Hash{}
	verifiedAheadBodies, verifiedAheadBodyCeiling = nil, time.Time{}
	catchUpGraceUntil, catchUpGraceStart, catchUpGracePeer = time.Time{}, time.Time{}, [4]byte{}
}

// IsBehindNetwork reports whether this node is too far behind the network to act
// as a block producer. It is the single source of truth for that question; block
// production, nonce emission and the IsSyncing flag derive from it.
//
// It gates only on evidence a peer cannot fake (audit 2026-12-05 NETWORK-01):
// headers this node verified above its tip (VerifiedAhead), the catch-up grace
// after applying such headers up to their top (StartCatchUpGrace), and the
// operator's explicit HEIGHT_OF_NETWORK while the local height is below it.
// Peers' height
// claims are NOT consulted: they drive syncTarget and the header requests, so a
// lone, lying or NAT-collapsed peer - or any number of them - can make this
// node ASK for headers but never STOP PRODUCING. A node really behind stops as
// soon as the first header batch from an honest peer verifies (a few seconds
// after its 'hi'), and cold start below HEIGHT_OF_NETWORK stops at once.
func IsBehindNetwork() bool {
	heightMutex.RLock()
	defer heightMutex.RUnlock()
	if liveCatchUpGrace() {
		return true
	}
	target := liveVerifiedAhead()
	if CurrentHeightOfNetwork > height && CurrentHeightOfNetwork > target {
		target = CurrentHeightOfNetwork
	}
	return target-height > SyncedTolerance
}
