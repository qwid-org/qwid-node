package tcpip

import (
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// selfLinkSupervisorRun runs SuperviseSelfNonceLink on a manual tick until
// the test ends; tick() delivers one tick and waits until it was handled.
func selfLinkSupervisorRun(t *testing.T, start func()) (tick func()) {
	t.Helper()
	ticks := make(chan time.Time)
	done := make(chan struct{})
	handled := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		superviseSelfNonceLink(ticks, done, start, func() { handled <- struct{}{} })
	}()
	t.Cleanup(func() {
		close(done)
		<-finished
	})
	return func() {
		ticks <- time.Now()
		<-handled
	}
}

func withSelfNonceIP(t *testing.T, ip [4]byte) {
	t.Helper()
	PeersMutex.Lock()
	saved := MyIPSelfNonce
	MyIPSelfNonce = ip
	PeersMutex.Unlock()
	t.Cleanup(func() {
		PeersMutex.Lock()
		MyIPSelfNonce = saved
		PeersMutex.Unlock()
	})
}

// Final review I-2: the self-nonce link (the production trigger) is
// re-dialled by a supervisor whenever it is absent and no lifecycle runs.
func TestSelfNonceSupervisorDialsAbsentLink(t *testing.T) {
	isolateConnMaps(t)
	withSelfNonceIP(t, [4]byte{127, 0, 0, 1})
	var starts atomic.Int32
	tick := selfLinkSupervisorRun(t, func() { starts.Add(1) })
	tick()
	if n := starts.Load(); n != 1 {
		t.Fatalf("absent link: %d dials after one tick, want 1", n)
	}
	// The dial "failed" (nothing registered, no lifecycle): the next tick
	// tries again.
	tick()
	if n := starts.Load(); n != 2 {
		t.Fatalf("failed first dial not retried at the next tick: %d dials", n)
	}
}

func TestSelfNonceSupervisorLeavesLiveLink(t *testing.T) {
	isolateConnMaps(t)
	ip := [4]byte{127, 0, 0, 1}
	withSelfNonceIP(t, ip)
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	for _, m := range []map[[2]byte]map[[4]byte]net.Conn{outboundConns, tcpConnections} {
		PeersMutex.Lock()
		m[SelfNonceTopic][ip] = a
		PeersMutex.Unlock()
		var starts atomic.Int32
		tick := selfLinkSupervisorRun(t, func() { starts.Add(1) })
		tick()
		tick()
		if n := starts.Load(); n != 0 {
			t.Fatalf("live link re-dialled %d times", n)
		}
		PeersMutex.Lock()
		delete(m[SelfNonceTopic], ip)
		PeersMutex.Unlock()
	}
}

// No second lifecycle while one is dialling or running: the supervisor
// starts nothing while the dial is held, and a start racing another (a
// ChanPeer reconnect) is refused by beginDial.
func TestSelfNonceSupervisorNoDoubleLifecycle(t *testing.T) {
	isolateConnMaps(t)
	ip := [4]byte{127, 0, 0, 1}
	withSelfNonceIP(t, ip)
	var mu sync.Mutex
	running, maxRunning, starts := 0, 0, 0
	release := make(chan struct{})
	lifecycleDone := make(chan struct{}, 4)
	start := func() {
		starts++
		go func() {
			defer func() { lifecycleDone <- struct{}{} }()
			if beginDial(SelfNonceTopic, ip) != "" {
				return
			}
			defer endDial(SelfNonceTopic, ip)
			mu.Lock()
			running++
			maxRunning = max(maxRunning, running)
			mu.Unlock()
			<-release
			mu.Lock()
			running--
			mu.Unlock()
		}()
	}
	tick := selfLinkSupervisorRun(t, start)
	tick()
	// Wait until the lifecycle holds the dial.
	deadline := time.Now().Add(2 * time.Second)
	for {
		dialingMutex.Lock()
		_, held := dialing[dialKey(SelfNonceTopic, ip)]
		dialingMutex.Unlock()
		if held {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the lifecycle never took the dial")
		}
		time.Sleep(time.Millisecond)
	}
	tick()
	tick()
	if starts != 1 {
		t.Fatalf("%d lifecycles started while one was running", starts)
	}
	// A racing reconnect (main's ChanPeer path) is refused by beginDial.
	start()
	<-lifecycleDone
	close(release)
	<-lifecycleDone
	if maxRunning != 1 {
		t.Fatalf("%d lifecycles ran at once", maxRunning)
	}
}

// dispatch with no self-nonce target logs one line, at most once a minute.
func TestNoSelfLinkLoggedOncePerMinute(t *testing.T) {
	isolateConnMaps(t)
	withSelfNonceIP(t, [4]byte{127, 0, 0, 1})
	var lines atomic.Int32
	now := time.Unix(1_000_000, 0)
	restore := setNoSelfLinkLogForTest(func() time.Time { return now }, func() { lines.Add(1) })
	t.Cleanup(restore)
	msg := append([]byte{127, 0, 0, 1}, []byte("nonce")...)
	dispatch(SelfNonceTopic, msg)
	dispatch(SelfNonceTopic, msg)
	now = now.Add(59 * time.Second)
	dispatch(SelfNonceTopic, msg)
	if n := lines.Load(); n != 1 {
		t.Fatalf("%d lines within a minute, want 1", n)
	}
	now = now.Add(2 * time.Second)
	dispatch(SelfNonceTopic, msg)
	if n := lines.Load(); n != 2 {
		t.Fatalf("%d lines after a minute, want 2", n)
	}
	// Other topics without a target log nothing of the kind.
	dispatch(NonceTopic, msg)
	if n := lines.Load(); n != 2 {
		t.Fatalf("a nonce-topic miss logged the self-link line")
	}
}

// setNoSelfLinkLogForTest replaces the clock and the printer of the
// "no self-nonce link" line and clears its last time.
func setNoSelfLinkLogForTest(now func() time.Time, print func()) (restore func()) {
	noSelfLinkMutex.Lock()
	savedNow, savedPrint, savedLast := noSelfLinkNow, noSelfLinkPrint, noSelfLinkLast
	noSelfLinkNow, noSelfLinkPrint, noSelfLinkLast = now, print, time.Time{}
	noSelfLinkMutex.Unlock()
	return func() {
		noSelfLinkMutex.Lock()
		noSelfLinkNow, noSelfLinkPrint, noSelfLinkLast = savedNow, savedPrint, savedLast
		noSelfLinkMutex.Unlock()
	}
}
