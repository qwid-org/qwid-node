package syncServices

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/services/transactionServices"
)

func withFreshMissingTx(t *testing.T) {
	t.Helper()
	missingTxMutex.Lock()
	saved, savedFallback := missingTx, fallbackMissing
	missingTx = map[[common.HashLength]byte]missingTxState{}
	fallbackMissing = map[[4]byte]fallbackRequest{}
	missingTxMutex.Unlock()
	t.Cleanup(func() {
		waitPacerIdle()
		missingTxMutex.Lock()
		missingTx, fallbackMissing = saved, savedFallback
		missingTxMutex.Unlock()
	})
}

// waitPacerIdle waits until every bt pacer has drained its queue.
func waitPacerIdle() { bodyPacer.wg.Wait() }

func txHash(b byte) []byte {
	h := make([]byte, common.HashLength)
	h[0] = b
	return h
}

// TestDueMissingTxRequests: the same hash must not be re-requested more often
// than missingTxRetryInterval - the old code asked twice a second forever -
// and after missingTxEscalateAfter unanswered tries it must be flagged for
// escalation to other peers.
func TestDueMissingTxRequests(t *testing.T) {
	withFreshMissingTx(t)
	t0 := time.Now()
	h1, h2 := txHash(1), txHash(2)

	due, esc, _ := dueMissingTxRequests([][]byte{h1, h2}, t0)
	if len(due) != 2 || len(esc) != 0 {
		t.Fatalf("first round: due=%d esc=%d, expected 2/0", len(due), len(esc))
	}

	// Half a second later (the old spam cadence): nothing is due.
	if due, _, _ = dueMissingTxRequests([][]byte{h1, h2}, t0.Add(500*time.Millisecond)); len(due) != 0 {
		t.Fatalf("after 500ms due=%d, expected 0 (throttle)", len(due))
	}

	// After the retry interval both are due again.
	if due, _, _ = dueMissingTxRequests([][]byte{h1, h2}, t0.Add(missingTxRetryInterval+time.Second)); len(due) != 2 {
		t.Fatalf("after the interval due=%d, expected 2", len(due))
	}

	// Drive h1 to the escalation threshold.
	now := t0.Add(missingTxRetryInterval + time.Second)
	escalated := false
	for i := 0; i < missingTxEscalateAfter; i++ {
		now = now.Add(missingTxRetryInterval + time.Second)
		_, esc, _ = dueMissingTxRequests([][]byte{h1}, now)
		if len(esc) == 1 {
			escalated = true
		}
	}
	if !escalated {
		t.Fatalf("the hash was not escalated after %d attempts", 2+missingTxEscalateAfter)
	}

	// clearMissingTx starts a fresh cycle: immediately due again, no escalation.
	clearMissingTx()
	due, esc, _ = dueMissingTxRequests([][]byte{h1}, now)
	if len(due) != 1 || len(esc) != 0 {
		t.Fatalf("after clearing due=%d esc=%d, expected 1/0", len(due), len(esc))
	}
}

// TestMissingTxRecycleThreshold: after missingTxRecycleAfter unanswered tries
// the caller must be told to recycle the transaction-topic connection - the
// signature of a half-dead link is exactly "requests leave, answers never
// come, forever".
func TestMissingTxRecycleThreshold(t *testing.T) {
	withFreshMissingTx(t)
	h := txHash(7)
	now := time.Now()
	recycled := 0
	for i := 0; i < 2*missingTxRecycleAfter; i++ {
		now = now.Add(missingTxRetryInterval + time.Second)
		if _, _, recycle := dueMissingTxRequests([][]byte{h}, now); recycle {
			recycled++
		}
	}
	if recycled != 2 {
		t.Fatalf("recycle signalled %d times after %d attempts, expected 2 (every %d attempts)",
			recycled, 2*missingTxRecycleAfter, missingTxRecycleAfter)
	}
}

// TestMissingTxForget: bookkeeping for hashes not asked about for a long time
// is dropped, so the map cannot grow without bound across a long sync.
func TestMissingTxForget(t *testing.T) {
	withFreshMissingTx(t)
	t0 := time.Now()

	dueMissingTxRequests([][]byte{txHash(1)}, t0)
	dueMissingTxRequests([][]byte{txHash(2)}, t0.Add(missingTxForget+time.Minute))

	missingTxMutex.Lock()
	n := len(missingTx)
	missingTxMutex.Unlock()
	if n != 1 {
		t.Fatalf("the map has %d entries, expected 1 (the old entry was forgotten)", n)
	}
}

// H5: requested hashes become expected bodies; clearMissingTx forgets them.
func TestDueMissingTxRegistersExpectedBodies(t *testing.T) {
	clearMissingTx()
	defer clearMissingTx()
	h := make([]byte, common.HashLength)
	h[0] = 9
	dueMissingTxRequests([][]byte{h}, time.Now())
	if !transactionServices.TakeExpectedForTest(h) {
		t.Fatal("a requested hash was not registered")
	}
	dueMissingTxRequests([][]byte{h}, time.Now().Add(time.Hour))
	clearMissingTx()
	if transactionServices.TakeExpectedForTest(h) {
		t.Fatal("clearMissingTx left the expectation")
	}
}

// The missing-transaction bookkeeping keeps a floor of one batch for the
// hashes a configured server's batch listed (NETWORK-02).
func TestMissingTxFloorForConfiguredServer(t *testing.T) {
	withFreshMissingTx(t)
	transactionServices.ClearExpectedTxBodies()
	t.Cleanup(transactionServices.ClearExpectedTxBodies)
	limit := common.MaxBatchBodies()
	hashes := func(tag byte, n int) [][]byte {
		out := make([][]byte, n)
		for i := range out {
			b := make([]byte, common.HashLength)
			b[0], b[1], b[2], b[3] = tag, byte(i>>16), byte(i>>8), byte(i)
			out[i] = b
		}
		return out
	}
	now := time.Now()
	shared := hashes(0xB1, limit)
	transactionServices.ListRunBodies(1, false, shared)
	if due, _, _ := dueMissingTxRequests(shared, now); len(due) != limit {
		t.Fatalf("fixture: %d of %d due", len(due), limit)
	}
	other := hashes(0xB2, 1)
	transactionServices.ListRunBodies(2, false, other)
	if due, _, _ := dueMissingTxRequests(other, now); len(due) != 0 {
		t.Fatal("an unconfigured run's hash was due past the shared part")
	}
	floor := hashes(0xB9, 10)
	transactionServices.ListRunBodies(9, true, floor)
	if due, _, _ := dueMissingTxRequests(floor, now); len(due) != len(floor) {
		t.Fatalf("a configured server's batch had %d of %d hashes due past a full shared part", len(due), len(floor))
	}
}
