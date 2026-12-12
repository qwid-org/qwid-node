package store

import (
	"bufio"
	"encoding/json"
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

// bytesForOneChange opens a store holding n purchases and returns what one
// change of one purchase writes.
func bytesForOneChange(t *testing.T, n int) int64 {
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
	r, _ := s.Get(1)
	r.State = StateAcceptSent
	before, ok := processWrittenBytes(t)
	if !ok {
		t.Skip("the kernel does not report the bytes a process wrote (/proc/self/io)")
	}
	if err := s.Put(r); err != nil {
		t.Fatal(err)
	}
	after, _ := processWrittenBytes(t)
	return after - before
}

// One change of the store writes what that change needs, not the whole
// store: the bytes for one change at 10^5 purchases stay within a record's
// worth of those at 10^3.
func TestOneChangeWritesIndependentOfStoreSize(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a store of 10^5 purchases")
	}
	small := bytesForOneChange(t, 1_000)
	large := bytesForOneChange(t, 100_000)
	t.Logf("bytes written for one change: %d at 10^3 purchases, %d at 10^5", small, large)
	if large > small+4096 {
		t.Fatalf("one change at 10^5 purchases wrote %d bytes, at 10^3 %d: the cost grows with the store", large, small)
	}
}
