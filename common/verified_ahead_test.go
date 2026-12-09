package common

import (
	"testing"
	"time"
)

// Audit 2026-12-05 NETWORK-01: the verified-ahead record and the catch-up
// grace, on a settable clock.

func withRecordAt(t *testing.T, h int64) *time.Time {
	t.Helper()
	now := time.Now()
	restore := SetVerifiedAheadClockForTest(func() time.Time { return now })
	savedHint, savedHeight := CurrentHeightOfNetwork, GetHeight()
	CurrentHeightOfNetwork = 0
	SetHeight(h)
	ClearVerifiedAhead()
	t.Cleanup(func() {
		restore()
		CurrentHeightOfNetwork = savedHint
		SetHeight(savedHeight)
		ClearVerifiedAhead()
	})
	return &now
}

func TestVerifiedAheadLapsesAndIsRenewedByProgress(t *testing.T) {
	now := withRecordAt(t, 100)
	SetVerifiedAhead(VerifiedAheadNow(), 120, now.Add(VerifiedAheadTTL))
	*now = now.Add(VerifiedAheadTTL - time.Second)
	RenewVerifiedAhead()
	*now = now.Add(VerifiedAheadTTL - time.Second)
	if !IsBehindNetwork() {
		t.Fatal("a record renewed by progress lapsed before VerifiedAheadTTL from the renewal")
	}
	*now = now.Add(2 * time.Second)
	if IsBehindNetwork() || VerifiedAhead() != 0 {
		t.Fatal("record still live VerifiedAheadTTL after the last progress")
	}
	RenewVerifiedAhead()
	if VerifiedAhead() != 0 {
		t.Fatal("a lapsed record was revived by RenewVerifiedAhead")
	}
}

func TestVerifiedAheadRefusesReArmWithoutProgress(t *testing.T) {
	now := withRecordAt(t, 100)
	SetVerifiedAhead(VerifiedAheadNow(), 120, now.Add(time.Second))
	*now = now.Add(2 * time.Second)
	SetVerifiedAhead(VerifiedAheadNow(), 120, now.Add(time.Minute))
	if VerifiedAhead() != 0 {
		t.Fatal("the same height re-armed a lapsed record without progress")
	}
	SetVerifiedAhead(VerifiedAheadNow(), 121, now.Add(time.Minute))
	if VerifiedAhead() != 121 {
		t.Fatal("a higher verified height did not re-arm the record")
	}
}

func TestCatchUpGraceRules(t *testing.T) {
	now := withRecordAt(t, 100)
	peer, other := [4]byte{1}, [4]byte{2}

	if StartCatchUpGrace(peer) {
		t.Fatal("a grace started with no record")
	}
	SetVerifiedAhead(VerifiedAheadNow(), 103, now.Add(time.Minute)) // within SyncedTolerance
	SetHeight(103)
	if StartCatchUpGrace(peer) || IsBehindNetwork() {
		t.Fatal("a record that never made the node behind opened a grace")
	}

	SetVerifiedAhead(VerifiedAheadNow(), 120, now.Add(time.Minute))
	if StartCatchUpGrace(peer) {
		t.Fatal("a grace started before our height reached the record")
	}
	SetHeight(120)
	if !StartCatchUpGrace(peer) || !IsBehindNetwork() {
		t.Fatal("reaching the verified top did not open the catch-up grace")
	}
	if EndCatchUpGraceAnswering(other, VerifiedAheadNow()) || !IsBehindNetwork() {
		t.Fatal("another peer ended the grace")
	}
	*now = now.Add(CatchUpGrace + time.Second)
	if IsBehindNetwork() {
		t.Fatal("still behind after CatchUpGrace")
	}
	if StartCatchUpGrace(peer) {
		t.Fatal("one record opened a second grace")
	}

	SetVerifiedAhead(VerifiedAheadNow(), 140, now.Add(time.Minute))
	SetHeight(140)
	StartCatchUpGrace(peer)
	if !EndCatchUpGraceAnswering(peer, VerifiedAheadNow()) || IsBehindNetwork() {
		t.Fatal("the serving peer's answer did not end the grace")
	}

	SetVerifiedAhead(VerifiedAheadNow(), 160, now.Add(time.Minute))
	SetHeight(160)
	StartCatchUpGrace(peer)
	SetVerifiedAhead(VerifiedAheadNow(), 163, now.Add(time.Minute)) // a new verified batch, near the tip
	if IsBehindNetwork() {
		t.Fatal("a new verified batch within SyncedTolerance did not end the grace")
	}
}

func TestBodyRenewalOnlyForVerifiedBodiesAndUnderTheCeiling(t *testing.T) {
	now := withRecordAt(t, 100)
	listed := []Hash{{1}, {2}, {3}}
	SetVerifiedAhead(VerifiedAheadNow(), 120, now.Add(VerifiedAheadTTL), listed...)
	if RenewVerifiedAheadForBody(Hash{9}) {
		t.Fatal("a body the verified headers do not list renewed the record")
	}
	*now = now.Add(80 * time.Second)
	RenewVerifiedAhead() // a block of the batch applied: the ceiling restarts at +80 s
	for _, h := range listed {
		*now = now.Add(80 * time.Second)
		if !RenewVerifiedAheadForBody(h) {
			t.Fatalf("listed body %x did not renew the record", h[0])
		}
	}
	if RenewVerifiedAheadForBody(listed[0]) {
		t.Fatal("one body renewed the record twice")
	}
	// Now +320 s: the last renewal is capped at the restarted ceiling, +380 s.
	*now = now.Add(50 * time.Second)
	if VerifiedAhead() != 120 {
		t.Fatal("the record lapsed at the first ceiling, though a block applied since restarted it")
	}
	*now = now.Add(11 * time.Second)
	if VerifiedAhead() != 0 {
		t.Fatal("body renewals carried the record past VerifiedBodyFetchLimit after the last applied block")
	}
}
