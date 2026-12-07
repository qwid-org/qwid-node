package tcpip

import (
	"net"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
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

// keepLive gives each handle an outbound read stream on the transaction
// topic, so an eviction does not prefer it as idle (M-4) and the sync
// topic's per-source count is unaffected.
func keepLive(t *testing.T, hs [][4]byte) []*closeTracker {
	t.Helper()
	var cs []*closeTracker
	for _, h := range hs {
		c := trackedPipe(t)
		register(outboundConns, TransactionTopic, h, c)
		cs = append(cs, c)
	}
	return cs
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
	keepLive(t, handles[4:])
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
	keepLive(t, handles[1:])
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
	h2 := HandleForPeer(nodeIDn(2), [4]byte{192, 0, 2, 12})
	h3 := HandleForPeer(nodeIDn(3), [4]byte{192, 0, 2, 13})
	conn := trackedPipe(t)
	register(tcpConnections, TransactionTopic, oldest, conn)
	keepLive(t, [][4]byte{h2, h3})

	h := HandleForPeer(nodeIDn(4), [4]byte{192, 0, 2, 14})

	if !conn.closed.Load() {
		t.Fatal("globally evicted handle's connection was not closed")
	}
	// The new node registered nothing yet: any entry under the evicted
	// handle (reused or not) would be the old node's, left behind.
	if inAnyMap(oldest) {
		t.Fatal("evicted handle still keys a connection")
	}
	old := nodeIDn(1)
	handleMutex.Lock()
	_, oldStill := handleByNodeID[[common.AddressLength]byte(old.GetBytes())]
	handleMutex.Unlock()
	if oldStill {
		t.Fatal("the evicted node still has a handle")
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

// R8/M-2 for publishing: a connection is refused under a handle that is
// unassigned, or assigned to another node than the handshake's peer.
func TestPublishRefusesEvictedHandle(t *testing.T) {
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	h := HandleForPeer(nodeIDn(7), [4]byte{192, 0, 2, 21})
	handleMutex.Lock()
	evictHandleLocked(h)
	delete(closingHandles, h)
	handleMutex.Unlock()
	conn := trackedPipe(t)
	if publishAcceptedConn(SyncTopic, h, nodeIDn(7), conn) {
		t.Fatal("connection published under an evicted handle")
	}
	if !conn.closed.Load() || inAnyMap(h) {
		t.Fatal("refused connection left open or registered")
	}
	// Reassigned to node 8: node 7's connection is refused, node 8's taken.
	if got := HandleForPeer(nodeIDn(8), [4]byte{192, 0, 2, 22}); got != h {
		t.Skipf("handle not reused (%v); cannot build the case", got)
	}
	conn7, conn8 := trackedPipe(t), trackedPipe(t)
	if publishAcceptedConn(SyncTopic, h, nodeIDn(7), conn7) || !conn7.closed.Load() {
		t.Fatal("node 7's connection published under node 8's handle")
	}
	if !publishAcceptedConn(SyncTopic, h, nodeIDn(8), conn8) {
		t.Fatal("node 8's own connection refused")
	}
}

// R8/M-2 on the dial path: the dialed stream is never registered under a
// handle that is not its peer's.
func TestDialRefusesHandleOfAnotherNode(t *testing.T) {
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	ip := [4]byte{192, 0, 2, 31}
	h := HandleForPeer(nodeIDn(31), ip)
	conn := trackedPipe(t)
	if _, ok := registerDialedOutbound(SyncTopic, h, ip, nodeIDn(32), conn); ok || inAnyMap(h) {
		t.Fatal("dialed stream registered under another node's handle")
	}
	if stored, ok := registerDialedOutbound(SyncTopic, h, ip, nodeIDn(31), conn); !ok || !stored {
		t.Fatalf("own dialed stream: stored %v, registered %v", stored, ok)
	}
	handleMutex.Lock()
	evictHandleLocked(h)
	delete(closingHandles, h)
	handleMutex.Unlock()
	other := trackedPipe(t)
	if _, ok := registerDialedOutbound(NonceTopic, h, ip, nodeIDn(31), other); ok {
		t.Fatal("dialed stream registered under an evicted handle")
	}
}

func senderStopped(conn net.Conn) (exists, stopped bool) {
	senderMutex.Lock()
	defer senderMutex.Unlock()
	s := senders[conn]
	if s == nil {
		return false, false
	}
	return true, s.stopped
}

// I-1: an evicted outbound stream's loop re-dials with its remembered key,
// the evicted handle - which another node holds by now. The re-dial
// registration leaves that node's send path, read stream and sender alone,
// and refuses a new key that is not its own peer's.
func TestRedialAfterEvictionLeavesReusedHandleAlone(t *testing.T) {
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	saved := handleSpace
	handleSpace = 2
	t.Cleanup(func() { handleSpace = saved })
	ipA, ipB, ipC := [4]byte{192, 0, 2, 41}, [4]byte{192, 0, 2, 42}, [4]byte{192, 0, 2, 43}
	a, c := nodeIDn(41), nodeIDn(43)
	h := HandleForPeer(a, ipA)
	oldA := trackedPipe(t)
	register(tcpConnections, SyncTopic, h, oldA)
	register(outboundConns, SyncTopic, h, oldA)
	keepLive(t, [][4]byte{HandleForPeer(c, ipC)})
	// Node B arrives: A's handle is evicted (A's stream closed) and reused.
	if got := HandleForPeer(nodeIDn(42), ipB); got != h {
		t.Fatalf("B got %v, want the reused handle %v", got, h)
	}
	if !oldA.closed.Load() {
		t.Fatal("A's stream not closed by the eviction")
	}
	bSend, bRead := trackedPipe(t), trackedPipe(t)
	register(tcpConnections, SyncTopic, h, bSend)
	register(outboundConns, SyncTopic, h, bRead)
	PeersMutex.Lock()
	validPeersConnected[ipB] = 3
	PeersMutex.Unlock()
	if n := QueueFramesForTest(SyncTopic, h, 2, []byte("b-frame")); n != 2 {
		t.Fatalf("queued %d frames for B", n)
	}
	t.Cleanup(func() { stopSender(bSend) })

	// A's loop re-dials. A key of another node is refused outright.
	freshA := trackedPipe(t)
	if _, ok := registerRedialedOutbound(SyncTopic, h, h, a, oldA, freshA, true); ok {
		t.Fatal("re-dial registered A's stream under B's handle")
	}
	// A answers under its own new handle: B's entries stay.
	handleSpace = 3
	hA2 := HandleForPeer(a, ipA)
	if _, ok := registerRedialedOutbound(SyncTopic, h, hA2, a, oldA, freshA, true); !ok {
		t.Fatal("A's re-dial under its own handle refused")
	}
	PeersMutex.RLock()
	send, read := tcpConnections[SyncTopic][h], outboundConns[SyncTopic][h]
	PeersMutex.RUnlock()
	if send != net.Conn(bSend) || read != net.Conn(bRead) {
		t.Fatal("A's re-dial removed B's registration under the reused handle")
	}
	if exists, stopped := senderStopped(bSend); !exists || stopped {
		t.Fatalf("B's sender: exists %v, stopped %v", exists, stopped)
	}
	if bSend.closed.Load() || bRead.closed.Load() {
		t.Fatal("B's connections closed")
	}
}

// M-4: an eviction takes an idle handle before an older one holding a live
// connection - per IP and globally.
func TestEvictionPrefersIdleHandle(t *testing.T) {
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	ip := [4]byte{203, 0, 113, 98}
	var handles [][4]byte
	for i := uint32(0); i < maxHandlesPerIP; i++ {
		handles = append(handles, HandleForPeer(nodeIDn(9400+i), ip))
	}
	live := trackedPipe(t)
	register(tcpConnections, SyncTopic, handles[0], live)
	HandleForPeer(nodeIDn(9499), ip)
	if live.closed.Load() || !IsPeerHandle(handles[0]) {
		t.Fatal("per IP: the oldest handle with a live connection was evicted before an idle one")
	}
	if IsPeerHandle(handles[1]) {
		t.Fatal("per IP: the oldest idle handle was not the one evicted")
	}

	resetHandlesForEviction(t)
	saved := handleSpace
	handleSpace = 3
	t.Cleanup(func() { handleSpace = saved })
	g1 := HandleForPeer(nodeIDn(1), [4]byte{192, 0, 2, 51})
	g2 := HandleForPeer(nodeIDn(2), [4]byte{192, 0, 2, 52})
	HandleForPeer(nodeIDn(3), [4]byte{192, 0, 2, 53})
	glive := trackedPipe(t)
	register(tcpConnections, NonceTopic, g1, glive)
	HandleForPeer(nodeIDn(4), [4]byte{192, 0, 2, 54})
	if glive.closed.Load() {
		t.Fatal("globally: the oldest handle with a live connection was evicted before an idle one")
	}
	handleMutex.Lock()
	owner := nodeIDByHandle[g2]
	handleMutex.Unlock()
	if owner != nodeIDn(4) {
		t.Fatal("globally: the oldest idle handle was not the one evicted and reused")
	}
}
