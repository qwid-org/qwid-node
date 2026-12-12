package store

import (
	"reflect"
	"testing"
)

// PutAndTrip writes the record and its trip in one write, validated like Put;
// a failed write leaves neither, in memory or on disk, and an acknowledged
// cause stays acknowledged (RF-3).
func TestPutAndTripOneWrite(t *testing.T) {
	s, p := open(t)
	if err := s.putUnchecked(signed(1)); err != nil {
		t.Fatal(err)
	}
	halted := signed(1)
	halted.State, halted.Note = StateHalted, "refunded"
	s.LimitWritesForTest(0)
	if err := s.PutAndTrip(halted, CauseRefunded); err == nil {
		t.Fatal("PutAndTrip with no write allowed succeeded")
	}
	for _, st := range []*Store{s, reopen(t, p)} {
		if r, _ := st.Get(1); r.State != StateSigned || len(st.BreakerTripped()) != 0 {
			t.Fatalf("after a failed write: state %s, tripped %v", r.State, st.BreakerTripped())
		}
	}
	bad := signed(1)
	bad.State = StateAccepted
	s.LimitWritesForTest(1)
	if err := s.PutAndTrip(bad, CauseRefunded); err == nil || len(s.BreakerTripped()) != 0 {
		t.Fatalf("invalid transition: err %v, tripped %v", err, s.BreakerTripped())
	}
	if err := s.PutAndTrip(halted, CauseRefunded); err != nil {
		t.Fatalf("PutAndTrip with one write allowed: %v", err)
	}
	s = reopen(t, p)
	if r, _ := s.Get(1); r.State != StateHalted || !reflect.DeepEqual(s.BreakerTrips(), []Trip{{1, []string{CauseRefunded}}}) {
		t.Fatalf("after reopen: state %s, trips %v", r.State, s.BreakerTrips())
	}
	if _, err := s.AckBreaker(); err != nil {
		t.Fatal(err)
	}
	if err := s.PutAndTrip(halted, CauseRefunded); err != nil || len(s.BreakerTripped()) != 0 {
		t.Fatalf("PutAndTrip of an acknowledged cause: err %v, tripped %v", err, s.BreakerTripped())
	}
}

func reopen(t *testing.T, p string) *Store {
	t.Helper()
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
