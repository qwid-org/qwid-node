package logger

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// R2-NETWORK-02: the daily cleanup removes state mismatch dumps older than 7
// days, as it removes old log parts, and keeps everything younger.
func TestDailyCleanupRemovesOldMismatchDumps(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-8 * 24 * time.Hour)
	files := map[string]bool{ // name -> kept
		"state-11-mismatch.txt":   false,
		"state-12-mismatch.txt":   true,
		"mining-2026-01-01-1.log": false,
		"state-13.txt":            true, // the opt-in pre-block dump is not the cleanup's
	}
	for name, kept := range files {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if !kept || name == "state-13.txt" {
			if err := os.Chtimes(p, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	removeOldLogs(dir)
	for name, kept := range files {
		_, err := os.Stat(filepath.Join(dir, name))
		if kept && err != nil {
			t.Errorf("%s removed: %v", name, err)
		}
		if !kept && err == nil {
			t.Errorf("%s older than 7 days was kept", name)
		}
	}
}
