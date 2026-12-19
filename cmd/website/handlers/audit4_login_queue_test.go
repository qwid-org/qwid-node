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
	results := make(chan int, flood)
	for i := range flood {
		go func() {
			results <- loginAt(lockOwner, "wrong guess", fmt.Sprintf("203.0.113.%d", i+1), nil).Code
		}()
	}
	time.Sleep(300 * time.Millisecond) // the flood is queued on the account
	start := time.Now()
	owner := loginAt(lockOwner, lockOwnerPw, "198.51.100.77", device)
	took := time.Since(start)
	for range flood {
		<-results
	}
	if owner.Code != http.StatusOK {
		t.Fatalf("trusted owner during a flood on its own account: got %d, want 200", owner.Code)
	}
	// Bound: the untrusted logins ahead of it, each at most the wait for a
	// general slot, and its own hash. Unbounded it was flood x that wait.
	limit := time.Duration(maxQueuedUntrustedLogins)*generalKDFWait + 4*time.Second
	if took > limit {
		t.Fatalf("the owner's trusted login took %v behind %d untrusted logins to its account, want at most %v", took, flood, limit)
	}
}
