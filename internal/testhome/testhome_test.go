package testhome

import (
	"os"
	"path/filepath"
	"testing"
)

type runnerFunc func() int

func (f runnerFunc) Run() int { return f() }

// TestRunWritesEnv: the temporary HOME holds .qwid/.env with exactly the
// four values package common reads at init (ruling R23), so a fuzz worker -
// a child process that inherits HOME and runs package init again - starts;
// the directory is removed afterwards and HOME restored.
func TestRunWritesEnv(t *testing.T) {
	before := os.Getenv("HOME")
	var home string
	code := Run(runnerFunc(func() int {
		home = os.Getenv("HOME")
		b, err := os.ReadFile(filepath.Join(home, ".qwid", ".env"))
		if err != nil {
			t.Errorf("no .env: %v", err)
			return 1
		}
		if string(b) != EnvContent {
			t.Errorf(".env is %q, want %q", b, EnvContent)
		}
		return 7
	}))
	if code != 7 {
		t.Fatalf("Run returned %d", code)
	}
	if EnvContent != "DELEGATED_ACCOUNT=1\nREWARD_PERCENTAGE=200\nNODE_IP=127.0.0.1\nHEIGHT_OF_NETWORK=0\n" {
		t.Fatalf("EnvContent %q", EnvContent)
	}
	if home == "" || home == before {
		t.Fatalf("HOME was not replaced: %q", home)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("the temporary HOME %s is left: %v", home, err)
	}
	if os.Getenv("HOME") != before {
		t.Fatalf("HOME not restored: %q", os.Getenv("HOME"))
	}
}
