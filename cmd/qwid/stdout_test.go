package main

import (
	"bytes"
	"os"
	"os/exec"
	"testing"
)

// What the program answers is alone on stdout: here a wrong command line, which
// has no answer. TestMain gave the test a HOME of its own.
func TestStdoutHoldsOnlyTheAnswer(t *testing.T) {
	if os.Getenv("QWID_TEST_MAIN") != "" {
		os.Args = []string{"qwid", "read", "x"}
		main()
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestStdoutHoldsOnlyTheAnswer$")
	cmd.Env = append(os.Environ(), "QWID_TEST_MAIN=1")
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); cmd.ProcessState.ExitCode() != 2 {
		t.Fatalf("%v: %s", err, errs.Bytes())
	}
	if out.Len() != 0 || !bytes.Contains(errs.Bytes(), []byte("usage: qwid")) {
		t.Fatalf("stdout: %q", out.Bytes())
	}
}
