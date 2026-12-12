package store

import (
	"os"
	"reflect"
	"slices"
	"testing"
)

// R3-WEB-02 circuit breaker: a trip survives a restart; an acknowledged cause
// never trips again, another cause of the same purchase does (bot review
// R3-A); a failed write changes nothing.
func TestBreakerTripAndAck(t *testing.T) {
	s, p := open(t)
	if ids := s.BreakerTripped(); len(ids) != 0 {
		t.Fatalf("new store tripped: %v", ids)
	}
	for _, id := range []uint64{7, 3} {
		if added, err := s.TripBreaker(id, CauseLateSettle); err != nil || !added {
			t.Fatalf("TripBreaker(%d) = %v %v", id, added, err)
		}
	}
	if added, err := s.TripBreaker(7, CauseLateSettle); err != nil || added {
		t.Fatalf("second TripBreaker(7) = %v %v, want not added", added, err)
	}
	if added, err := s.TripBreaker(7, CauseUnconfirmed); err != nil || !added {
		t.Fatalf("TripBreaker(7, day 22) = %v %v, want added", added, err)
	}
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	want := []Trip{{3, []string{CauseLateSettle}}, {7, []string{CauseLateSettle, CauseUnconfirmed}}}
	if trips := s.BreakerTrips(); !reflect.DeepEqual(trips, want) {
		t.Fatalf("after reopen trips %v, want %v", trips, want)
	}
	if got := FormatTrips(want); got != "3: settled late; 7: settled late, unconfirmed at day 22" {
		t.Fatalf("FormatTrips = %q", got)
	}
	if ids, err := s.AckBreaker(); err != nil || !slices.Equal(ids, []uint64{3, 7}) {
		t.Fatalf("AckBreaker = %v %v", ids, err)
	}
	s, err = Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if ids := s.BreakerTripped(); len(ids) != 0 {
		t.Fatalf("after ack and reopen tripped %v", ids)
	}
	if added, err := s.TripBreaker(3, CauseLateSettle); err != nil || added || len(s.BreakerTripped()) != 0 {
		t.Fatalf("acknowledged cause of purchase 3 tripped again: %v %v", added, err)
	}
	if added, err := s.TripBreaker(7, CauseUnconfirmed); err != nil || added || len(s.BreakerTripped()) != 0 {
		t.Fatalf("acknowledged day-22 cause of purchase 7 tripped again: %v %v", added, err)
	}
	// The early ack of a late settlement does not disarm day 22.
	if added, err := s.TripBreaker(3, CauseUnconfirmed); err != nil || !added || !slices.Equal(s.BreakerTripped(), []uint64{3}) {
		t.Fatalf("TripBreaker(3, day 22) after its late-settle ack = %v %v, tripped %v", added, err, s.BreakerTripped())
	}
	if added, err := s.TripBreaker(9, CauseRefunded); err != nil || !added || !slices.Equal(s.BreakerTripped(), []uint64{3, 9}) {
		t.Fatalf("TripBreaker(9) = %v %v, tripped %v", added, err, s.BreakerTripped())
	}

	// A write that fails leaves the store as it was: a new purchase, a new
	// cause of an acknowledged one, and an ack.
	before := s.BreakerTrips()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p+".journal", 0o700); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		id    uint64
		cause string
	}{{11, CauseLateSettle}, {7, CauseRefunded}} {
		if added, err := s.TripBreaker(c.id, c.cause); err == nil || added || !reflect.DeepEqual(s.BreakerTrips(), before) {
			t.Fatalf("failed TripBreaker(%d, %s) = %v %v, trips %v", c.id, c.cause, added, err, s.BreakerTrips())
		}
	}
	if ids, err := s.AckBreaker(); err == nil || ids != nil || !reflect.DeepEqual(s.BreakerTrips(), before) {
		t.Fatalf("failed AckBreaker = %v %v, trips %v", ids, err, s.BreakerTrips())
	}
	if err := os.Remove(p + ".journal"); err != nil {
		t.Fatal(err)
	}
	if added, err := s.TripBreaker(7, CauseRefunded); err != nil || !added || !slices.Equal(s.BreakerTripped(), []uint64{3, 7, 9}) {
		t.Fatalf("TripBreaker(7, refunded) after the failed write = %v %v, tripped %v", added, err, s.BreakerTripped())
	}
}

// A store from the breaker's first format (purchase id -> acknowledged, no
// cause) loads: an unacknowledged entry stays tripped, an acknowledged one
// trips again for any cause.
func TestBreakerFirstFormat(t *testing.T) {
	_, p := open(t)
	if err := os.WriteFile(p, []byte(`{"Records":{},"Breaker":{"4":false,"5":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if trips := s.BreakerTrips(); !reflect.DeepEqual(trips, []Trip{{4, []string{CauseUnrecorded}}}) {
		t.Fatalf("trips %v", trips)
	}
	if added, err := s.TripBreaker(5, CauseUnconfirmed); err != nil || !added {
		t.Fatalf("TripBreaker(5) = %v %v", added, err)
	}
	s, err = Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if ids := s.BreakerTripped(); !slices.Equal(ids, []uint64{4, 5}) {
		t.Fatalf("after rewrite tripped %v", ids)
	}
}
