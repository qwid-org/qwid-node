package common

import (
	"testing"
	"time"
)

// AUD5-3B-7 (stage 3B design section 5 item 3): an empty answer ends the
// catch-up grace only for a request made at or after the grace opened.

func TestGraceEndsOnlyForRequestsAfterItsStart(t *testing.T) {
	now := withRecordAt(t, 100)
	peer, other := [4]byte{1}, [4]byte{2}

	SetVerifiedAhead(VerifiedAheadNow(), 120, now.Add(time.Minute))
	SetHeight(120)
	t0 := *now
	if !StartCatchUpGrace(peer) {
		t.Fatal("the grace did not open")
	}
	if EndCatchUpGraceAnswering(peer, t0.Add(-time.Second)) || !IsBehindNetwork() {
		t.Fatal("an answer to a request made before the grace opened ended it")
	}
	if EndCatchUpGraceAnswering(other, t0) || !IsBehindNetwork() {
		t.Fatal("another peer's answer ended the grace")
	}
	if !EndCatchUpGraceAnswering(peer, t0) || IsBehindNetwork() {
		t.Fatal("the serving peer's answer to a request made when the grace opened did not end it")
	}
	if EndCatchUpGraceAnswering(peer, t0) {
		t.Fatal("an ended grace was ended again")
	}
}

// A re-armed grace has a new start: an answer to a request made during the
// previous grace does not end the new one.
func TestReArmedGraceIgnoresAnswersFromThePreviousGrace(t *testing.T) {
	now := withRecordAt(t, 100)
	peer := [4]byte{1}

	SetVerifiedAhead(VerifiedAheadNow(), 120, now.Add(time.Minute))
	SetHeight(120)
	StartCatchUpGrace(peer)
	requestInFirstGrace := now.Add(time.Second)

	*now = now.Add(3 * time.Second)
	SetVerifiedAhead(VerifiedAheadNow(), 140, now.Add(time.Minute)) // a new verified batch
	SetHeight(140)
	t1 := *now
	if !StartCatchUpGrace(peer) {
		t.Fatal("the second grace did not open")
	}
	if EndCatchUpGraceAnswering(peer, requestInFirstGrace) || !IsBehindNetwork() {
		t.Fatal("an answer to a request of the previous grace ended the new one")
	}
	if !EndCatchUpGraceAnswering(peer, t1.Add(time.Second)) || IsBehindNetwork() {
		t.Fatal("an answer to a request of the new grace did not end it")
	}
}

// Clearing the grace clears its start: a later grace is judged on its own.
func TestGraceStartClearedWithTheGrace(t *testing.T) {
	now := withRecordAt(t, 100)
	peer := [4]byte{1}
	SetVerifiedAhead(VerifiedAheadNow(), 120, now.Add(time.Minute))
	SetHeight(120)
	StartCatchUpGrace(peer)
	SetVerifiedAhead(VerifiedAheadNow(), 150, now.Add(time.Minute)) // re-arms the record, ends the grace
	heightMutex.RLock()
	start := catchUpGraceStart
	heightMutex.RUnlock()
	if !start.IsZero() {
		t.Fatal("a re-armed record left the old grace's start behind")
	}
	StartCatchUpGrace(peer)
	ClearVerifiedAhead()
	heightMutex.RLock()
	start = catchUpGraceStart
	heightMutex.RUnlock()
	if !start.IsZero() {
		t.Fatal("ClearVerifiedAhead left the grace's start behind")
	}
}

// Ruling R16: new verified headers end the grace (SetVerifiedAhead) only when
// they answer a request made since it opened.
func TestVerifiedHeadersEndGraceOnlyForRequestsAfterItsStart(t *testing.T) {
	now := withRecordAt(t, 100)
	peer := [4]byte{1}
	SetVerifiedAhead(*now, 120, now.Add(time.Minute))
	SetHeight(120)
	t0 := *now
	if !StartCatchUpGrace(peer) {
		t.Fatal("the grace did not open")
	}
	SetVerifiedAhead(t0.Add(-time.Second), 122, now.Add(time.Minute)) // within SyncedTolerance
	if !IsBehindNetwork() {
		t.Fatal("headers answering a request from before the grace ended it")
	}
	SetVerifiedAhead(t0, 123, now.Add(time.Minute))
	if IsBehindNetwork() {
		t.Fatal("headers answering a request made when the grace opened did not end it")
	}
}
