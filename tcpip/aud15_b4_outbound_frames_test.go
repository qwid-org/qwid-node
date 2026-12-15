package tcpip

import (
	"net"
	"testing"
	"time"
)

// Audit 2026-12-15 B4: the receive loop of a link WE dialled bounds a partial
// frame as the accepted loop does - one deadline from the frame's first byte,
// one budget per topic over both directions.

// serveOutboundPeer answers one dial on l as a peer and hands its encrypted
// end to the test.
func serveOutboundPeer(t *testing.T, l *net.TCPListener, topic [2]byte) <-chan net.Conn {
	t.Helper()
	peer := newTestIdentity(t)
	served := make(chan net.Conn, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		_, keys, err := HandshakeResponder(c, peer, topic)
		if err != nil {
			c.Close()
			return
		}
		ec, err := newEncryptedConn(c, keys)
		if err != nil {
			c.Close()
			return
		}
		served <- ec
	}()
	return served
}

// A peer we dialled starts a frame and never completes it: the lifecycle
// ends at the frame's deadline, the subscriber is released, discovery is
// asked to re-dial and nobody is banned.
func TestOutboundLoopClosesAnOverduePartialFrame(t *testing.T) {
	withListenerWallet(t)
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	start := time.Now()
	clock := fakeFrameClock(t, start, 30*time.Millisecond)
	l := prepareLoopbackDial(t, SyncTopic)
	bannedIPMutex.Lock()
	_, bannedBefore := bannedIP[[4]byte{127, 0, 0, 1}]
	bannedIPMutex.Unlock()
	served := serveOutboundPeer(t, l, SyncTopic)
	recv, done := startOutboundLifecycle(SyncTopic)
	var far net.Conn
	select {
	case far = <-served:
		t.Cleanup(func() { far.Close() })
	case <-time.After(3 * time.Second):
		t.Fatal("the responder did not serve")
	}
	const size = 1 << 20
	if _, err := far.Write(append(frameHeader(size), make([]byte, 100)...)); err != nil {
		t.Fatal(err)
	}
	limit := frameDeadline(size, true)
	time.Sleep(200 * time.Millisecond) // the loop read the header and started the clock
	clock.Store(start.Add(limit - time.Second).UnixNano())
	if !stillRunning(done, 200*time.Millisecond) {
		t.Fatal("the outbound link was closed before the partial frame's deadline")
	}
	clock.Store(start.Add(limit + 2*time.Second).UnixNano())
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("an outbound link kept a partial frame past its deadline")
	}
	if !gotExit(recv) {
		t.Fatal("no EXIT to the subscriber")
	}
	waitChanPeer(t, append(SyncTopic[:], 127, 0, 0, 1), time.Second)
	PeersMutex.RLock()
	left := len(tcpConnections[SyncTopic]) + len(outboundConns[SyncTopic])
	PeersMutex.RUnlock()
	if left != 0 {
		t.Fatalf("%d registrations left after the overdue frame", left)
	}
	bannedIPMutex.Lock()
	_, bannedAfter := bannedIP[[4]byte{127, 0, 0, 1}]
	bannedIPMutex.Unlock()
	if bannedAfter && !bannedBefore {
		t.Fatal("an overdue partial frame banned the peer")
	}
	partialFrames.Lock()
	sum := partialFrames.sum[SyncTopic]
	partialFrames.Unlock()
	if sum != 0 {
		t.Fatalf("the ended link still holds %d bytes of the topic's partial-frame budget", sum)
	}
}

// The partial frame of a link we dialled counts in the topic's budget beside
// the accepted links' frames.
func TestOutboundPartialFrameCountsInTheTopicBudget(t *testing.T) {
	withListenerWallet(t)
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	fakeFrameClock(t, time.Now(), 30*time.Millisecond)
	l := prepareLoopbackDial(t, SyncTopic)
	served := serveOutboundPeer(t, l, SyncTopic)
	_, done := startOutboundLifecycle(SyncTopic)
	var far net.Conn
	select {
	case far = <-served:
	case <-time.After(3 * time.Second):
		t.Fatal("the responder did not serve")
	}
	t.Cleanup(func() {
		far.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	})
	const size = 4 << 20
	if _, err := far.Write(append(frameHeader(size), make([]byte, smallFrameBytes+4096)...)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		partialFrames.Lock()
		sum := partialFrames.sum[SyncTopic]
		partialFrames.Unlock()
		if sum > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a partial frame on a dialled link is not counted in the topic's budget")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
