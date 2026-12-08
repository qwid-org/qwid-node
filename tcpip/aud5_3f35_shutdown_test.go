package tcpip

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

// A subprocess lets this test exercise the actual process signal handler.
func TestOneInterruptReachesEveryShutdownWaiter(t *testing.T) {
	const child = "QWID_TEST_SHUTDOWN_BROADCAST"
	if os.Getenv(child) != "1" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestOneInterruptReachesEveryShutdownWaiter$")
		cmd.Env = append(os.Environ(), child+"=1")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("shutdown probe: %v\n%s", err, output)
		}
		return
	}
	const waiters = 8
	received := make(chan struct{}, waiters)
	for i := 0; i < waiters; i++ {
		go func() { <-Quit; received <- struct{}{} }()
	}
	process, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err := process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(2 * time.Second)
	for i := 0; i < waiters; i++ {
		select {
		case <-received:
		case <-deadline:
			t.Fatalf("only %d of %d waiters received shutdown", i, waiters)
		}
	}
}
