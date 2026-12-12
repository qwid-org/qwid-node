package transactionServices

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// REV5-12: registering a sync batch's run headers walked the whole expected
// set to drop expired entries once per header, under the lock every bx
// answer takes. The set is walked at most once per batch, and expired
// entries still leave.

func expectHash(i int, tag byte) []byte {
	h := make([]byte, common.HashLength)
	binary.BigEndian.PutUint64(h, uint64(i)+1)
	h[31] = tag
	return h
}

func expectHashes(from, n int, tag byte) [][]byte {
	hs := make([][]byte, n)
	for i := range hs {
		hs[i] = expectHash(from+i, tag)
	}
	return hs
}

// withExpectClock starts the expected sets empty on a clock the test moves.
func withExpectClock(t *testing.T) *time.Time {
	t.Helper()
	now := time.Unix(1_800_000_000, 0)
	restore := SetBodyClockForTest(func() time.Time { return now })
	ClearExpectedTxBodies()
	t.Cleanup(func() { ClearExpectedTxBodies(); restore() })
	return &now
}

func walkedEntries() int {
	expectedBodies.mu.Lock()
	defer expectedBodies.mu.Unlock()
	return expectedBodies.walked
}

func expectedCount() int {
	expectedBodies.mu.Lock()
	defer expectedBodies.mu.Unlock()
	return len(expectedBodies.m)
}

// A batch of 20 run headers, then its missing-transaction request, against
// a backlog of 10,000 expectations: the expiry walk visits the set once.
func TestExpiryWalkOncePerBatch(t *testing.T) {
	now := withExpectClock(t)
	const backlog = 10_000
	ListRunBodies(9, false, expectHashes(0, backlog, 0x01))
	*now = now.Add(2 * time.Second)
	before := walkedEntries()
	var all [][]byte
	for header := 0; header < 20; header++ {
		hs := expectHashes(header*100, 100, 0x02)
		ListRunBodies(1, false, hs)
		all = append(all, hs...)
	}
	ExpectTxBodies(all)
	if got, bound := walkedEntries()-before, backlog+20*100; got > bound {
		t.Fatalf("one batch of 20 headers over %d expectations walked %d entries, want at most one walk (%d)", backlog, got, bound)
	}
}

// Expired expectations leave the set, make room under its cap and are no
// longer expected; a hash listed again after its expectation expired is a
// new expectation, listing only its new payer.
func TestExpiredExpectationsStillLeave(t *testing.T) {
	now := withExpectClock(t)
	limit := common.MaxBatchBodies()
	old := expectHashes(0, limit, 0x11)
	if got := len(ListRunBodies(3, false, old)); got != limit {
		t.Fatalf("fixture: the set took %d of %d", got, limit)
	}
	if got := len(ListRunBodies(3, false, [][]byte{expectHash(0, 0x12)})); got != 0 {
		t.Fatal("fixture: a full set took a new hash")
	}
	*now = now.Add(expectedBodyForget + 2*time.Second)
	if RunBodyExpected(old[0]) {
		t.Fatal("an expired expectation is still expected")
	}
	fresh := expectHash(0, 0x13)
	if got := len(ListRunBodies(4, false, [][]byte{fresh})); got != 1 {
		t.Fatal("expired expectations kept a new hash out of the full set")
	}
	if got := expectedCount(); got != 1 {
		t.Fatalf("%d expectations left after all but one expired, want 1", got)
	}

	// An expectation that expired between two walks: listed again, it
	// names only its new payer.
	ListRunBodies(5, false, [][]byte{old[1]})
	*now = now.Add(expectedBodyForget - 500*time.Millisecond)
	ListRunBodies(6, false, nil) // a walk: old[1] has not expired yet
	*now = now.Add(600 * time.Millisecond)
	ListRunBodies(7, false, [][]byte{old[1]}) // expired 100 ms ago
	if got := RunPayersForTest(old[1]); len(got) != 1 || got[0] != 7 {
		t.Fatalf("a hash listed again after its expectation expired lists payers %v, want [7]", got)
	}
}

// A clock stepped back by more than the expiry does not stop the walks:
// entries listed after the step still leave when they expire.
func TestExpiryWalkAfterClockStepsBack(t *testing.T) {
	now := withExpectClock(t)
	ListRunBodies(3, false, expectHashes(0, 10, 0x21)) // a walk at T
	*now = now.Add(-time.Hour)
	ListRunBodies(3, false, expectHashes(100, 10, 0x22))
	*now = now.Add(expectedBodyForget + 2*time.Second) // still before T
	ListRunBodies(4, false, nil)
	if got := expectedCount(); got != 10 {
		t.Fatalf("%d expectations left, want the 10 listed before the step (the 10 after it expired)", got)
	}
}
