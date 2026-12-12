package store

import (
	"bytes"
	"os"
	"reflect"
	"slices"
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
	s.LimitWrites(0)
	if err := s.PutAndTrip(halted, CauseRefunded); err == nil {
		t.Fatal("PutAndTrip with no write allowed succeeded")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, st := range []*Store{s, reopen(t, p)} {
		if r, _ := st.Get(1); r.State != StateSigned || len(st.BreakerTripped()) != 0 {
			t.Fatalf("after a failed write: state %s, tripped %v", r.State, st.BreakerTripped())
		}
	}
	bad := signed(1)
	bad.State = StateAccepted
	s.LimitWrites(1)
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

// AddSeen writes a range's new purchases and the last block in one write;
// a failed write or an invalid record leaves neither; a purchase already
// stored, or repeated, is left as it is; the file is byte for byte the one
// a write per purchase gives (RF-11).
func TestAddSeenOneWrite(t *testing.T) {
	var rs []Record
	for id := uint64(1); id <= 100; id++ {
		rs = append(rs, rec(id, StateSeen))
	}
	s, p := open(t)
	s.LimitWrites(0)
	if err := s.AddSeen(rs, 42); err == nil {
		t.Fatal("AddSeen with no write allowed succeeded")
	}
	bad := append(slices.Clone(rs[:2]), signed(3))
	s.LimitWrites(1)
	if err := s.AddSeen(bad, 42); err == nil {
		t.Fatal("AddSeen of a record not Seen succeeded")
	}
	for _, st := range []*Store{s, reopen(t, p)} {
		if n := len(st.ByState(StateSeen)); n != 0 || st.LastEthBlock() != 0 {
			t.Fatalf("after a failed AddSeen: %d records, last block %d", n, st.LastEthBlock())
		}
	}
	if err := s.AddSeen(append(rs, rs[0]), 42); err != nil {
		t.Fatalf("AddSeen of 100 purchases with one write allowed: %v", err)
	}
	s = reopen(t, p)
	changed := rec(5, StateSeen)
	changed.Note = "not stored again"
	if err := s.AddSeen([]Record{changed}, 43); err != nil {
		t.Fatal(err)
	}
	s = reopen(t, p)
	if r, _ := s.Get(5); len(s.ByState(StateSeen)) != 100 || s.LastEthBlock() != 43 || r.Note != "" {
		t.Fatalf("after reopen: %d records, last block %d, purchase 5 %+v", len(s.ByState(StateSeen)), s.LastEthBlock(), r)
	}

	// The file is the same as with a write per purchase and one for the block.
	old, q := open(t)
	for _, r := range rs {
		if err := old.Put(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.SetLastEthBlock(42); err != nil {
		t.Fatal(err)
	}
	s, p = open(t)
	if err := s.AddSeen(rs, 42); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	a, err := os.ReadFile(q)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatalf("file differs from the one written a purchase at a time:\n%s\n%s", a, b)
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
