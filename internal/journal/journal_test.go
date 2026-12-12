package journal

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// kv is a toy store on the journal: a map, its snapshot the map's JSON, a
// change {key: value}.
type kv struct {
	t         *testing.T
	path      string
	m         map[string]string
	j         *Journal
	writeSnap func(path string, data []byte) error
	syncFile  func(*os.File) error
	syncDir   func(string) error
	warnings  []string
}

func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return dirSync(filepath.Dir(path))
}

func dirSync(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func openKV(t *testing.T, path string) (*kv, error) {
	s := &kv{t: t, path: path, m: map[string]string{}, writeSnap: writeAtomic,
		syncFile: (*os.File).Sync, syncDir: dirSync}
	j, snap, changes, err := Open(path, Options{
		Snapshot:      func() ([]byte, error) { return json.Marshal(s.m) },
		WriteSnapshot: func(p string, d []byte) error { return s.writeSnap(p, d) },
		SyncFile:      func(f *os.File) error { return s.syncFile(f) },
		SyncDir:       func(d string) error { return s.syncDir(d) },
		Perm:          0o600,
		Logf:          func(f string, a ...any) { s.warnings = append(s.warnings, fmt.Sprintf(f, a...)) },
	})
	if err != nil {
		return nil, err
	}
	if snap != nil {
		if err := json.Unmarshal(snap, &s.m); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range changes {
		var d map[string]string
		if err := json.Unmarshal(c, &d); err != nil {
			t.Fatal(err)
		}
		maps.Copy(s.m, d)
	}
	s.j = j
	return s, nil
}

func mustOpen(t *testing.T, path string) *kv {
	t.Helper()
	s, err := openKV(t, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.j.Fold(); err != nil {
		t.Fatal(err)
	}
	return s
}

// set changes one key as the stores do: in memory, then the record; an
// append error other than ErrNotDurable undoes the change.
func (s *kv) set(k, v string) error {
	old, had := s.m[k]
	s.m[k] = v
	b, _ := json.Marshal(map[string]string{k: v})
	err := s.j.Append(b)
	if err != nil && !errors.Is(err, ErrNotDurable) {
		if had {
			s.m[k] = old
		} else {
			delete(s.m, k)
		}
	}
	return err
}

func (s *kv) mustSet(k, v string) {
	s.t.Helper()
	if err := s.set(k, v); err != nil {
		s.t.Fatal(err)
	}
}

func sameState(t *testing.T, got, want map[string]string) {
	t.Helper()
	if !maps.Equal(got, want) {
		t.Fatalf("state after restart %v, want %v", got, want)
	}
}

func snapshotState(t *testing.T, path string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestChangesSurviveAKillAndAreFoldedAtStart(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	s := mustOpen(t, p)
	s.mustSet("a", "1")
	s.mustSet("b", "2")
	s.mustSet("a", "3")
	want := maps.Clone(s.m)
	// kill: no fold
	r := mustOpen(t, p)
	sameState(t, r.m, want)
	sameState(t, snapshotState(t, p), want)
	if _, err := os.Stat(p + ".journal"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the start fold left the journal: %v", err)
	}
}

func TestStopFoldsAndStartWritesNothing(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "state.json")
	s := mustOpen(t, p)
	s.mustSet("a", "1")
	if err := s.j.Fold(); err != nil {
		t.Fatal(err)
	}
	sameState(t, snapshotState(t, p), s.m)
	before, _ := os.Stat(p)
	r := mustOpen(t, p)
	after, _ := os.Stat(p)
	ents, _ := os.ReadDir(dir)
	if !after.ModTime().Equal(before.ModTime()) || len(ents) != 2 || ents[1].Name() != "state.json.journal.lock" {
		t.Fatalf("a start with nothing to fold wrote: %v", ents)
	}
	sameState(t, r.m, map[string]string{"a": "1"})
}

// logWithThree makes a log of three changes and returns its bytes and where
// each record starts.
func logWithThree(t *testing.T) (string, []byte, []int) {
	p := filepath.Join(t.TempDir(), "state.json")
	s := mustOpen(t, p)
	for _, k := range []string{"a", "b", "c"} {
		s.mustSet(k, k)
	}
	b, err := os.ReadFile(p + ".journal")
	if err != nil {
		t.Fatal(err)
	}
	recs, _, err := parse(b)
	if err != nil || len(recs) != 4 {
		t.Fatalf("%d records, %v", len(recs), err)
	}
	var starts []int
	off := 0
	for _, r := range recs {
		starts = append(starts, off)
		off += headerLen + 1 + len(r.data)
	}
	return p, b, starts
}

func TestTornTailIsDropped(t *testing.T) {
	cases := map[string]func(b []byte, last int) []byte{
		"short header":  func(b []byte, last int) []byte { return b[:last+7] },
		"short payload": func(b []byte, last int) []byte { return b[:len(b)-3] },
		"zeros instead": func(b []byte, last int) []byte { return append(b[:last], make([]byte, 4096)...) },
		"zeroed record": func(b []byte, last int) []byte {
			clear(b[last:])
			return b
		},
		"bad payload at the end": func(b []byte, last int) []byte {
			b[len(b)-1] ^= 1
			return b
		},
		"bad header, nothing after": func(b []byte, last int) []byte {
			b = b[:last+headerLen]
			b[last] ^= 0x80
			return b
		},
	}
	for name, cut := range cases {
		t.Run(name, func(t *testing.T) {
			p, b, starts := logWithThree(t)
			if err := os.WriteFile(p+".journal", cut(b, starts[3]), 0o600); err != nil {
				t.Fatal(err)
			}
			r, err := openKV(t, p)
			if err != nil {
				t.Fatalf("a torn tail refused the load: %v", err)
			}
			sameState(t, r.m, map[string]string{"a": "a", "b": "b"})
			if len(r.warnings) == 0 || !strings.Contains(r.warnings[0], "cut short") {
				t.Fatalf("no warning for the dropped tail: %v", r.warnings)
			}
			r.mustSet("d", "d") // appends after the cut
			r2 := mustOpen(t, p)
			sameState(t, r2.m, map[string]string{"a": "a", "b": "b", "d": "d"})
		})
	}
}

// A torn tail that Open cannot cut off durably refuses the open: the journal
// is not reopened for appends while bytes past its last whole record may stay.
// A later start, whose cut succeeds, keeps every whole record.
func TestTornTailThatCannotBeCutRefusesTheOpen(t *testing.T) {
	p, b, _ := logWithThree(t)
	if err := os.WriteFile(p+".journal", b[:len(b)-3], 0o600); err != nil {
		t.Fatal(err)
	}
	failed := errors.New("injected sync failure")
	_, _, _, err := Open(p, Options{
		Snapshot:      func() ([]byte, error) { return nil, errors.New("not called") },
		WriteSnapshot: func(string, []byte) error { return errors.New("not called") },
		SyncFile:      func(*os.File) error { return failed },
		SyncDir:       dirSync,
		Perm:          0o600,
		Logf:          func(string, ...any) {},
	})
	if !errors.Is(err, failed) || !strings.Contains(err.Error(), "dropping its torn last record") {
		t.Fatalf("open whose cut of a torn tail did not sync: %v", err)
	}
	r := mustOpen(t, p)
	sameState(t, r.m, map[string]string{"a": "a", "b": "b"})
}

func TestDamageBeforeTheTailRefusesTheLoad(t *testing.T) {
	cases := map[string]func(b []byte, mid int){
		"length bit":       func(b []byte, mid int) { b[mid+3] ^= 1 },
		"length checksum":  func(b []byte, mid int) { b[mid+5] ^= 1 },
		"payload checksum": func(b []byte, mid int) { b[mid+9] ^= 1 },
		"payload byte":     func(b []byte, mid int) { b[mid+headerLen+2] ^= 1 },
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			p, b, starts := logWithThree(t)
			damage(b, starts[2])
			if err := os.WriteFile(p+".journal", b, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := openKV(t, p); err == nil || !strings.Contains(err.Error(), "damaged") {
				t.Fatalf("a damaged middle record loaded: %v", err)
			}
		})
	}
}

func TestFailedAppendKeepsNothing(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	s := mustOpen(t, p)
	s.mustSet("a", "1")
	s.syncFile = func(*os.File) error { return errors.New("disk full") }
	if err := s.set("b", "2"); err == nil || errors.Is(err, ErrNotDurable) {
		t.Fatalf("a failed fsync answered %v", err)
	}
	if _, ok := s.m["b"]; ok {
		t.Fatal("a change that is not on disk stayed in memory")
	}
	s.syncFile = (*os.File).Sync
	s.mustSet("c", "3")
	r := mustOpen(t, p)
	sameState(t, r.m, map[string]string{"a": "1", "c": "3"})
}

func TestNotDurableLogKeepsTheChange(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	s := mustOpen(t, p)
	s.syncDir = func(string) error { return errors.New("directory sync failed") }
	if err := s.set("a", "1"); !errors.Is(err, ErrNotDurable) {
		t.Fatalf("the log's creation answered %v", err)
	}
	if err := s.set("b", "2"); !errors.Is(err, ErrNotDurable) {
		t.Fatalf("the owed directory sync was not retried: %v", err)
	}
	s.syncDir = dirSync
	if err := s.set("c", "3"); err != nil {
		t.Fatal(err)
	}
	r := mustOpen(t, p)
	sameState(t, r.m, map[string]string{"a": "1", "b": "2", "c": "3"})
}

func TestLogThatCannotBeCutRefusesLaterAppends(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	s := mustOpen(t, p)
	s.mustSet("a", "1")
	s.j.f.Close() // the write and the cut both fail
	if err := s.set("b", "2"); err == nil {
		t.Fatal("append on a dead log")
	}
	if err := s.set("c", "3"); err == nil || !strings.Contains(err.Error(), "restart") {
		t.Fatalf("a log with a failed append in it took another: %v", err)
	}
	r := mustOpen(t, p)
	sameState(t, r.m, map[string]string{"a": "1"})
}

// A kill between any two fold steps - after the marker, inside the snapshot
// write, after the snapshot, after the log is gone - loses nothing.
func TestKillBetweenFoldSteps(t *testing.T) {
	kills := map[string]func(path string, data []byte) error{
		"after the marker": func(string, []byte) error { return errors.New("killed") },
		"before the rename": func(path string, data []byte) error {
			_ = os.WriteFile(path+".tmp", data, 0o600)
			return errors.New("killed")
		},
		"after the snapshot": func(path string, data []byte) error {
			if err := writeAtomic(path, data); err != nil {
				return err
			}
			return errors.New("killed")
		},
		"after the fold": writeAtomic,
	}
	for name, kill := range kills {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "state.json")
			s := mustOpen(t, p)
			s.mustSet("a", "1")
			s.mustSet("b", "2")
			want := maps.Clone(s.m)
			s.writeSnap = kill
			_ = s.j.Fold()
			r := mustOpen(t, p)
			sameState(t, r.m, want)
		})
	}
}

// A fold that failed - before or after its snapshot - leaves its marker in
// the log, and the changes appended after it are still replayed.
func TestChangesAfterFailedFoldsAreReplayed(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	s := mustOpen(t, p)
	s.mustSet("a", "1")
	s.writeSnap = func(string, []byte) error { return errors.New("disk full") }
	if err := s.j.Fold(); err == nil {
		t.Fatal("fold did not fail")
	}
	s.mustSet("b", "2")
	s.writeSnap = func(path string, data []byte) error {
		if err := writeAtomic(path, data); err != nil {
			return err
		}
		return errors.New("directory sync failed")
	}
	if err := s.j.Fold(); err == nil {
		t.Fatal("fold did not fail")
	}
	s.mustSet("c", "3")
	s.mustSet("a", "4")
	want := maps.Clone(s.m)
	r := mustOpen(t, p) // kill
	sameState(t, r.m, want)
}

func TestHandEditAfterACleanStopIsRead(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	s := mustOpen(t, p)
	s.mustSet("a", "1")
	if err := s.j.Fold(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"a": "edited"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := mustOpen(t, p)
	sameState(t, r.m, map[string]string{"a": "edited"})
	r.mustSet("b", "2")
	r2 := mustOpen(t, p) // kill after a change on the edited file
	sameState(t, r2.m, map[string]string{"a": "edited", "b": "2"})
}

func TestHandEditWhileTheJournalHoldsChangesIsRefused(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	s := mustOpen(t, p)
	s.mustSet("a", "1")
	// kill, then an edit
	if err := os.WriteFile(p, []byte(`{"a": "edited"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := openKV(t, p)
	if err == nil || !strings.Contains(err.Error(), "state.json changed while its journal holds 1 changes not in it - restore the pair, start and stop once, then edit") {
		t.Fatalf("an edit beside unfolded changes loaded: %v", err)
	}
}

func TestLogFoldsAtItsSize(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	s := mustOpen(t, p)
	v := strings.Repeat("v", 1000)
	for i := 0; s.j.Folds() == 0; i++ {
		if i > 2000 {
			t.Fatal("no fold after 2 MB of changes")
		}
		s.mustSet(fmt.Sprint(i%10), v)
	}
	if st, err := os.Stat(p + ".journal"); err == nil && st.Size() >= minFold {
		t.Fatalf("log of %d bytes after the fold", st.Size())
	}
	sameState(t, snapshotState(t, p), s.m)
}

// The fold's removal of the log is synced: a log a power cut brings back
// would refuse a hand edit made after the stop.
func TestFoldSyncsTheLogsRemoval(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	s := mustOpen(t, p)
	s.mustSet("a", "1")
	syncedWithoutLog := false
	s.syncDir = func(d string) error {
		_, err := os.Stat(p + ".journal")
		syncedWithoutLog = syncedWithoutLog || errors.Is(err, os.ErrNotExist)
		return dirSync(d)
	}
	if err := s.j.Fold(); err != nil {
		t.Fatal(err)
	}
	if !syncedWithoutLog {
		t.Fatal("the fold removed the log without syncing its directory")
	}
}

// A kill after a fold wrote its snapshot, before it removed the log, leaves a
// log every change of which is in the snapshot: the next start removes it,
// so a hand edit made after that start's stop is read - even when nothing
// changed in between.
func TestStartRemovesALogItsSnapshotHolds(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	s := mustOpen(t, p)
	s.mustSet("a", "1")
	s.writeSnap = func(path string, data []byte) error {
		if err := writeAtomic(path, data); err != nil {
			return err
		}
		return errors.New("killed")
	}
	_ = s.j.Fold()
	r := mustOpen(t, p) // start, and stop with nothing changed
	sameState(t, r.m, map[string]string{"a": "1"})
	if err := r.j.Fold(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p + ".journal"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the folded log is still there after a start and a stop: %v", err)
	}
	if err := os.WriteFile(p, []byte(`{"a": "edited"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sameState(t, mustOpen(t, p).m, map[string]string{"a": "edited"})
}
