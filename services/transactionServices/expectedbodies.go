package transactionServices

import (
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

type expectedSet struct {
	mu sync.Mutex
	m  map[[common.HashLength]byte]time.Time
}

var (
	expectedBodies    = &expectedSet{m: map[[common.HashLength]byte]time.Time{}} // bt -> bx
	liveBodies        = &expectedSet{m: map[[common.HashLength]byte]time.Time{}} // st -> tx
	expectedBodiesNow = time.Now                                                 // injectable clock for tests
	unsolicitedBodies uint64
)

// expect records the hashes and returns those it took: a hash already
// expected is renewed, a new one is taken only while the set holds fewer
// than common.MaxBatchBodies() (stage 2C task 9). A full set refuses new
// hashes rather than forget ones in flight; the caller does not ask for what
// was refused, and asks again on a later round.
func (s *expectedSet) expect(hashes [][]byte) [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := expectedBodiesNow()
	for k, at := range s.m {
		if now.Sub(at) > expectedBodyForget {
			delete(s.m, k)
		}
	}
	limit := common.MaxBatchBodies()
	taken := make([][]byte, 0, len(hashes))
	for _, h := range hashes {
		if len(h) != common.HashLength {
			continue
		}
		var k [common.HashLength]byte
		copy(k[:], h)
		if _, ok := s.m[k]; !ok && len(s.m) >= limit {
			continue
		}
		s.m[k] = now
		taken = append(taken, h)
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
	at, ok := s.m[k]
	if !ok {
		return false
	}
	if consume {
		delete(s.m, k)
	}
	return expectedBodiesNow().Sub(at) <= expectedBodyForget
}

func (s *expectedSet) forget(hashes [][]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range hashes {
		if len(h) == common.HashLength {
			delete(s.m, [common.HashLength]byte(h))
		}
	}
}

func (s *expectedSet) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.m {
		delete(s.m, k)
	}
}

// ExpectTxBodies records that the bodies of these hashes were requested (bt)
// for a verified run of headers (or a fully verified block). It returns the
// hashes it took: only those may be asked for (the set is capped, see
// expect). Fallback headers use ExpectFallbackBodies, never this set.
func ExpectTxBodies(hashes [][]byte) [][]byte { return expectedBodies.expect(hashes) }

// ForgetExpectedTxBodies drops the run expectations of these hashes (a sync
// batch that lists them found nothing missing).
func ForgetExpectedTxBodies(hashes [][]byte) { expectedBodies.forget(hashes) }

// BodyExpected reports whether a bt request for h still awaits its answer:
// in the verified-run set or in a connected peer's fallback slot.
func BodyExpected(h []byte) bool {
	return expectedBodies.lookup(h, false) || fallbackBodies.contains(h)
}

// RenewSolicitedBodies gives the solicited bodies among hashes a new
// window, within their lifetime (stage 2C task 9): the sync handler calls it
// for the transaction lists of the headers it expects bodies for - the
// verified run and the h+1 header that holds the sender's fallback slot -
// so a body stays while its batch is still being fetched. Hashes that are
// not solicited bodies are left alone.
func RenewSolicitedBodies(hashes []common.Hash) {
	transactionsPool.PoolsTx.RenewSolicitedBodies(hashes, expectedBodiesNow())
}

// SetBodyClockForTest replaces the expectation clock (which also dates the
// windows of solicited bodies) and returns the restore.
func SetBodyClockForTest(now func() time.Time) func() {
	saved := expectedBodiesNow
	expectedBodiesNow = now
	return func() { expectedBodiesNow = saved }
}

// takeExpected reports whether the hash was requested with bt (and not yet
// forgotten), and consumes a run expectation. A fallback slot's hashes stay
// expected while the slot stands: the slot is the peer's one header.
func takeExpected(h []byte) bool {
	return expectedBodies.lookup(h, true) || fallbackBodies.contains(h)
}

// ClearExpectedTxBodies forgets every bt expectation, run and fallback. Live
// st expectations are not the sync round's to forget.
func ClearExpectedTxBodies() { expectedBodies.clear(); fallbackBodies.clear() }

// expectLiveBodies records the hashes of an st request; liveExpected peeks
// and takeLiveExpected consumes.
func expectLiveBodies(hashes [][]byte) [][]byte { return liveBodies.expect(hashes) }
func liveExpected(h []byte) bool                { return liveBodies.lookup(h, false) }
func takeLiveExpected(h []byte) bool            { return liveBodies.lookup(h, true) }
func clearLiveExpected()                        { liveBodies.clear() }

// TakeExpectedForTest exposes takeExpected to other packages' tests.
func TakeExpectedForTest(h []byte) bool { return takeExpected(h) }

// Fallback slots (stage 2C task 9, fix round 1). The header right above our
// tip is requested on its signature and link alone (the stall fallback), so
// any registered key can make one. Its expectations are kept apart from the
// capped verified-run set, per connected sync peer: one header at a time,
// at most MaxTransactionsPerBlock hashes (the list rule). A new fallback
// header from the same peer replaces the slot, and the stored bodies of the
// old header that no slot or run expectation holds any more have their
// sweep window ended; a slot of a peer that is no longer connected is
// dropped alike. So fallback headers can never refuse or evict the run's
// hashes, and what they make a node store is one header per peer.
type fallbackSlot struct {
	hashes map[[common.HashLength]byte]struct{}
	list   []common.Hash
	at     time.Time
}

type fallbackSet struct {
	mu    sync.Mutex
	slots map[[4]byte]*fallbackSlot
}

var (
	fallbackBodies = &fallbackSet{slots: map[[4]byte]*fallbackSlot{}}
	// syncPeerConnected reports whether addr is a connected sync peer.
	syncPeerConnected = func(addr [4]byte) bool { return tcpip.HasConnection(tcpip.SyncTopic, addr) }
)

// liveLocked reports whether the slot of peer still stands, dropping it
// (and returning its hashes to end) when it lapsed or its peer left.
func (f *fallbackSet) liveLocked(peer [4]byte, sl *fallbackSlot, now time.Time) (bool, []common.Hash) {
	if now.Sub(sl.at) <= expectedBodyForget && syncPeerConnected(peer) {
		return true, nil
	}
	delete(f.slots, peer)
	return false, sl.list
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

// endUnheld ends the sweep windows of the hashes no slot or run expectation
// holds any more. The caller holds no lock.
func (f *fallbackSet) endUnheld(dropped []common.Hash, now time.Time) {
	if len(dropped) == 0 {
		return
	}
	ended := make([]common.Hash, 0, len(dropped))
	f.mu.Lock()
	for _, h := range dropped {
		if !f.heldLocked(h, [4]byte{}) && !expectedBodies.lookup(h.GetBytes(), false) {
			ended = append(ended, h)
		}
	}
	f.mu.Unlock()
	transactionsPool.PoolsTx.EndSolicitedWindows(ended, now)
}

// register gives peer's slot to the header listing hashes, replacing the
// slot it held. It refuses a peer that is not a connected sync peer.
func (f *fallbackSet) register(peer [4]byte, hashes []common.Hash) bool {
	now := expectedBodiesNow()
	if len(hashes) > int(common.MaxTransactionsPerBlock) {
		hashes = hashes[:common.MaxTransactionsPerBlock]
	}
	var dropped []common.Hash
	f.mu.Lock()
	for p, sl := range f.slots {
		if p != peer {
			if _, gone := f.liveLocked(p, sl, now); gone != nil {
				dropped = append(dropped, gone...)
			}
		}
	}
	if !syncPeerConnected(peer) {
		if sl, ok := f.slots[peer]; ok {
			delete(f.slots, peer)
			dropped = append(dropped, sl.list...)
		}
		f.mu.Unlock()
		f.endUnheld(dropped, now)
		return false
	}
	nsl := &fallbackSlot{hashes: make(map[[common.HashLength]byte]struct{}, len(hashes)),
		list: append([]common.Hash(nil), hashes...), at: now}
	for _, h := range hashes {
		nsl.hashes[[common.HashLength]byte(h)] = struct{}{}
	}
	if old, ok := f.slots[peer]; ok {
		for _, h := range old.list {
			if _, still := nsl.hashes[[common.HashLength]byte(h)]; !still {
				dropped = append(dropped, h)
			}
		}
	}
	f.slots[peer] = nsl
	f.mu.Unlock()
	f.endUnheld(dropped, now)
	return true
}

// contains reports whether a standing slot expects h.
func (f *fallbackSet) contains(h []byte) bool {
	if len(h) != common.HashLength {
		return false
	}
	k := [common.HashLength]byte(h)
	now := expectedBodiesNow()
	var dropped []common.Hash
	found := false
	f.mu.Lock()
	for p, sl := range f.slots {
		if _, ok := sl.hashes[k]; !ok {
			continue
		}
		live, gone := f.liveLocked(p, sl, now)
		dropped = append(dropped, gone...)
		if live {
			found = true
			break
		}
	}
	f.mu.Unlock()
	f.endUnheld(dropped, now)
	return found
}

func (f *fallbackSet) count() int {
	now := expectedBodiesNow()
	var dropped []common.Hash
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
	f.mu.Unlock()
}

// ExpectFallbackBodies gives peer's fallback slot to the h+1 header listing
// hashes - one that passed only the signature-and-link check - replacing
// the header it held. It returns false, and expects nothing, when peer is
// not a connected sync peer.
func ExpectFallbackBodies(peer [4]byte, hashes []common.Hash) bool {
	return fallbackBodies.register(peer, hashes)
}

// fallbackSlotCount is how many fallback slots stand.
func fallbackSlotCount() int { return fallbackBodies.count() }

// SetSyncPeerConnectedForTest replaces the connected-sync-peer check of the
// fallback slots and returns the restore.
func SetSyncPeerConnectedForTest(connected func([4]byte) bool) func() {
	saved := syncPeerConnected
	syncPeerConnected = connected
	return func() { syncPeerConnected = saved }
}
