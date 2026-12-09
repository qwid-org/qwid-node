package pubkeys

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// clearSchemeRecords empties PB, PS, PC and the registration journal.
func clearSchemeRecords(t *testing.T) {
	t.Helper()
	for _, p := range [][2]byte{common.SchemeBreaksDBPrefix, common.RetiredSchemesDBPrefix,
		common.SchemeChangesDBPrefix, common.PubKeyRegistrationJournalDBPrefix} {
		keys, err := database.MainDB.LoadAllKeys(p[:])
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range keys {
			if err := database.MainDB.Delete(k); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestPCRecordReadWrite (stage 3E section 7): the scheme-change record holds
// one entry per changing block, ascending; LastSchemeChangeAsOf answers the
// latest at or below a height, 0 with none; no journal (PJ) entry is written.
func TestPCRecordReadWrite(t *testing.T) {
	clearSchemeRecords(t)
	if c, err := LastSchemeChangeAsOf(NoHeightLimit); err != nil || c != 0 {
		t.Fatalf("no record: (%d, %v), want (0, nil)", c, err)
	}
	changes := []struct {
		h    int64
		kind byte
	}{{10, SchemeChangePausePrimary}, {20, SchemeChangeReplacePrimary}, {30, SchemeChangeUnpausePrimary}, {40, SchemeChangeReplaceSpare}}
	// Written out of order: the record keeps them ascending.
	for _, i := range []int{2, 0, 3, 1} {
		if err := RecordSchemeChange(changes[i].h, changes[i].kind); err != nil {
			t.Fatalf("RecordSchemeChange(%d, %d): %v", changes[i].h, changes[i].kind, err)
		}
	}
	// The same block applied again changes nothing.
	if err := RecordSchemeChange(30, SchemeChangeUnpausePrimary); err != nil {
		t.Fatal(err)
	}
	rec, err := database.MainDB.Get(common.SchemeChangesDBPrefix[:])
	if err != nil || len(rec) != 4*9 {
		t.Fatalf("record: %x, %v; want 4 entries of 9 bytes", rec, err)
	}
	for i, c := range changes {
		if h := common.GetInt64FromByte(rec[9*i : 9*i+8]); h != c.h || rec[9*i+8] != c.kind {
			t.Fatalf("entry %d: (%d, %d), want (%d, %d)", i, h, rec[9*i+8], c.h, c.kind)
		}
	}
	for _, q := range []struct{ asOf, want int64 }{
		{0, 0}, {9, 0}, {10, 10}, {19, 10}, {20, 20}, {29, 20}, {30, 30}, {39, 30}, {40, 40}, {41, 40}, {NoHeightLimit, 40},
	} {
		if c, err := LastSchemeChangeAsOf(q.asOf); err != nil || c != q.want {
			t.Errorf("LastSchemeChangeAsOf(%d) = (%d, %v), want %d", q.asOf, c, err, q.want)
		}
	}
	if keys, err := database.MainDB.LoadAllKeys(common.PubKeyRegistrationJournalDBPrefix[:]); err != nil || len(keys) != 0 {
		t.Fatalf("journal entries written: %d, %v", len(keys), err)
	}
	for _, bad := range []byte{0, 5} {
		if err := RecordSchemeChange(50, bad); err == nil {
			t.Errorf("kind %d recorded", bad)
		}
	}
	// Dropping above a height keeps the entries at or below it.
	if err := DropSchemeChangesAbove(25); err != nil {
		t.Fatal(err)
	}
	if c, err := LastSchemeChangeAsOf(NoHeightLimit); err != nil || c != 20 {
		t.Fatalf("after DropSchemeChangesAbove(25): (%d, %v), want 20", c, err)
	}
	if err := DropSchemeChangesAbove(0); err != nil {
		t.Fatal(err)
	}
	if c, err := LastSchemeChangeAsOf(NoHeightLimit); err != nil || c != 0 {
		t.Fatalf("after DropSchemeChangesAbove(0): (%d, %v), want 0", c, err)
	}
	clearSchemeRecords(t)
}

// TestPCReadFaultIsLocal: a record that cannot be read or decoded is an
// error wrapping ErrRegistryRead - never "no change" - for the reader, the
// writers and SchemeRecordsReadable; the writers write nothing on it.
func TestPCReadFaultIsLocal(t *testing.T) {
	clearSchemeRecords(t)
	for name, bad := range map[string][]byte{
		"10 bytes": make([]byte, 10),
		"kind 5":   append(common.GetByteInt64(7), 5),
		"kind 0":   append(common.GetByteInt64(7), 0),
	} {
		if err := database.MainDB.Put(common.SchemeChangesDBPrefix[:], bad); err != nil {
			t.Fatal(err)
		}
		if c, err := LastSchemeChangeAsOf(NoHeightLimit); !errors.Is(err, ErrRegistryRead) || c != 0 {
			t.Errorf("%s: LastSchemeChangeAsOf = (%d, %v), want ErrRegistryRead", name, c, err)
		}
		if err := SchemeRecordsReadable(); !errors.Is(err, ErrRegistryRead) {
			t.Errorf("%s: SchemeRecordsReadable = %v", name, err)
		}
		if err := RecordSchemeChange(8, SchemeChangeReplaceSpare); !errors.Is(err, ErrRegistryRead) {
			t.Errorf("%s: RecordSchemeChange = %v", name, err)
		}
		if err := DropSchemeChangesAbove(0); !errors.Is(err, ErrRegistryRead) {
			t.Errorf("%s: DropSchemeChangesAbove = %v", name, err)
		}
		if got, err := database.MainDB.Get(common.SchemeChangesDBPrefix[:]); err != nil || string(got) != string(bad) {
			t.Errorf("%s: a writer rewrote the record: %x", name, got)
		}
	}
	clearSchemeRecords(t)
	if err := RecordSchemeChange(8, SchemeChangeReplaceSpare); err != nil {
		t.Fatal(err)
	}
	restore := database.FailReadsForTest(common.SchemeChangesDBPrefix)
	c, err := LastSchemeChangeAsOf(NoHeightLimit)
	rerr := SchemeRecordsReadable()
	werr := RecordSchemeChange(9, SchemeChangePausePrimary)
	derr := DropSchemeChangesAbove(0)
	restore()
	if !errors.Is(err, ErrRegistryRead) || !errors.Is(err, database.ErrInjectedReadFault) || c != 0 {
		t.Fatalf("read fault: LastSchemeChangeAsOf = (%d, %v)", c, err)
	}
	for name, e := range map[string]error{"SchemeRecordsReadable": rerr, "RecordSchemeChange": werr, "DropSchemeChangesAbove": derr} {
		if !errors.Is(e, ErrRegistryRead) {
			t.Errorf("read fault: %s = %v", name, e)
		}
	}
	if c, err := LastSchemeChangeAsOf(NoHeightLimit); err != nil || c != 8 {
		t.Fatalf("after the fault: (%d, %v), want the untouched entry at 8", c, err)
	}
	clearSchemeRecords(t)
}

// TestRetiredSchemeNamesAsOf: the names retired at or below a height, in
// block order; a read fault is ErrRegistryRead with no names.
func TestRetiredSchemeNamesAsOf(t *testing.T) {
	clearSchemeRecords(t)
	if names, err := RetiredSchemeNamesAsOf(NoHeightLimit); err != nil || len(names) != 0 {
		t.Fatalf("none: (%v, %v)", names, err)
	}
	for _, r := range []struct {
		h    int64
		name string
	}{{10, "A"}, {20, "B"}} {
		if err := RecordRetiredScheme(r.h, r.name); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []struct {
		asOf int64
		want string
	}{{9, ""}, {10, "A"}, {19, "A"}, {20, "AB"}, {NoHeightLimit, "AB"}} {
		names, err := RetiredSchemeNamesAsOf(q.asOf)
		got := ""
		for _, n := range names {
			got += n
		}
		if err != nil || got != q.want {
			t.Errorf("RetiredSchemeNamesAsOf(%d) = (%v, %v), want %q", q.asOf, names, err, q.want)
		}
	}
	restore := database.FailReadsForTest(common.RetiredSchemesDBPrefix)
	names, err := RetiredSchemeNamesAsOf(NoHeightLimit)
	restore()
	if !errors.Is(err, ErrRegistryRead) || names != nil {
		t.Fatalf("read fault: (%v, %v)", names, err)
	}
	clearSchemeRecords(t)
}
