package store

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/internal/journal"
)

// The store keeps its changes in <path>.journal (internal/journal) and folds
// them into the store file at Open and Close.

// recordOffsets is where each whole record of the journal at p starts.
func recordOffsets(t *testing.T, p string) []int {
	t.Helper()
	b, err := os.ReadFile(p + ".journal")
	if err != nil {
		t.Fatal(err)
	}
	var offs []int
	for off := 0; off+12 <= len(b); off += 12 + int(binary.BigEndian.Uint32(b[off:])) {
		offs = append(offs, off)
	}
	return offs
}

func threeSeen(t *testing.T) (*Store, string) {
	t.Helper()
	s, p := open(t)
	for id := uint64(1); id <= 3; id++ {
		if err := s.Put(rec(id, StateSeen)); err != nil {
			t.Fatal(err)
		}
	}
	return s, p
}

// A bit flipped in the length of a record before the journal's last one
// refuses the store: it never loads with the records after it dropped.
func TestDamagedJournalRecordRefusesTheStore(t *testing.T) {
	_, p := threeSeen(t)
	offs := recordOffsets(t, p) // the base, then the three changes
	if len(offs) != 4 {
		t.Fatalf("journal records at %v, want 4", offs)
	}
	b, _ := os.ReadFile(p + ".journal")
	b[offs[2]+3] ^= 1
	if err := os.WriteFile(p+".journal", b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(p); err == nil || !strings.Contains(err.Error(), "restore") {
		t.Fatalf("a damaged journal record opened: %v", err)
	}
}

// A last record a kill cut short is dropped: the changes before it load.
func TestTornLastJournalRecordIsDropped(t *testing.T) {
	_, p := threeSeen(t)
	b, _ := os.ReadFile(p + ".journal")
	if err := os.WriteFile(p+".journal", b[:len(b)-5], 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	_, has1 := s.Get(1)
	_, has2 := s.Get(2)
	_, has3 := s.Get(3)
	if !has1 || !has2 || has3 {
		t.Fatalf("after a torn last record: purchases 1 %v, 2 %v, 3 %v", has1, has2, has3)
	}
}

// A write that fails keeps nothing, in memory or on disk.
func TestFailedJournalWriteKeepsNothing(t *testing.T) {
	s, p := open(t)
	if err := os.Mkdir(p+".journal", 0o700); err != nil { // the journal cannot be written
		t.Fatal(err)
	}
	if err := s.Put(rec(1, StateSeen)); err == nil {
		t.Fatal("Put succeeded without its journal")
	}
	if _, ok := s.Get(1); ok {
		t.Fatal("a failed write kept the purchase in memory")
	}
	if err := os.Remove(p + ".journal"); err != nil {
		t.Fatal(err)
	}
	if _, ok := reopen(t, p).Get(1); ok {
		t.Fatal("a failed write kept the purchase on disk")
	}
}

// A journal whose directory did not sync after its creation may be lost to a
// power cut: the write is reported as failed (the caller acts on nothing) and
// undone in memory. Its record stays in the journal until the next fold, as
// the store file kept a write whose directory sync failed before: a kill
// before then reads it back, a record whose act was withheld.
func TestJournalDirectorySyncFailureFailsTheWrite(t *testing.T) {
	s, p := open(t)
	saved := syncDir
	t.Cleanup(func() { syncDir = saved })
	syncDir = func(string) error { return errors.New("directory sync failed") }
	if err := s.Put(rec(1, StateSeen)); !errors.Is(err, journal.ErrNotDurable) {
		t.Fatalf("Put on an unsynced journal: %v", err)
	}
	if _, ok := s.Get(1); ok {
		t.Fatal("the write was not undone in memory")
	}
	if _, ok := reopen(t, p).Get(1); !ok {
		t.Fatal("the journal's record was not read back after a kill")
	}
	syncDir = saved
	if err := s.Put(rec(2, StateSeen)); err != nil {
		t.Fatalf("Put once the directory syncs: %v", err)
	}
}

// Close folds the journal: the store file alone holds the whole store, and a
// file replaced while the bot is stopped (a restored backup) is read.
func TestCloseFoldsTheStore(t *testing.T) {
	s, p := open(t)
	if err := s.Put(rec(1, StateSeen)); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(p) // the store holding purchase 1
	if err != nil {
		t.Fatal(err)
	}
	for id := uint64(2); id <= 3; id++ {
		if err := s.Put(rec(id, StateSeen)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.TripBreaker(2, CauseUnconfirmed); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p + ".journal"); !os.IsNotExist(err) {
		t.Fatalf("the journal is still there after Close: %v", err)
	}
	file, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(s.data)
	if string(file) != string(want) {
		t.Fatalf("store file after Close:\n%s\nwant\n%s", file, want)
	}
	if err := os.WriteFile(p, backup, 0o600); err != nil {
		t.Fatal(err)
	}
	r := reopen(t, p)
	_, has1 := r.Get(1)
	_, has2 := r.Get(2)
	if !has1 || has2 || len(r.BreakerTripped()) != 0 {
		t.Fatal("the restored file was not read")
	}
}

// A store file replaced while the journal holds changes not in it (a restore
// after a kill, without the journal) is refused.
func TestStoreFileReplacedAfterAKillIsRefused(t *testing.T) {
	s, p := open(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	backup, _ := os.ReadFile(p)
	if err := s.Put(rec(1, StateSeen)); err != nil {
		t.Fatal(err)
	}
	// Killed; the operator restores the old file but not its journal.
	if err := os.WriteFile(p, append(backup, ' '), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(p); err == nil || !strings.Contains(err.Error(), "changed while its journal holds 1 changes") {
		t.Fatalf("a replaced store file opened: %v", err)
	}
}

// Every kind of write, then a kill: the store read back from the file and
// its journal is the store the killed process held, and so is the store
// read from the file alone once that Open folded it.
func TestStoreAfterAKillEqualsTheStoreBeforeIt(t *testing.T) {
	s, p := open(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.PinChainTag([32]byte{1}))
	must(s.PinCampaign("campaign"))
	must(s.AddSeen([]Record{rec(1, StateSeen), rec(2, StateSeen), rec(3, StateSeen), rec(4, StateSeen)}, 40))
	must(s.SetLastEthBlock(41))
	must(s.Put(rec(1, StateAcceptSent)))
	must(s.Put(rec(1, StateAccepted)))
	must(s.Put(signed(1)))
	must(s.Put(rec(2, StateForeign)))
	must(s.Release(2))
	must(s.Put(rec(3, StateAcceptSent)))
	_, err := s.ParkUnsigned("parked")
	must(err)
	halted := signed(1)
	halted.State = StateHalted
	must(s.PutAndTrip(halted, CauseRefunded))
	_, err = s.TripBreaker(4, CauseUnconfirmed)
	must(err)
	_, err = s.AckBreaker()
	must(err)
	_, err = s.TripBreaker(4, CauseLateSettle)
	must(err)
	must(s.ResetHotSent("hot", 5))
	must(s.SetHotSentChecked(7))
	must(s.AckHotTx([32]byte{5}, "known"))
	want, _ := json.Marshal(s.data)
	for i := 0; i < 2; i++ {
		got, _ := json.Marshal(reopen(t, p).data)
		if string(got) != string(want) {
			t.Fatalf("store after the kill (open %d):\n%s\nwant\n%s", i+1, got, want)
		}
	}
}
