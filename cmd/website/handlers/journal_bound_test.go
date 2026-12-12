package handlers

import (
	"bufio"
	"encoding/json"
	"fmt"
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

// bytesForOneChange starts a registry holding n accounts and returns what
// one change of one account (a recorded opening, the save an act follows)
// writes.
func bytesForOneChange(t *testing.T, n int) int64 {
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
	before, ok := processWrittenBytes(t)
	if !ok {
		t.Skip("the kernel does not report the bytes a process wrote (/proc/self/io)")
	}
	if err := Users.RecordOpening("user000000@example.com", strings.Repeat("cd", 32), 7); err != nil {
		t.Fatal(err)
	}
	after, _ := processWrittenBytes(t)
	return after - before
}

// One change of the registry writes what that change needs, not the whole
// registry: the bytes for one change at 10^5 accounts stay within a record's
// worth of those at 10^3.
func TestOneChangeWritesIndependentOfRegistrySize(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a registry of 10^5 accounts")
	}
	small := bytesForOneChange(t, 1_000)
	large := bytesForOneChange(t, 100_000)
	t.Logf("bytes written for one change: %d at 10^3 accounts, %d at 10^5", small, large)
	if large > small+4096 {
		t.Fatalf("one change at 10^5 accounts wrote %d bytes, at 10^3 %d: the cost grows with the registry", large, small)
	}
}
