package handlers

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/logger"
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

// openRegistry starts the registry on a users.json of n accounts.
func openRegistry(t *testing.T, n int) {
	t.Helper()
	logger.InitLogger()
	dir := t.TempDir()
	users := make(map[string]*UserEntry, n)
	for i := 0; i < n; i++ {
		users[fmt.Sprintf("user%06d@example.com", i)] = &UserEntry{
			PasswordHash: strings.Repeat("h", 60),
			Address:      strings.Repeat("ab", 20),
			CreatedAt:    "2026-12-11T00:00:00Z",
			Email:        fmt.Sprintf("user%06d@example.com", i),
		}
	}
	b, err := json.Marshal(users)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "users.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	saved := Users
	t.Cleanup(func() { Users = saved })
	if err := InitUserRegistry(dir); err != nil {
		t.Fatal(err)
	}
}

// writtenBy is the bytes the process writes while f runs and whether f
// folded the registry's journal.
func writtenBy(t *testing.T, f func()) (int64, bool) {
	t.Helper()
	folds := Users.j.Folds()
	before, ok := processWrittenBytes(t)
	if !ok {
		t.Skip("the kernel does not report the bytes a process wrote (/proc/self/io)")
	}
	f()
	after, _ := processWrittenBytes(t)
	return after - before, Users.j.Folds() != folds
}

// A change of the registry that does not fold writes what that change needs,
// whatever the registry's size: at most 4 KiB at 10^3 and at 10^5 accounts.
func TestAChangeWritesIndependentOfRegistrySize(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a registry of 10^5 accounts")
	}
	for _, n := range []int{1_000, 100_000} {
		openRegistry(t, n)
		// The registry starts folded, so this first change starts a new
		// journal and cannot reach its fold size.
		// Two changes, the smaller figure: go test logs the files a test opens
		// through a 4 KiB buffer of its own, whose flush can fall into one of
		// two consecutive changes, never into both.
		b := int64(math.MaxInt64)
		for _, user := range []string{"user000000@example.com", "user000001@example.com"} {
			w, folded := writtenBy(t, func() {
				if err := recordOpening(user, strings.Repeat("cd", 32), 7); err != nil {
					t.Fatal(err)
				}
			})
			if folded {
				t.Fatalf("the measured change at %d accounts folded the journal", n)
			}
			b = min(b, w)
		}
		t.Logf("one change at %d accounts wrote %d bytes", n, b)
		if b > 4096 {
			t.Fatalf("one change at %d accounts wrote %d bytes: the cost grows with the registry", n, b)
		}
	}
}

// Over many changes that update existing accounts, the folds they trigger at
// most double what the records themselves write: every byte written, folds
// included, stays within twice the bytes of the changes' records (the mean of
// the changes that did not fold, for every change), plus 64 KiB. Changes that
// add entries to a snapshot above 1 MiB write up to three times their
// records (internal/journal TestAddingChangesWriteAtMostThriceTheirRecords).
func TestManyChangesWriteAtMostTwiceTheirRecords(t *testing.T) {
	if testing.Short() {
		t.Skip("writes changes until the journal folded twice")
	}
	openRegistry(t, 1_000)
	start := Users.j.Folds()
	var total, plain int64 // every byte; the bytes of the changes that did not fold
	k, plainN := 0, 0
	for ; Users.j.Folds()-start < 2; k++ {
		if k == 100_000 {
			t.Fatal("10^5 changes did not fold the journal twice")
		}
		name := fmt.Sprintf("user%06d@example.com", k%1_000)
		b, folded := writtenBy(t, func() {
			if err := recordOpening(name, fmt.Sprintf("%064x", k), int64(1_000_000+k)); err != nil {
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
	t.Logf("%d changes (records %d bytes) and %d folds wrote %d bytes, %.2f times their records", k, records, Users.j.Folds()-start, total, float64(total)/float64(records))
	if total > limit {
		t.Fatalf("%d changes wrote %d bytes, more than twice their records (%d) plus 64 KiB", k, total, records)
	}
}
