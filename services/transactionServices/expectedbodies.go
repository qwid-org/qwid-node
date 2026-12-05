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
const expectedBodyForget = 10 * time.Minute

var (
	expectedBodiesMutex sync.Mutex
	expectedBodies      = map[[common.HashLength]byte]time.Time{}
	expectedBodiesNow   = time.Now // injectable clock for tests
	unsolicitedBodies   uint64
)

// ExpectTxBodies records that the bodies of these hashes were requested.
func ExpectTxBodies(hashes [][]byte) {
	expectedBodiesMutex.Lock()
	defer expectedBodiesMutex.Unlock()
	now := expectedBodiesNow()
	for k, at := range expectedBodies {
		if now.Sub(at) > expectedBodyForget {
			delete(expectedBodies, k)
		}
	}
	for _, h := range hashes {
		if len(h) != common.HashLength {
			continue
		}
		var k [common.HashLength]byte
		copy(k[:], h)
		expectedBodies[k] = now
	}
}

// takeExpected reports whether the hash was requested (and not yet forgotten),
// and consumes the expectation.
func takeExpected(h []byte) bool {
	if len(h) != common.HashLength {
		return false
	}
	var k [common.HashLength]byte
	copy(k[:], h)
	expectedBodiesMutex.Lock()
	defer expectedBodiesMutex.Unlock()
	at, ok := expectedBodies[k]
	if !ok {
		return false
	}
	delete(expectedBodies, k)
	return expectedBodiesNow().Sub(at) <= expectedBodyForget
}

// ClearExpectedTxBodies forgets every expectation (sync found nothing missing).
func ClearExpectedTxBodies() {
	expectedBodiesMutex.Lock()
	defer expectedBodiesMutex.Unlock()
	for k := range expectedBodies {
		delete(expectedBodies, k)
	}
}

// TakeExpectedForTest exposes takeExpected to other packages' tests.
func TakeExpectedForTest(h []byte) bool { return takeExpected(h) }
