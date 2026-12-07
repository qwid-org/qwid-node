package tcpip

import (
	"net"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

// closeTracker records whether its connection was closed.
type closeTracker struct {
	net.Conn
	closed atomic.Bool
}

func (c *closeTracker) Close() error {
	c.closed.Store(true)
	return c.Conn.Close()
}

// trackedPipe returns the near end of a pipe, which records its Close, and
// closes both ends when the test ends.
func trackedPipe(t *testing.T) *closeTracker {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	return &closeTracker{Conn: a}
}

// isolateConnMaps gives the test empty connection maps and trust tables and
// puts the old ones back afterwards.
func isolateConnMaps(t *testing.T) {
	t.Helper()
	PeersMutex.Lock()
	savedTCP, savedAcc, savedOut := tcpConnections, acceptedConnections, outboundConns
	savedValid, savedNode, savedPeers := validPeersConnected, nodePeersConnected, peersConnected
	tcpConnections = map[[2]byte]map[[4]byte]net.Conn{}
	acceptedConnections = map[[2]byte]map[[4]byte]net.Conn{}
	outboundConns = map[[2]byte]map[[4]byte]net.Conn{}
	for k := range Ports {
		tcpConnections[k] = map[[4]byte]net.Conn{}
		acceptedConnections[k] = map[[4]byte]net.Conn{}
		outboundConns[k] = map[[4]byte]net.Conn{}
	}
	validPeersConnected = map[[4]byte]int{}
	nodePeersConnected = map[[4]byte]int{}
	peersConnected = map[[6]byte][2]byte{}
	PeersMutex.Unlock()
	t.Cleanup(func() {
		PeersMutex.Lock()
		tcpConnections, acceptedConnections, outboundConns = savedTCP, savedAcc, savedOut
		validPeersConnected, nodePeersConnected, peersConnected = savedValid, savedNode, savedPeers
		PeersMutex.Unlock()
	})
}

// resetHandlesForEviction empties the eviction bookkeeping with the handles.
func resetHandlesForEviction(t *testing.T) {
	t.Helper()
	resetHandles(t)
	handleMutex.Lock()
	closingHandles = map[[4]byte][4]byte{}
	handleMutex.Unlock()
	t.Cleanup(func() {
		resetHandles(t)
		handleMutex.Lock()
		closingHandles = map[[4]byte][4]byte{}
		handleMutex.Unlock()
	})
}

func register(m map[[2]byte]map[[4]byte]net.Conn, topic [2]byte, key [4]byte, c net.Conn) {
	PeersMutex.Lock()
	m[topic][key] = c
	PeersMutex.Unlock()
}

func inAnyMap(key [4]byte) bool {
	PeersMutex.RLock()
	defer PeersMutex.RUnlock()
	for _, m := range []map[[2]byte]map[[4]byte]net.Conn{tcpConnections, acceptedConnections, outboundConns} {
		for _, conns := range m {
			if _, ok := conns[key]; ok {
				return true
			}
		}
	}
	return false
}

// X-1: one IP holding 32 handles, four of them with live connections. The
// 33rd nodeID evicts the oldest - a live one - and its connections on every
// topic, in all three maps, are closed and gone; the per-source cap counts
// what is left; a ban of the IP severs the rest.
func TestEvictionClosesConnections(t *testing.T) {
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	ip := [4]byte{203, 0, 113, 90}
	t.Cleanup(func() {
		bannedIPMutex.Lock()
		delete(bannedIP, ip)
		delete(banHistory, ip)
		bannedIPMutex.Unlock()
	})
	var handles [][4]byte
	for i := uint32(0); i < maxHandlesPerIP; i++ {
		handles = append(handles, HandleForPeer(nodeIDn(9000+i), ip))
	}
	oldest := handles[0]
	// The oldest handle: a send path on two topics, an accepted stream that is
	// no send path, and an outbound read stream.
	sendSync, sendTx := trackedPipe(t), trackedPipe(t)
	acceptedOnly, outbound := trackedPipe(t), trackedPipe(t)
	register(tcpConnections, SyncTopic, oldest, sendSync)
	register(acceptedConnections, SyncTopic, oldest, sendSync)
	register(tcpConnections, TransactionTopic, oldest, sendTx)
	register(acceptedConnections, NonceTopic, oldest, acceptedOnly)
	register(outboundConns, NonceTopic, oldest, outbound)
	// Three more live handles, a sync send path each.
	others := []*closeTracker{}
	for _, h := range handles[1:4] {
		c := trackedPipe(t)
		register(tcpConnections, SyncTopic, h, c)
		others = append(others, c)
	}
	PeersMutex.Lock()
	validPeersConnected[ip] = 3
	PeersMutex.Unlock()
	if !inboundPerSourceCapReached(SyncTopic, ip) {
		t.Fatal("setup: four sync connections should reach the per-source cap")
	}

	HandleForPeer(nodeIDn(9999), ip)

	for name, c := range map[string]*closeTracker{"sync send path": sendSync, "tx send path": sendTx,
		"accepted stream": acceptedOnly, "outbound stream": outbound} {
		if !c.closed.Load() {
			t.Errorf("evicted handle's %s was not closed", name)
		}
	}
	if inAnyMap(oldest) {
		t.Fatal("evicted handle still keys a connection")
	}
	if inboundPerSourceCapReached(SyncTopic, ip) {
		t.Fatal("per-source cap still counts the evicted connection")
	}
	for i, c := range others {
		if c.closed.Load() {
			t.Fatalf("live handle %d lost its connection", i+1)
		}
	}
	handleMutex.Lock()
	closing := len(closingHandles)
	handleMutex.Unlock()
	if closing != 0 {
		t.Fatalf("%d handles left in closingHandles after their connections closed", closing)
	}

	BanIP(ip)
	for i, c := range others {
		if !c.closed.Load() {
			t.Fatalf("ban left handle %d's connection open", i+1)
		}
	}
}

// R8: a handle whose connections are still being closed is never handed out.
func TestEvictedHandleNotReusedBeforeClose(t *testing.T) {
	resetHandlesForEviction(t)
	saved := handleSpace
	handleSpace = 3
	t.Cleanup(func() { handleSpace = saved })
	h1 := HandleForPeer(nodeIDn(1), [4]byte{192, 0, 2, 1})
	HandleForPeer(nodeIDn(2), [4]byte{192, 0, 2, 2})

	handleMutex.Lock()
	evictHandleLocked(h1)
	got, ok := freeHandleLocked()
	handleMutex.Unlock()
	if !ok || got == h1 {
		t.Fatalf("free handle while %v closes: %v, %v; want another one", h1, got, ok)
	}

	handleSpace = 2
	handleMutex.Lock()
	got, ok = freeHandleLocked()
	handleMutex.Unlock()
	if ok {
		t.Fatalf("handle %v handed out while the only unassigned one (%v) is closing", got, h1)
	}
}

// Review Focus 4: an evicted connection's sender, blocked on a peer that
// never reads, exits and its queue record goes.
func TestEvictionStopsSenders(t *testing.T) {
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	ip := [4]byte{203, 0, 113, 91}
	base := SenderCountForTest()
	goBase := runtime.NumGoroutine()
	var handles [][4]byte
	for i := uint32(0); i < maxHandlesPerIP; i++ {
		handles = append(handles, HandleForPeer(nodeIDn(9100+i), ip))
	}
	conn := trackedPipe(t) // the far end never reads: the write blocks
	register(tcpConnections, SyncTopic, handles[0], conn)
	PeersMutex.Lock()
	validPeersConnected[ip] = 3
	PeersMutex.Unlock()
	if n := QueueFramesForTest(SyncTopic, handles[0], 3, []byte("hi-frame")); n != 3 {
		t.Fatalf("queued %d frames, want 3", n)
	}
	if SenderCountForTest() != base+1 {
		t.Fatalf("setup: %d senders, want %d", SenderCountForTest(), base+1)
	}

	HandleForPeer(nodeIDn(9199), ip)

	// Well inside the frame's own 4 s write deadline, which would stop the
	// sender by itself.
	deadline := time.Now().Add(2 * time.Second)
	for SenderCountForTest() != base || runtime.NumGoroutine() > goBase {
		if time.Now().After(deadline) {
			t.Fatalf("after eviction: %d senders (want %d), %d goroutines (base %d)",
				SenderCountForTest(), base, runtime.NumGoroutine(), goBase)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !conn.closed.Load() {
		t.Fatal("evicted connection not closed")
	}
}

// X-1, global path: with the whole handle space in use, the globally least
// recently used handle is evicted and its connection closed; the new nodeID
// gets a live handle.
func TestGlobalEvictionClosesConnections(t *testing.T) {
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	saved := handleSpace
	handleSpace = 3
	t.Cleanup(func() { handleSpace = saved })
	oldest := HandleForPeer(nodeIDn(1), [4]byte{192, 0, 2, 11})
	HandleForPeer(nodeIDn(2), [4]byte{192, 0, 2, 12})
	HandleForPeer(nodeIDn(3), [4]byte{192, 0, 2, 13})
	conn := trackedPipe(t)
	register(tcpConnections, TransactionTopic, oldest, conn)

	h := HandleForPeer(nodeIDn(4), [4]byte{192, 0, 2, 14})

	if !conn.closed.Load() {
		t.Fatal("globally evicted handle's connection was not closed")
	}
	if inAnyMap(oldest) && h != oldest {
		t.Fatal("evicted handle still keys a connection")
	}
	if !IsPeerHandle(h) {
		t.Fatalf("new nodeID got %v, not a live handle", h)
	}
	if real, _ := RealIPForHandle(h); real != [4]byte{192, 0, 2, 14} {
		t.Fatalf("new handle resolves to %v", real)
	}
	checkHandleInvariant(t)
	handleMutex.Lock()
	n := len(nodeIDByHandle)
	handleMutex.Unlock()
	if n > 3 {
		t.Fatalf("%d live handles in a space of 3", n)
	}
}

// R8 for publishing: a connection keyed by a handle that was evicted after
// the handshake allocated it is refused, never registered under a handle
// that may be handed to another node.
func TestPublishRefusesEvictedHandle(t *testing.T) {
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	h := HandleForPeer(nodeIDn(7), [4]byte{192, 0, 2, 21})
	handleMutex.Lock()
	evictHandleLocked(h)
	delete(closingHandles, h)
	handleMutex.Unlock()
	conn := trackedPipe(t)
	if publishAcceptedConn(SyncTopic, h, conn) {
		t.Fatal("connection published under an evicted handle")
	}
	if !conn.closed.Load() || inAnyMap(h) {
		t.Fatal("refused connection left open or registered")
	}
}
