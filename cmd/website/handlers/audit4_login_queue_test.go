package handlers

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"
)

// Audit 2026-12-19 round 4 (C-1): untrusted logins to ONE account were
// charged only to their sources and then queued on the account's credential
// lock, each holding it for a password hash or, with the general KDF slots
// busy, for the whole wait for a slot. The owner's trusted-device login,
// which skips the limiter and may use the reserved slot, sat behind all of
// them on that lock. At most maxQueuedUntrustedLogins untrusted logins of one
// account may now wait for or hold its lock; the rest are answered busy at
// once.
func TestFloodOnOneAccountDoesNotHoldItsTrustedOwner(t *testing.T) {
	device := newLockoutEnv(t)
	for range cap(kdfGeneral) {
		release := acquireKDF(context.Background(), false)
		if release == nil {
			t.Fatal("could not occupy a general KDF slot")
		}
		defer release()
	}
	const flood = 12
	waited := make(chan time.Duration, flood)
	for i := range flood {
		go func() {
			start := time.Now()
			loginAt(lockOwner, "wrong guess", fmt.Sprintf("203.0.113.%d", i+1), nil)
			waited <- time.Since(start)
		}()
	}
	time.Sleep(300 * time.Millisecond) // the flood is queued on the account
	owner := loginAt(lockOwner, lockOwnerPw, "198.51.100.77", device)
	// Counted, not timed against a wall-clock bound (a loaded CI runner under
	// the race detector is slow in the owner's own hash): a login that got a
	// place waits generalKDFWait for a slot; one refused at the gate answers
	// at once. Unbounded, all twelve waited, one after another.
	slow := 0
	for range flood {
		if <-waited >= generalKDFWait/2 {
			slow++
		}
	}
	if owner.Code != http.StatusOK {
		t.Fatalf("trusted owner during a flood on its own account: got %d, want 200", owner.Code)
	}
	if slow > maxQueuedUntrustedLogins {
		t.Fatalf("%d of %d untrusted logins to one account waited on its lock, want at most %d: the owner's trusted login is behind all of them",
			slow, flood, maxQueuedUntrustedLogins)
	}
}
