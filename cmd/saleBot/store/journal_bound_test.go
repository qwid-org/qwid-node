package store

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

// processWrittenBytes is the bytes this process passed to write(2) so far
// (/proc/self/io wchar); ok is false where the kernel does not report it.
func processWrittenBytes(t *testing.T) (int64, bool) {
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

// openStore opens a store file holding n purchases.
func openStore(t *testing.T, n int) *Store {
	t.Helper()
	p := filepath.Join(t.TempDir(), "store.json")
	data := fileFormat{LastEthBlock: 1, Records: make(map[uint64]Record, n)}
	for i := uint64(1); i <= uint64(n); i++ {
		data.Records[i] = Record{ID: i, Buyer: "0x" + strings.Repeat("ab", 20), QwdAmount: 100, CreatedAt: 1, State: StateSeen}
	}
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// writtenBy is the bytes the process writes while f runs and whether f
// folded the store's journal.
func writtenBy(t *testing.T, s *Store, f func()) (int64, bool) {
	t.Helper()
	folds := s.j.Folds()
	before, ok := processWrittenBytes(t)
	if !ok {
		t.Skip("the kernel does not report the bytes a process wrote (/proc/self/io)")
	}
	f()
	after, _ := processWrittenBytes(t)
	return after - before, s.j.Folds() != folds
}

// A change of the store that does not fold writes what that change needs,
// whatever the store's size: at most 4 KiB at 10^3 and at 10^5 purchases.
func TestAChangeWritesIndependentOfStoreSize(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a store of 10^5 purchases")
	}
	for _, n := range []int{1_000, 100_000} {
		s := openStore(t, n)
		// The store starts folded, so these first changes start a new journal
		// and cannot reach its fold size.
		//
		// The counter is the whole process's (/proc/self/io wchar): a write
		// by anything else in the test binary during the window - a log
		// line, the test runner's own output - is counted too (seen once as
		// exactly one 4,096-byte buffer on top of the change's 541 bytes).
		// So the same change is made to three purchases and the smallest
		// count judged: a cost that grows with the store shows in every one.
		b := int64(-1)
		for id := uint64(1); id <= 3; id++ {
			r, _ := s.Get(id)
			r.State = StateAcceptSent
			w, folded := writtenBy(t, s, func() {
				if err := s.Put(r); err != nil {
					t.Fatal(err)
				}
			})
			if folded {
				t.Fatalf("the measured change at %d purchases folded the journal", n)
			}
			if b < 0 || w < b {
				b = w
			}
		}
		t.Logf("one change at %d purchases wrote %d bytes", n, b)
		if b > 4096 {
			t.Fatalf("one change at %d purchases wrote %d bytes: the cost grows with the store", n, b)
		}
	}
}

// Over many changes that update existing purchases, the folds they trigger at
// most double what the records themselves write: every byte written, folds
// included, stays within twice the bytes of the changes' records (the mean of
// the changes that did not fold, for every change), plus 64 KiB. Changes that
// add entries to a snapshot above 1 MiB write up to three times their
// records (internal/journal TestAddingChangesWriteAtMostThriceTheirRecords).
func TestManyChangesWriteAtMostTwiceTheirRecords(t *testing.T) {
	if testing.Short() {
		t.Skip("writes changes until the journal folded twice")
	}
	s := openStore(t, 1_000)
	start := s.j.Folds()
	var total, plain int64 // every byte; the bytes of the changes that did not fold
	k, plainN := 0, 0
	for ; s.j.Folds()-start < 2; k++ {
		if k == 100_000 {
			t.Fatal("10^5 changes did not fold the journal twice")
		}
		r, _ := s.Get(uint64(k%1_000 + 1))
		r.Note = fmt.Sprintf("change %09d", k)
		b, folded := writtenBy(t, s, func() {
			if err := s.Put(r); err != nil {
				t.Fatal(err)
			}
		})
		total += b
		if !folded {
			plain, plainN = plain+b, plainN+1
		}
	}
	records := plain * int64(k) / int64(plainN)
	limit := 2*records + 64<<10
	t.Logf("%d changes (records %d bytes) and %d folds wrote %d bytes, %.2f times their records", k, records, s.j.Folds()-start, total, float64(total)/float64(records))
	if total > limit {
		t.Fatalf("%d changes wrote %d bytes, more than twice their records (%d) plus 64 KiB", k, total, records)
	}
}
