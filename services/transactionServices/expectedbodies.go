package transactionServices

import (
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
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
const expectedBodyForget = 10 * time.Minute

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

func (s *expectedSet) expect(hashes [][]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := expectedBodiesNow()
	for k, at := range s.m {
		if now.Sub(at) > expectedBodyForget {
			delete(s.m, k)
		}
	}
	for _, h := range hashes {
		if len(h) != common.HashLength {
			continue
		}
		var k [common.HashLength]byte
		copy(k[:], h)
		s.m[k] = now
	}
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

func (s *expectedSet) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.m {
		delete(s.m, k)
	}
}

// ExpectTxBodies records that the bodies of these hashes were requested (bt).
func ExpectTxBodies(hashes [][]byte) { expectedBodies.expect(hashes) }

// takeExpected reports whether the hash was requested with bt (and not yet
// forgotten), and consumes the expectation.
func takeExpected(h []byte) bool { return expectedBodies.lookup(h, true) }

// ClearExpectedTxBodies forgets every bt expectation (sync found nothing
// missing). Live st expectations are not the sync round's to forget.
func ClearExpectedTxBodies() { expectedBodies.clear() }

// expectLiveBodies records the hashes of an st request; liveExpected peeks
// and takeLiveExpected consumes.
func expectLiveBodies(hashes [][]byte) { liveBodies.expect(hashes) }
func liveExpected(h []byte) bool       { return liveBodies.lookup(h, false) }
func takeLiveExpected(h []byte) bool   { return liveBodies.lookup(h, true) }
func clearLiveExpected()               { liveBodies.clear() }

// TakeExpectedForTest exposes takeExpected to other packages' tests.
func TakeExpectedForTest(h []byte) bool { return takeExpected(h) }
