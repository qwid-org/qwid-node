package store

import (
	"os"
	"slices"
	"testing"
)

// R3-WEB-02 circuit breaker: a trip survives a restart, an acknowledged
// purchase never trips again, another one does, and a failed write changes
// nothing.
func TestBreakerTripAndAck(t *testing.T) {
	s, p := open(t)
	if ids := s.BreakerTripped(); len(ids) != 0 {
		t.Fatalf("new store tripped: %v", ids)
	}
	for _, id := range []uint64{7, 3} {
		if added, err := s.TripBreaker(id); err != nil || !added {
			t.Fatalf("TripBreaker(%d) = %v %v", id, added, err)
		}
	}
	if added, err := s.TripBreaker(7); err != nil || added {
		t.Fatalf("second TripBreaker(7) = %v %v, want not added", added, err)
	}
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if ids := s.BreakerTripped(); !slices.Equal(ids, []uint64{3, 7}) {
		t.Fatalf("after reopen tripped %v, want [3 7]", ids)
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
	if added, err := s.TripBreaker(3); err != nil || added || len(s.BreakerTripped()) != 0 {
		t.Fatalf("acknowledged purchase 3 tripped again: %v %v", added, err)
	}
	if added, err := s.TripBreaker(9); err != nil || !added || !slices.Equal(s.BreakerTripped(), []uint64{9}) {
		t.Fatalf("TripBreaker(9) = %v %v, tripped %v", added, err, s.BreakerTripped())
	}

	// A write that fails leaves the store as it was.
	if err := os.Mkdir(p+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	if added, err := s.TripBreaker(11); err == nil || added || !slices.Equal(s.BreakerTripped(), []uint64{9}) {
		t.Fatalf("failed TripBreaker(11) = %v %v, tripped %v", added, err, s.BreakerTripped())
	}
	if ids, err := s.AckBreaker(); err == nil || ids != nil || !slices.Equal(s.BreakerTripped(), []uint64{9}) {
		t.Fatalf("failed AckBreaker = %v %v, tripped %v", ids, err, s.BreakerTripped())
	}
}
