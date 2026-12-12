package blocks

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// ResetMismatchDumpsForTest forgets the heights this process dumped a
// mismatch at (highestDumpedMismatch is process-global) until t ends.
func ResetMismatchDumpsForTest(t *testing.T) {
	t.Helper()
	dumpedMismatchMu.Lock()
	saved, savedTime := highestDumpedMismatch, lastMismatchTime
	lastMismatchTime = time.Time{}
	highestDumpedMismatch = -1
	dumpedMismatchMu.Unlock()
	t.Cleanup(func() {
		dumpedMismatchMu.Lock()
		highestDumpedMismatch, lastMismatchTime = saved, savedTime
		dumpedMismatchMu.Unlock()
	})
}

// ElapseMismatchIntervalForTest moves the last dump outside the rate limit.
func ElapseMismatchIntervalForTest() {
	dumpedMismatchMu.Lock()
	defer dumpedMismatchMu.Unlock()
	lastMismatchTime = lastMismatchTime.Add(-time.Minute)
}

// TestResearchR3StateMismatchDumpSize is run 3's r3-state test
// (audit/2026-12-09/lanes/r3-state/tests/research_r3_state_evm_test.go),
// kept passing under fix plan 03's dump rule (R2-NETWORK-02): a mismatch is
// still dumped once, at a new height.
func TestResearchR3StateMismatchDumpSize(t *testing.T) {
	ResetMismatchDumpsForTest(t)
	_ = evmTestSender(t)
	defer account.TakeWriterForTest()()
	indexTestBlock(t, 10)
	if err := PersistState(10); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("QWID_STATE_DUMP_DIR", "")
	const n = 20_000
	for i := 0; i < n; i++ {
		var a [common.AddressLength]byte
		a[0], a[1], a[2], a[19] = 0x55, byte(i>>8), byte(i), 0x01
		account.SetBalance(a, int64(1000+i))
	}
	bad := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 11}}}
	if err := VerifyStateRoot(bad); err == nil {
		t.Fatal("a wrong state root passed")
	}
	fi, err := os.Stat(filepath.Join(home, ".qwid", "logs", "state-11-mismatch.txt"))
	if err != nil {
		t.Fatalf("no dump: %v", err)
	}
	t.Logf("mismatch dump with %d changed accounts since E: %d bytes (%.0f bytes per changed record)", n, fi.Size(), float64(fi.Size())/n)
	if err := VerifyStateRoot(bad); err == nil {
		t.Fatal("a wrong state root passed")
	}
	bad.BaseBlock.BaseHeader.Height = 12
	_ = VerifyStateRoot(bad)
	entries, _ := os.ReadDir(filepath.Join(home, ".qwid", "logs"))
	t.Logf("files after mismatches at heights 11, 11, 12: %d", len(entries))
}
