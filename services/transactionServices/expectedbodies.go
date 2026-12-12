package transactionServices

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Expected transaction bodies (audit 2026-12-04, H5).
//
// A bx answer is stored only for a hash this node asked for with a bt request.
// Without the set any peer could push unsolicited, individually valid bodies
// into the pool database. The set is keyed by hash alone: escalated requests go
// to other peers, so the answer may come from any of them.
//
// Live recovery (AUD-FINAL I2) keeps its own set: the hashes a live block
// lacks, asked for with st and answered as tx. The sync set is cleared
// whenever a sync round finds nothing missing, which on a synced node is most
// rounds; sharing it would forget the live requests before their answers came.
const expectedBodyForget = common.SolicitedBodyWindow

// expectedPruneInterval is how often expectFor walks a set to drop expired
// entries: at most once a second, so a sync batch's 20 run headers walk it
// once, not once each, under the lock every bx answer takes (REV5-12).
// Readers judge an entry's age themselves (lookup, take), and expectFor
// treats an expired entry it meets as absent, so an expired entry only
// holds room under the cap until the next walk.
const expectedPruneInterval = time.Second

type expectedSet struct {
	mu sync.Mutex
	m  map[[common.HashLength]byte]time.Time
	// payers (the run set only): the delegated accounts whose verified run
	// headers list each expected hash (NETWORK-02, ListRunBodies); a body
	// is charged to one of them when bx stores it.
	payers map[[common.HashLength]byte]runPayers
	// pruned is when expectFor last walked the set; walked counts the
	// entries its walks visited (tests).
	pruned time.Time
	walked int
}

// runPayers is a set of delegated accounts 0..255, and whether a
// configured server's batch listed the hash (floor, NETWORK-02).
type runPayers struct {
	ids   [4]uint64
	floor bool
}

func (p *runPayers) add(id int) {
	if id >= 0 && id < 256 {
		p.ids[id/64] |= 1 << (id % 64)
	}
}

// list is the accounts in ascending order.
func (p runPayers) list() []int {
	var ids []int
	for id := 0; id < 256; id++ {
		if p.ids[id/64]&(1<<(id%64)) != 0 {
			ids = append(ids, id)
		}
	}
	return ids
}

// expectationCap is the run set's bound for a new hash: one batch of full
// blocks, and one more - the floor - for a configured server's batch
// (NETWORK-02), which other runs filling the shared part cannot refuse.
// The live set takes the shared part only.
func expectationCap(floor bool) int {
	if floor {
		return 2 * common.MaxBatchBodies()
	}
	return common.MaxBatchBodies()
}

// unlistedRunPayer is the account an expectation no run header was listed
// for is charged to (0: no producer's id). Every request path lists its
// hashes first (ListRunBodies); a hash expected without a listing - a
// listing the full set refused, expected moments later - shares this one
// account's bound rather than being stored uncharged.
const unlistedRunPayer = 0

var (
	expectedBodies = &expectedSet{m: map[[common.HashLength]byte]time.Time{}, // bt -> bx
		payers: map[[common.HashLength]byte]runPayers{}}
	liveBodies        = &expectedSet{m: map[[common.HashLength]byte]time.Time{}} // st -> tx
	expectedBodiesNow = time.Now                                                 // injectable clock for tests
	unsolicitedBodies uint64
)

// expect records the hashes and returns those it took: a hash already
// expected is renewed, a new one is taken only while the set holds fewer
// than common.MaxBatchBodies() (stage 2C task 9). A full set refuses new
// hashes rather than forget ones in flight; the caller does not ask for what
// was refused, and asks again on a later round.
func (s *expectedSet) expect(hashes [][]byte) [][]byte { return s.expectFor(-1, false, hashes) }

// expectFor is expect that also lists payer (>= 0) for every hash it took;
// floor: for a configured server's batch, within expectationCap(true).
func (s *expectedSet) expectFor(payer int, floor bool, hashes [][]byte) [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s == liveBodies && liveHeight != common.GetHeight() {
		resetLiveLocked(common.GetHeight())
	}
	now := expectedBodiesNow()
	if since := now.Sub(s.pruned); since >= expectedPruneInterval || since < 0 { // a clock stepped back walks too
		s.pruned = now
		s.walked += len(s.m)
		for k, at := range s.m {
			if now.Sub(at) > expectedBodyForget {
				delete(s.m, k)
				delete(s.payers, k)
			}
		}
	}
	limit := expectationCap(floor)
	taken := make([][]byte, 0, len(hashes))
	for _, h := range hashes {
		if len(h) != common.HashLength {
			continue
		}
		var k [common.HashLength]byte
		copy(k[:], h)
		at, ok := s.m[k]
		if ok && now.Sub(at) > expectedBodyForget {
			// Expired since the last walk: a new expectation.
			delete(s.m, k)
			delete(s.payers, k)
			ok = false
		}
		if !ok && len(s.m) >= limit {
			continue
		}
		s.m[k] = now
		if s.payers != nil && payer >= 0 {
			p := s.payers[k]
			p.add(payer)
			p.floor = p.floor || floor
			s.payers[k] = p
		}
		taken = append(taken, h)
		if s == liveBodies {
			if e := liveEntries[liveTracked]; e != nil {
				e.hashes[k] = struct{}{}
			}
		}
	}
	return taken
}

// lookup reports whether h was requested and not yet forgotten; with consume
// it also removes the expectation.
func (s *expectedSet) lookup(h []byte, consume bool) bool {
	if len(h) != common.HashLength {
		return false
	}
	var k [common.HashLength]byte
	copy(k[:], h)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s == liveBodies && liveHeight != common.GetHeight() {
		resetLiveLocked(common.GetHeight())
		return false
	}
	at, ok := s.m[k]
	if !ok {
		return false
	}
	if consume {
		delete(s.m, k)
		delete(s.payers, k)
	}
	return expectedBodiesNow().Sub(at) <= expectedBodyForget
}

func (s *expectedSet) forget(hashes [][]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range hashes {
		if len(h) == common.HashLength {
			delete(s.m, [common.HashLength]byte(h))
			delete(s.payers, [common.HashLength]byte(h))
		}
	}
}

func (s *expectedSet) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.m {
		delete(s.m, k)
	}
	clear(s.payers)
	s.pruned = time.Time{}
	if s == liveBodies {
		clear(liveEntries)
		liveTracked = -1
	}
}

// ExpectTxBodies records that the bodies of these hashes were requested (bt)
// for a verified run of headers (or a fully verified block). It returns the
// hashes it took: only those may be asked for (the set is capped, see
// expect). Fallback headers use ExpectFallbackBodies, never this set.
func ExpectTxBodies(hashes [][]byte) [][]byte { return expectedBodies.expect(hashes) }

// ListRunBodies is ExpectTxBodies for the missing hashes of a verified run
// header (or a fully verified block) produced for delegated account payer:
// payer is listed for each hash taken, and bx charges the body to the first
// listed account with room (NETWORK-02, transactionsPool.StoreRunBody).
// floor: the batch's server is a configured source - the set, the bytes
// and the provisional marks keep a floor of one batch for such hashes.
// Called before the hashes are requested.
func ListRunBodies(payer int, floor bool, hashes [][]byte) [][]byte {
	return expectedBodies.expectFor(payer, floor, hashes)
}

// RunBodyFloor reports whether the run expectation of h was listed for a
// configured server's batch (ListRunBodies with floor).
func RunBodyFloor(h []byte) bool {
	if len(h) != common.HashLength {
		return false
	}
	expectedBodies.mu.Lock()
	defer expectedBodies.mu.Unlock()
	return expectedBodies.payers[[common.HashLength]byte(h)].floor
}

// RunPayersForTest is the accounts listed for the run expectation of h.
func RunPayersForTest(h []byte) []int {
	if len(h) != common.HashLength {
		return nil
	}
	expectedBodies.mu.Lock()
	defer expectedBodies.mu.Unlock()
	return expectedBodies.payers[[common.HashLength]byte(h)].list()
}

// ForgetExpectedTxBodies drops the run expectations of these hashes (a sync
// batch that lists them found nothing missing).
func ForgetExpectedTxBodies(hashes [][]byte) { expectedBodies.forget(hashes) }

// BodyExpected reports whether a bt request for h still awaits its answer:
// in the verified-run set or in a connected source's fallback slot.
func BodyExpected(h []byte) bool {
	if expectedBodies.lookup(h, false) {
		return true
	}
	return len(fallbackBodies.payersListing(h)) > 0
}

// RunBodyExpected reports whether h is in the verified-run set alone.
// Decisions about the run's bookkeeping use this, never BodyExpected:
// fallback slots - which any eligible producer fills - must not keep run
// entries alive (stage 2C task 9, fix round 2).
func RunBodyExpected(h []byte) bool { return expectedBodies.lookup(h, false) }

// RenewSolicitedBodies gives the solicited bodies among hashes a new
// window, within their lifetime (stage 2C task 9): the sync handler calls it
// for the transaction lists of the headers it expects bodies for - the
// verified run and the h+1 header that holds the sender's fallback slot -
// so a body stays while its batch is still being fetched. Hashes that are
// not solicited bodies are left alone.
func RenewSolicitedBodies(hashes []common.Hash) {
	transactionsPool.PoolsTx.RenewSolicitedBodies(hashes, expectedBodiesNow(), false)
}

// RenewRunBodies is RenewSolicitedBodies for the headers of the verified
// run, which take the bodies over: a replaced fallback slot no longer ends
// their windows.
func RenewRunBodies(hashes []common.Hash) {
	transactionsPool.PoolsTx.RenewSolicitedBodies(hashes, expectedBodiesNow(), true)
}

// SetBodyClockForTest replaces the expectation clock (which also dates the
// windows of solicited bodies) and returns the restore.
func SetBodyClockForTest(now func() time.Time) func() {
	saved := expectedBodiesNow
	expectedBodiesNow = now
	return func() { expectedBodiesNow = saved }
}

// takeExpectedBody reports whether the hash was requested with bt (and not
// yet forgotten), and consumes a run expectation. A fallback slot's hashes
// stay expected while the slot stands: the slot is its source's one header.
// listing is non-empty when only fallback slots expected it: every standing
// slot listing it, the payers that may be charged for it (R4-NETWORK-01).
// payers is non-empty when the run expected it: the accounts its run
// headers list it for, ascending (unlistedRunPayer when none; NETWORK-02),
// and floor whether a configured server's batch listed it.
// rearm puts a consumed run expectation back with the time it was taken at
// and its payers, for a body that was not stored (AUD5-3A-7: bad by itself,
// or the provisional set or the payers' bytes full), so the honest answer is
// still taken and the expectation's lifetime is not renewed by bad answers.
// A fallback slot's expectation was not consumed (the slot keeps its
// header): its rearm does nothing.
func takeExpectedBody(h []byte) (ok bool, listing []transactionsPool.FallbackPayer, payers []int, floor bool, rearm func()) {
	if at, p, taken := expectedBodies.take(h); taken {
		payers = p.list()
		if len(payers) == 0 {
			payers = []int{unlistedRunPayer}
		}
		return true, nil, payers, p.floor, func() { expectedBodies.restore(h, at, p) }
	}
	listing = fallbackBodies.payersListing(h)
	return len(listing) > 0, listing, nil, false, func() {}
}

// take consumes the expectation of h and returns when it was recorded and
// its payers; false when h is not expected (or forgotten).
func (s *expectedSet) take(h []byte) (time.Time, runPayers, bool) {
	if len(h) != common.HashLength {
		return time.Time{}, runPayers{}, false
	}
	k := [common.HashLength]byte(h)
	s.mu.Lock()
	defer s.mu.Unlock()
	at, ok := s.m[k]
	if !ok {
		return time.Time{}, runPayers{}, false
	}
	p := s.payers[k]
	delete(s.m, k)
	delete(s.payers, k)
	return at, p, expectedBodiesNow().Sub(at) <= expectedBodyForget
}

// restore puts back an expectation take consumed, with its time and payers,
// within the set's cap (expectationCap of its floor); a newer expectation of
// h stays.
func (s *expectedSet) restore(h []byte, at time.Time, p runPayers) {
	if len(h) != common.HashLength {
		return
	}
	k := [common.HashLength]byte(h)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.m[k]; ok || len(s.m) >= expectationCap(p.floor) {
		return
	}
	s.m[k] = at
	if s.payers != nil && p != (runPayers{}) {
		s.payers[k] = p
	}
}

// maxProvisionalSlotBodies is the fallback slots' share of the provisional
// sync bodies (AUD5-3A-7 fix round 1, transactionsPool.StoreProvisionalBody):
// one header per fallback slot, maxFallbackClocks() x MaxTransactionsPerBlock
// = 280 x 5000 = 1,400,000 at today's values. The verified run has its own,
// reserved share, which slot traffic cannot fill: transactionsPool.
// ProvisionalRunShare() = common.MaxBatchBodies() = 105,000 per delegated
// account, 3 of them in all and one more for a configured server's batch
// (NETWORK-02). A body that finds its share full is not stored and its
// expectation is put back (ruling R6). A variable for tests.
var maxProvisionalSlotBodies = func() int {
	return maxFallbackClocks() * int(common.MaxTransactionsPerBlock)
}

// maxProvisionalBodies is the whole bound: both shares, 1,820,000 at today's
// values.
func maxProvisionalBodies() int {
	return 4*transactionsPool.ProvisionalRunShare() + maxProvisionalSlotBodies()
}

// ClearExpectedTxBodies forgets every bt expectation, run and fallback. Live
// st expectations are not the sync round's to forget.
func ClearExpectedTxBodies() { expectedBodies.clear(); fallbackBodies.clear() }

// expectLiveBodies records the hashes of an st request; liveExpected peeks
// and takeLiveExpected consumes.
func expectLiveBodies(hashes [][]byte) [][]byte { return liveBodies.expect(hashes) }
func liveExpected(h []byte) bool                { return liveBodies.lookup(h, false) }
func takeLiveExpected(h []byte) bool            { return liveBodies.lookup(h, true) }

// Live candidates (R4-NETWORK-04): the st expectations are kept per
// producing delegated account at the current height - one entry, the block
// it tracked last and the hashes asked for it. A new block of the same
// account (one producer's variants) replaces its entry and forgets the
// hashes no other entry lists; another account's block leaves it alone
// (binding the whole set to one candidate let any later candidate at the
// height drop an honest block's expectations). Only blocks that passed the
// live producer facts and the exact lottery are tracked, so the set holds
// at most one entry per eligible account holding a winning second at the
// height. A height change clears everything; the MaxBatchBodies cap of the
// set is unchanged. Protected by liveBodies.mu.
type liveEntry struct {
	hash   common.Hash
	hashes map[[common.HashLength]byte]struct{}
}

var (
	liveHeight  int64
	liveEntries = map[int]*liveEntry{}
	liveTracked = -1 // the account whose block was tracked last: expect records on it
)

// resetLiveLocked empties the live set for height h.
func resetLiveLocked(h int64) {
	clear(liveBodies.m)
	clear(liveEntries)
	liveTracked = -1
	liveHeight = h
}

// dropLiveEntryLocked removes id's entry and forgets its hashes no other
// entry lists.
func dropLiveEntryLocked(id int) {
	e := liveEntries[id]
	if e == nil {
		return
	}
	delete(liveEntries, id)
	for k := range e.hashes {
		listed := false
		for _, o := range liveEntries {
			if _, ok := o.hashes[k]; ok {
				listed = true
				break
			}
		}
		if !listed {
			delete(liveBodies.m, k)
		}
	}
}

// TrackLiveCandidate makes hash the live candidate of delegated account id:
// the st requests that follow are recorded on its entry.
func TrackLiveCandidate(id int, hash common.Hash) {
	liveBodies.mu.Lock()
	defer liveBodies.mu.Unlock()
	if liveHeight != common.GetHeight() {
		resetLiveLocked(common.GetHeight())
	}
	if e := liveEntries[id]; e == nil || e.hash != hash {
		dropLiveEntryLocked(id)
		liveEntries[id] = &liveEntry{hash: hash, hashes: map[[common.HashLength]byte]struct{}{}}
	}
	liveTracked = id
}

// DiscardLiveCandidate drops the entry tracking hash (its block is applied
// or refused), keeping the hashes another entry lists.
func DiscardLiveCandidate(hash common.Hash) {
	liveBodies.mu.Lock()
	defer liveBodies.mu.Unlock()
	for id, e := range liveEntries {
		if e.hash == hash {
			dropLiveEntryLocked(id)
		}
	}
}
func clearLiveExpected() { liveBodies.clear() }

// TakeExpectedForTest exposes takeExpected to other packages' tests.
func TakeExpectedForTest(h []byte) bool { return takeExpected(h) }

// takeExpected is takeExpectedBody without the payers.
func takeExpected(h []byte) bool {
	ok, _, _, _, _ := takeExpectedBody(h)
	return ok
}

// Fallback slots (stage 2C task 9, fix rounds 1-2). The header right above
// our tip is requested on its signature, link and producer alone (the stall
// fallback, R2-NETWORK-04), so any eligible producer can make one. Its expectations are kept apart from
// the capped verified-run set, per SOURCE IP address (all node ids and
// connections behind one IP share it - node ids are free to mint, and one IP
// may hold several connections; WHITELIST_IP sources too, since a slot is a
// limit, not a penalty), of a connected sync peer: one header at a time,
// at most MaxTransactionsPerBlock hashes (the list rule). A new fallback
// header from the same source replaces the slot, and the stored bodies of
// the old header that were stored for this slot and claimed by nothing
// since (no run header, no live request, no other slot) have their sweep
// window ended; a slot of a source that is no longer connected is dropped
// alike. So fallback headers can never refuse or evict the run's hashes,
// and what they make a node store is one standing header per source IP
// (plus the replaced ones until the next sweep; see fallbackReplaceInterval).
type fallbackSlot struct {
	hashes map[[common.HashLength]byte]struct{}
	list   []common.Hash
	at     time.Time
	payer  int // the header producer's delegated account (R4-NETWORK-01)
}

// FallbackTip is our tip a fallback header extends: its height and hash
// (fix round 4 - a different block of ours at the same height is a new tip).
type FallbackTip struct {
	Height int64
	Hash   common.Hash
}

// replaceClock is a source IP's replacement record: the header it was last
// given, on which tip of ours, and since when. It is the IP's, not the
// slot's - it outlives a dropped slot, so a reconnect does not reset it
// (fix round 4).
type replaceClock struct {
	header common.Hash
	tip    FallbackTip
	since  time.Time
}

// maxFallbackClocks caps the replacement records of sources that reached us:
// one per source IP that holds a slot or was given a header within
// fallbackReplaceInterval. Slots are at most one per source IP with a sync
// connection - MaxInboundConnectionsPerTopic (64) inbound IPs plus our
// outbound peers (common.MaxPeersConnected) - so four times that leaves room
// for reconnect churn; a new source IP beyond it is given no slot until
// records expire (no penalty, sync retries). Read when used: genesis sets
// MaxPeersConnected after package initialisation (task 9 c). Sources the
// operator chose (operatorChosenSource) are exempt (task 9 a), so the cap
// cannot lock out the peers the node relies on; their records stand beside
// it, bounded by our outbound peers plus WHITELIST_IP plus the CLI peers.
func maxFallbackClocks() int {
	return 4 * (common.MaxInboundConnectionsPerTopic + common.MaxPeersConnected)
}

type fallbackSet struct {
	mu     sync.Mutex
	slots  map[[4]byte]*fallbackSlot
	clocks map[[4]byte]replaceClock
}

var (
	fallbackBodies = &fallbackSet{slots: map[[4]byte]*fallbackSlot{}, clocks: map[[4]byte]replaceClock{}}
	// syncPeerConnected reports whether source IP ip holds a sync connection.
	syncPeerConnected = func(ip [4]byte) bool { return tcpip.IsTransportConnected(tcpip.SyncTopic, ip) }
	// operatorChosenSource reports whether source IP ip is one the operator
	// chose (whitelisted, a CLI peer, an outbound sync peer): exempt from the
	// record cap.
	operatorChosenSource = func(ip [4]byte) bool { return tcpip.IsOperatorChosenSource(tcpip.SyncTopic, ip) }
)

// sourceIP is the transport IP behind a peer key (a node's handle or an IP).
func sourceIP(peer [4]byte) [4]byte {
	if ip, ok := tcpip.RealIPForHandle(peer); ok {
		return ip
	}
	return peer
}

// endedSlot is a slot dropped or replaced: its source and the hashes whose
// windows may end.
type endedSlot struct {
	ip     [4]byte
	hashes []common.Hash
}

// liveLocked reports whether the slot of ip still stands, dropping it (and
// returning its hashes to end) when it lapsed or its source left.
func (f *fallbackSet) liveLocked(ip [4]byte, sl *fallbackSlot, now time.Time) (bool, []endedSlot) {
	if now.Sub(sl.at) <= expectedBodyForget && syncPeerConnected(ip) {
		return true, nil
	}
	delete(f.slots, ip)
	return false, []endedSlot{{ip: ip, hashes: sl.list}}
}

// heldLocked reports whether h is in a standing slot other than skip's.
func (f *fallbackSet) heldLocked(h [common.HashLength]byte, skip [4]byte) bool {
	for p, sl := range f.slots {
		if p == skip {
			continue
		}
		if _, ok := sl.hashes[h]; ok {
			return true
		}
	}
	return false
}

// endUnheld ends the sweep windows of the dropped slots' bodies that no
// slot, run or live expectation holds any more; the pool ends only those
// stored for that very slot and unclaimed since. The caller holds no lock.
func (f *fallbackSet) endUnheld(dropped []endedSlot, now time.Time) {
	for _, d := range dropped {
		if len(d.hashes) == 0 {
			continue
		}
		ended := make([]common.Hash, 0, len(d.hashes))
		f.mu.Lock()
		for _, h := range d.hashes {
			if !f.heldLocked(h, [4]byte{}) && !expectedBodies.lookup(h.GetBytes(), false) && !liveExpected(h.GetBytes()) {
				ended = append(ended, h)
			}
		}
		f.mu.Unlock()
		transactionsPool.PoolsTx.EndSolicitedWindows(ended, now, d.ip)
	}
}

// FallbackRefusal is the outcome of a fallback header's registration.
type FallbackRefusal int

const (
	FallbackTaken         FallbackRefusal = iota // the slot serves the header
	FallbackNotConnected                         // its source holds no sync connection
	FallbackTooEarly                             // a different header on our unchanged tip within fallbackReplaceInterval
	FallbackWindowExpired                        // same header exhausted its retention window
	FallbackRecordsFull                          // a new source while maxFallbackClocks records stand
)

func (r FallbackRefusal) String() string {
	switch r {
	case FallbackTaken:
		return "taken"
	case FallbackNotConnected:
		return "no sync connection from its source"
	case FallbackTooEarly:
		return "its slot holds another header on our unchanged tip for 15 s"
	case FallbackWindowExpired:
		return "the header exhausted its fallback window"
	case FallbackRecordsFull:
		return fmt.Sprintf("the fallback record cap (%d source IPs) is full", maxFallbackClocks())
	}
	return "unknown"
}

// register gives the slot of peer's source IP to the header listing hashes,
// replacing the header it held. It refuses a source with no sync
// connection, a different header within fallbackReplaceInterval on our
// unchanged tip, and a new source IP the operator did not choose while
// maxFallbackClocks records stand.
func (f *fallbackSet) register(peer [4]byte, header common.Hash, tip FallbackTip, payer int, hashes []common.Hash) FallbackRefusal {
	ip := sourceIP(peer)
	now := expectedBodiesNow()
	if len(hashes) > int(common.MaxTransactionsPerBlock) {
		hashes = hashes[:common.MaxTransactionsPerBlock]
	}
	var dropped []endedSlot
	f.mu.Lock()
	for p, sl := range f.slots {
		if p != ip {
			_, gone := f.liveLocked(p, sl, now)
			dropped = append(dropped, gone...)
		}
	}
	if !syncPeerConnected(ip) {
		if sl, ok := f.slots[ip]; ok {
			delete(f.slots, ip)
			dropped = append(dropped, endedSlot{ip: ip, hashes: sl.list})
		}
		f.mu.Unlock()
		f.endUnheld(dropped, now)
		return FallbackNotConnected
	}
	// The replacement rule (fix rounds 3-4), on the IP's record, which
	// outlives the slot: the same header is a renewal; a different one on
	// our unchanged tip waits fallbackReplaceInterval; a new tip of ours,
	// or no record (empty slot, or expired), lets it in at once.
	for p, c := range f.clocks {
		if _, standing := f.slots[p]; !standing && now.Sub(c.since) >= fallbackReplaceInterval && (!syncPeerConnected(p) || c.tip != tip) {
			delete(f.clocks, p)
		}
	}
	since := now
	if c, ok := f.clocks[ip]; ok {
		switch {
		case c.tip == tip && c.header == header && now.Sub(c.since) >= expectedBodyForget:
			if sl := f.slots[ip]; sl != nil {
				delete(f.slots, ip)
				dropped = append(dropped, endedSlot{ip: ip, hashes: sl.list})
			}
			f.mu.Unlock()
			f.endUnheld(dropped, now)
			return FallbackWindowExpired
		case c.tip == tip && c.header == header:
			since = c.since // a renewal: the replacement clock runs on
		case c.tip == tip && now.Sub(c.since) < fallbackReplaceInterval:
			// A different header on our unchanged tip, too early: ignored,
			// the slot's expectations stay (no penalty).
			f.mu.Unlock()
			f.endUnheld(dropped, now)
			return FallbackTooEarly
		}
	} else if len(f.clocks) >= maxFallbackClocks() && !operatorChosenSource(ip) {
		f.mu.Unlock()
		f.endUnheld(dropped, now)
		return FallbackRecordsFull
	}
	f.clocks[ip] = replaceClock{header: header, tip: tip, since: since}
	nsl := &fallbackSlot{hashes: make(map[[common.HashLength]byte]struct{}, len(hashes)),
		list: append([]common.Hash(nil), hashes...), at: since, payer: payer}
	for _, h := range hashes {
		nsl.hashes[[common.HashLength]byte(h)] = struct{}{}
	}
	if old, ok := f.slots[ip]; ok {
		gone := endedSlot{ip: ip}
		for _, h := range old.list {
			if _, still := nsl.hashes[[common.HashLength]byte(h)]; !still {
				gone.hashes = append(gone.hashes, h)
			}
		}
		dropped = append(dropped, gone)
	}
	f.slots[ip] = nsl
	f.mu.Unlock()
	f.endUnheld(dropped, now)
	return FallbackTaken
}

// payersListing is every standing slot that expects h - its payer and
// source IP - by ascending payer, then IP: any of them may be charged for
// the body (R4-NETWORK-01).
func (f *fallbackSet) payersListing(h []byte) []transactionsPool.FallbackPayer {
	if len(h) != common.HashLength {
		return nil
	}
	k := [common.HashLength]byte(h)
	now := expectedBodiesNow()
	var dropped []endedSlot
	var listing []transactionsPool.FallbackPayer
	f.mu.Lock()
	for p, sl := range f.slots {
		if _, ok := sl.hashes[k]; !ok {
			continue
		}
		live, gone := f.liveLocked(p, sl, now)
		dropped = append(dropped, gone...)
		if live {
			listing = append(listing, transactionsPool.FallbackPayer{Payer: sl.payer, Slot: p})
		}
	}
	f.mu.Unlock()
	f.endUnheld(dropped, now)
	slices.SortFunc(listing, func(a, b transactionsPool.FallbackPayer) int {
		if a.Payer != b.Payer {
			return cmp.Compare(a.Payer, b.Payer)
		}
		return bytes.Compare(a.Slot[:], b.Slot[:])
	})
	return listing
}

func (f *fallbackSet) count() int {
	now := expectedBodiesNow()
	var dropped []endedSlot
	f.mu.Lock()
	for p, sl := range f.slots {
		_, gone := f.liveLocked(p, sl, now)
		dropped = append(dropped, gone...)
	}
	n := len(f.slots)
	f.mu.Unlock()
	f.endUnheld(dropped, now)
	return n
}

func (f *fallbackSet) clear() {
	f.mu.Lock()
	f.slots = map[[4]byte]*fallbackSlot{}
	f.clocks = map[[4]byte]replaceClock{}
	f.mu.Unlock()
}

// holds reports whether the standing slot of peer's source IP serves header.
func (f *fallbackSet) holds(peer [4]byte, header common.Hash) bool {
	ip := sourceIP(peer)
	now := expectedBodiesNow()
	var dropped []endedSlot
	f.mu.Lock()
	sl, ok := f.slots[ip]
	held := false
	if ok {
		var live bool
		live, dropped = f.liveLocked(ip, sl, now)
		held = live && f.clocks[ip].header == header
	}
	f.mu.Unlock()
	f.endUnheld(dropped, now)
	return held
}

// FallbackSlotHolds reports whether the fallback slot of peer's source IP
// stands and serves header - the sync bookkeeping of a fallback request
// lives only as long as that (fix round 4).
func FallbackSlotHolds(peer [4]byte, header common.Hash) bool {
	return fallbackBodies.holds(peer, header)
}

func fallbackClockCount() int {
	fallbackBodies.mu.Lock()
	defer fallbackBodies.mu.Unlock()
	return len(fallbackBodies.clocks)
}

// ExpectFallbackBodies gives the fallback slot of peer's source IP to the
// h+1 header listing hashes - one that passed only the signature, link and producer
// check - replacing the header it held. It returns false, and expects
// nothing (the slot keeps what it held), when that source holds no sync
// connection, when the header differs from the slot's and our tip (height
// and hash) is the one it was given its header on less than
// fallbackReplaceInterval ago, or when maxFallbackClocks other source IPs
// hold replacement records and the operator did not choose this one.
// payer is the delegated account the header's producer operates, charged
// for the bodies (R4-NETWORK-01).
func ExpectFallbackBodies(peer [4]byte, header common.Hash, tip FallbackTip, payer int, hashes []common.Hash) bool {
	return RegisterFallbackBodies(peer, header, tip, payer, hashes) == FallbackTaken
}

// RegisterFallbackBodies is ExpectFallbackBodies reporting why a header was
// refused (for the sync log).
func RegisterFallbackBodies(peer [4]byte, header common.Hash, tip FallbackTip, payer int, hashes []common.Hash) FallbackRefusal {
	return fallbackBodies.register(peer, header, tip, payer, hashes)
}

// fallbackReplaceInterval is how long a source's slot keeps its header
// against a DIFFERENT one while our tip stands still (the header-request
// throttle's 15 s, headerRequestFetchingInterval in syncService). A new tip
// of ours lets the next h+1 in at once, the same header re-sent is a renewal,
// and a source with no record (never given one, or expired) takes its first
// header. The record is the source IP's and outlives its slot, so a
// reconnect does not reset it (fix round 4). So a source gets at most
// 1 + PeriodicSweepInterval/15 s = 5 fallback headers stored in a sweep
// interval while our tip stands still (fix round 3).
const fallbackReplaceInterval = 15 * time.Second

// fallbackSlotCount is how many fallback slots stand.
func fallbackSlotCount() int { return fallbackBodies.count() }

// SetSyncPeerConnectedForTest replaces the connected-source check of the
// fallback slots (it receives a source IP) and returns the restore.
func SetSyncPeerConnectedForTest(connected func([4]byte) bool) func() {
	saved := syncPeerConnected
	syncPeerConnected = connected
	return func() { syncPeerConnected = saved }
}

// SetOperatorChosenSourceForTest replaces the operator-chosen source test of
// the fallback record cap and returns the restore.
func SetOperatorChosenSourceForTest(chosen func([4]byte) bool) func() {
	saved := operatorChosenSource
	operatorChosenSource = chosen
	return func() { operatorChosenSource = saved }
}
