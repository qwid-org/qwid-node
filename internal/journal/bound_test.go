package journal

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// writtenBytes is the bytes this process passed to write(2) so far
// (/proc/self/io wchar); ok is false where the kernel does not report it.
func writtenBytes(t *testing.T) (int64, bool) {
	f, err := os.Open("/proc/self/io")
	if err != nil {
		return 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "wchar: "); ok {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return n, true
		}
	}
	return 0, false
}

// Changes that each add a key to a snapshot above the 1 MiB floor: a fold
// writes the snapshot as it was - at most its log's size - plus what that
// log added, so every byte written, folds included, stays within three times
// the bytes of the changes' records (the mean of the changes that did not
// fold, for every change), plus 64 KiB; changes that only update stay within
// twice (the stores' TestManyChangesWriteAtMostTwiceTheirRecords).
func TestAddingChangesWriteAtMostThriceTheirRecords(t *testing.T) {
	if testing.Short() {
		t.Skip("writes changes until the journal folded twice")
	}
	p := filepath.Join(t.TempDir(), "state.json")
	m := make(map[string]string, 20_000)
	for i := range 20_000 {
		m[fmt.Sprintf("old%06d", i)] = strings.Repeat("v", 100)
	}
	b, _ := json.Marshal(m)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	s := mustOpen(t, p)
	s.syncFile = func(*os.File) error { return nil }
	start := s.j.Folds()
	var total, plain int64 // every byte; the bytes of the changes that did not fold
	k, plainN := 0, 0
	for ; s.j.Folds()-start < 2; k++ {
		if k == 1_000_000 {
			t.Fatal("10^6 changes did not fold the journal twice")
		}
		folds := s.j.Folds()
		before, ok := writtenBytes(t)
		if !ok {
			t.Skip("the kernel does not report the bytes a process wrote (/proc/self/io)")
		}
		s.mustSet(fmt.Sprintf("new%06d", k), strings.Repeat("w", 100))
		after, _ := writtenBytes(t)
		total += after - before
		if s.j.Folds() == folds {
			plain, plainN = plain+after-before, plainN+1
		}
	}
	records := plain * int64(k) / int64(plainN)
	t.Logf("snapshot %d bytes at the start; %d adding changes (records %d bytes) and 2 folds wrote %d bytes, %.2f times their records",
		len(b), k, records, total, float64(total)/float64(records))
	if total > 3*records+64<<10 {
		t.Fatalf("%d adding changes wrote %d bytes, more than three times their records (%d) plus 64 KiB", k, total, records)
	}
}
