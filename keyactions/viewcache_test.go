package keyactions

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Fix round 1 (task 10): a node reply is fetched once per window, shared by
// every caller; an error is not kept; while one refresh runs, callers get the
// stale reply instead of a second fetch.
func TestReplyCacheFetchesOncePerWindow(t *testing.T) {
	c := NewReplyCache(time.Hour, func(r []byte) bool { return string(r) != "Timeout" })
	var fetches int32
	fetch := func() []byte { atomic.AddInt32(&fetches, 1); return []byte("ok") }
	for i := 0; i < 20; i++ {
		if got := string(c.Get(fetch)); got != "ok" {
			t.Fatalf("call %d: %q", i, got)
		}
	}
	if fetches != 1 {
		t.Fatalf("%d fetches in one window, want 1", fetches)
	}

	// Errors are answered but not cached.
	e := NewReplyCache(time.Hour, func(r []byte) bool { return string(r) != "Timeout" })
	var errFetches int32
	bad := func() []byte { atomic.AddInt32(&errFetches, 1); return []byte("Timeout") }
	e.Get(bad)
	e.Get(bad)
	if errFetches != 2 {
		t.Fatalf("an error reply was cached (%d fetches)", errFetches)
	}

	// An expired value is served while one refresh is in flight.
	s := NewReplyCache(time.Nanosecond, func([]byte) bool { return true })
	s.Get(func() []byte { return []byte("old") })
	time.Sleep(time.Millisecond)
	release := make(chan struct{})
	var slow int32
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.Get(func() []byte { atomic.AddInt32(&slow, 1); <-release; return []byte("new") })
	}()
	for atomic.LoadInt32(&slow) == 0 {
		time.Sleep(time.Millisecond)
	}
	for i := 0; i < 5; i++ {
		if got := string(s.Get(func() []byte { atomic.AddInt32(&slow, 1); return []byte("second") })); got != "old" {
			t.Fatalf("during the refresh: %q, want the stale reply", got)
		}
	}
	close(release)
	wg.Wait()
	if slow != 1 {
		t.Fatalf("%d refreshes in flight, want 1", slow)
	}
}

// A first caller with nothing cached waits for the refresh in flight.
func TestReplyCacheWaitersShareTheFirstFetch(t *testing.T) {
	c := NewReplyCache(time.Hour, func([]byte) bool { return true })
	var fetches int32
	release := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := string(c.Get(func() []byte { atomic.AddInt32(&fetches, 1); <-release; return []byte("v") })); got != "v" {
				t.Errorf("got %q", got)
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	if fetches != 1 {
		t.Fatalf("%d fetches, want 1", fetches)
	}
}

// Stage 2C final fix wave, M-4: a fetch that panics must not leave the
// refresh marked in flight - every later caller with nothing cached would
// wait for it forever. The panic is recovered into an error reply for the
// fetching caller and its waiters, and the next call fetches again.
func TestReplyCachePanickingFetchReleasesTheRefresh(t *testing.T) {
	c := NewReplyCache(time.Hour, func(r []byte) bool { return string(r) == "v" })
	started, release := make(chan struct{}), make(chan struct{})
	panicking := func() []byte { close(started); <-release; panic("node call failed") }
	fetcherGot, waiterGot := make(chan []byte, 1), make(chan []byte, 1)
	go func() {
		defer func() {
			if recover() != nil {
				fetcherGot <- []byte("<panicked>")
			}
		}()
		fetcherGot <- c.Get(panicking)
	}()
	<-started
	go func() { waiterGot <- c.Get(func() []byte { return []byte("v") }) }()
	time.Sleep(20 * time.Millisecond) // the waiter is parked on the refresh
	close(release)

	within := func(ch chan []byte, who string) []byte {
		t.Helper()
		select {
		case r := <-ch:
			return r
		case <-time.After(2 * time.Second):
			t.Fatalf("%s never returned: the refresh stayed in flight", who)
			return nil
		}
	}
	if r := within(fetcherGot, "the fetching caller"); string(r) == "<panicked>" || c.valid(r) {
		t.Fatalf("the fetching caller got %q, want an error reply", r)
	}
	if r := within(waiterGot, "the waiter"); c.valid(r) {
		t.Fatalf("the waiter got %q, want the error reply", r)
	}
	next := make(chan []byte, 1)
	go func() { next <- c.Get(func() []byte { return []byte("v") }) }()
	if r := within(next, "the next caller"); string(r) != "v" {
		t.Fatalf("the next caller got %q, want a fresh fetch", r)
	}
}
