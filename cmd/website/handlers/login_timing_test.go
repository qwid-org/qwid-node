package handlers

import (
	"context"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestFailedLoginPadFillsUpToTheMostChecks(t *testing.T) {
	const one = 100 * time.Millisecond
	for checks := 1; checks <= maxLoginChecks; checks++ {
		spent := time.Duration(checks) * one
		if got := spent + failedLoginPad(checks, spent); got != maxLoginChecks*one {
			t.Errorf("%d checks: refused after %v, want %v", checks, got, maxLoginChecks*one)
		}
	}
	if failedLoginPad(0, one) != 0 {
		t.Error("a login that checked nothing waits")
	}
}

// A wrong password took one bcrypt comparison for an ordinary or an unknown
// account, two during a password change and more with released entries: the
// time told a stranger the account's state. Every refusal now takes the time
// of maxLoginChecks comparisons, with no lock, KDF slot or queue place held.
func TestRefusedLoginTakesTheSameTimeForEveryAccount(t *testing.T) {
	newRotationEnv(t)
	hash := func(pw string) string {
		b, err := bcrypt.GenerateFromPassword([]byte(pw), bcryptCost)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	right, pending := hash("right-pass-1"), hash("right-pass-2")
	Users.mu.Lock()
	Users.users["plain@example.com"] = &UserEntry{PasswordHash: right}
	Users.users["change@example.com"] = &UserEntry{PasswordHash: right, PendingPasswordHash: pending}
	Users.users["again@example.com"] = &UserEntry{PasswordHash: right}
	var ids []string
	for _, id := range []string{"again@example.com#1", "again@example.com#2", "again@example.com#3"} {
		Users.users[id] = &UserEntry{PasswordHash: right, ReleasedName: "again@example.com"}
		ids = append(ids, id)
	}
	if Users.releasedIndex == nil {
		Users.releasedIndex = map[string][]string{}
	}
	Users.releasedIndex["again@example.com"] = ids
	Users.mu.Unlock()

	var waits []time.Duration
	saved := waitFailedLogin
	t.Cleanup(func() { waitFailedLogin = saved })
	waitFailedLogin = func(_ context.Context, d time.Duration) {
		waits = append(waits, d)
		untrustedQueueMu.Lock()
		queued := len(untrustedQueue)
		untrustedQueueMu.Unlock()
		if queued != 0 {
			t.Error("a waiting refusal holds a place in the account's login queue")
		}
	}
	for _, c := range []struct {
		name   string
		checks int
	}{{"nobody@example.com", 1}, {"plain@example.com", 1}, {"change@example.com", 2}, {"again@example.com", 4}} {
		waits = nil
		began := time.Now()
		code, _ := m3Login(t, c.name, "wrong-pass-9")
		took := time.Since(began)
		if code != 401 || len(waits) != 1 {
			t.Fatalf("%s: code %d, %d wait(s)", c.name, code, len(waits))
		}
		// The wait against the login's own time gives the comparisons run.
		share := float64(waits[0]) / float64(waits[0]+took)
		want := float64(maxLoginChecks-c.checks) / maxLoginChecks
		if share < want-0.06 || share > want+0.06 {
			t.Errorf("%s: waited %.2f of the whole time, want %.2f (%v after %v)", c.name, share, want, waits[0], took)
		}
	}

	waits = nil
	if code, _ := m3Login(t, "plain@example.com", "right-pass-1"); code == 401 || len(waits) != 0 {
		t.Errorf("the right password: code %d, %d wait(s)", code, len(waits))
	}
}

func TestWaitFailedLoginEndsWithTheRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		realWaitFailedLogin(ctx, time.Hour)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the wait outlived its request")
	}
}
