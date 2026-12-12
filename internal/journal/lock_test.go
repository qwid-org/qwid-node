package journal

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestLockHelperProcess is the second process of TestSecondProcessIsRefused.
func TestLockHelperProcess(t *testing.T) {
	p := os.Getenv("JOURNAL_LOCK_HELPER")
	if p == "" {
		t.Skip("run by TestSecondProcessIsRefused")
	}
	if _, err := openKV(t, p); err != nil {
		os.Stdout.WriteString("refused: " + err.Error() + "\n")
		os.Exit(3)
	}
	os.Stdout.WriteString("opened\n")
}

// A second process opening a snapshot whose journal another holds is
// refused at once, and the first goes on.
func TestSecondProcessIsRefused(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	s := mustOpen(t, p)
	s.mustSet("a", "1")
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockHelperProcess$")
	cmd.Env = append(os.Environ(), "JOURNAL_LOCK_HELPER="+p)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 || !strings.Contains(string(out), "refused: another process holds "+p) {
		t.Fatalf("a second process on the same journal: %v\n%s", err, out)
	}
	s.mustSet("b", "2")
	sameState(t, mustOpen(t, p).m, map[string]string{"a": "1", "b": "2"})
}
