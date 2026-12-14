package tcpip

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// Stage 3B task 6 (design section 5 item 4): a handle remembered for later
// action - a recycle, a drop, the quiet death of an outbound stream - is acted
// on only while it still belongs to the node it was remembered for.

// staleHandleIP is the one transport IP both node ids come from.
var staleHandleIP = [4]byte{198, 51, 100, 20}

// takeChanPeer gives the test its own ChanPeer.
func takeChanPeer(t *testing.T) chan []byte {
	t.Helper()
	saved := ChanPeer
	ch := make(chan []byte, 16)
	ChanPeer = ch
	t.Cleanup(func() { ChanPeer = saved })
	return ch
}

// reassignedHandle allocates a handle to node A with a send path on topic,
// captures A's ref, then lets node B take the same handle (one usable handle:
// B's allocation evicts A's and reuses it) with a send path of its own.
func reassignedHandle(t *testing.T, topic [2]byte) (ref PeerRef, connA, connB *closeTracker) {
	t.Helper()
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	setHandleSpaceForTest(t, 1)
	a, b := nodeIDn(36001), nodeIDn(36002)
	h := HandleForPeer(a, staleHandleIP)
	connA = trackedPipe(t)
	register(tcpConnections, topic, h, connA)
	ref = RefOf(h)
	if ref.Key != h || ref.Owner.ByteValue != a.ByteValue {
		t.Fatalf("RefOf(%v) = %+v, want owner %x", h, ref, a.GetBytes())
	}
	if ref.Stale() {
		t.Fatal("a ref of a handle its owner still holds is stale")
	}
	if hb := HandleForPeer(b, staleHandleIP); hb != h {
		t.Fatalf("B got handle %v, want the reused %v", hb, h)
	}
	if !ref.Stale() {
		t.Fatal("A's ref is not stale after its handle went to B")
	}
	connB = trackedPipe(t)
	register(tcpConnections, topic, h, connB)
	return ref, connA, connB
}

func registeredUnder(topic [2]byte, key [4]byte) any {
	PeersMutex.RLock()
	defer PeersMutex.RUnlock()
	return tcpConnections[topic][key]
}

func noPush(t *testing.T, ch chan []byte, what string) {
	t.Helper()
	select {
	case m := <-ch:
		t.Fatalf("%s pushed %v on ChanPeer", what, m)
	case <-time.After(20 * time.Millisecond):
	}
}

func TestRecycleWithEvictedHandleDoesNothing(t *testing.T) {
	ref, _, connB := reassignedHandle(t, TransactionTopic)
	ch := takeChanPeer(t)
	RecycleTopicConnection(TransactionTopic, ref)
	if connB.closed.Load() {
		t.Fatal("a recycle of A's stale handle closed B's connection")
	}
	if registeredUnder(TransactionTopic, ref.Key) != connB {
		t.Fatal("a recycle of A's stale handle unregistered B's connection")
	}
	noPush(t, ch, "a recycle of a stale handle")
}

func TestDropWithEvictedHandleDoesNothing(t *testing.T) {
	ref, _, connB := reassignedHandle(t, SyncTopic)
	ch := takeChanPeer(t)
	DropTopicConnection(SyncTopic, ref)
	if connB.closed.Load() {
		t.Fatal("a drop of A's stale handle closed B's connection")
	}
	if registeredUnder(SyncTopic, ref.Key) != connB {
		t.Fatal("a drop of A's stale handle unregistered B's connection")
	}
	noPush(t, ch, "a drop of a stale handle")
}

func TestRecycleOwnHandleStillWorks(t *testing.T) {
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	h := HandleForPeer(nodeIDn(36003), staleHandleIP)
	conn := trackedPipe(t)
	register(tcpConnections, TransactionTopic, h, conn)
	ch := takeChanPeer(t)
	RecycleTopicConnection(TransactionTopic, RefOf(h))
	if !conn.closed.Load() {
		t.Fatal("a recycle of a handle its owner holds left the connection open")
	}
	if registeredUnder(TransactionTopic, h) != nil {
		t.Fatal("a recycle of a handle its owner holds left the connection registered")
	}
	select {
	case m := <-ch:
		if [4]byte(m[2:6]) != h {
			t.Fatalf("recycle pushed %v, want the handle %v", m, h)
		}
	case <-time.After(time.Second):
		t.Fatal("a recycle of a handle its owner holds asked for no re-dial")
	}
}

func TestRecycleTransportKeyUnchanged(t *testing.T) {
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	ip := [4]byte{203, 0, 113, 61}
	ref := RefOf(ip)
	if ref.Key != ip || ref.Owner.ByteValue != ([common.AddressLength]byte{}) || ref.Stale() {
		t.Fatalf("RefOf(transport %v) = %+v (stale %v), want the key, no owner, never stale", ip, ref, ref.Stale())
	}
	conn := trackedPipe(t)
	register(tcpConnections, TransactionTopic, ip, conn)
	ch := takeChanPeer(t)
	RecycleTopicConnection(TransactionTopic, ref)
	if !conn.closed.Load() || registeredUnder(TransactionTopic, ip) != nil {
		t.Fatal("a recycle of a transport key did not close and unregister its connection")
	}
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("a recycle of a transport key asked for no re-dial")
	}
	// Nothing registered: the recycle still asks discovery to dial (as before).
	RecycleTopicConnection(TransactionTopic, ref)
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("a recycle of an unconnected transport key asked for no re-dial")
	}
}

func TestQuietDeathLeavesReassignedHandle(t *testing.T) {
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	setHandleSpaceForTest(t, 1)
	a, b := nodeIDn(36011), nodeIDn(36012)
	h := HandleForPeer(a, staleHandleIP)
	connA := trackedPipe(t)
	register(outboundConns, TransactionTopic, h, connA)
	if hb := HandleForPeer(b, staleHandleIP); hb != h {
		t.Fatalf("B got handle %v, want the reused %v", hb, h)
	}
	connB := trackedPipe(t)
	accB := trackedPipe(t)
	register(tcpConnections, TransactionTopic, h, connB)
	register(acceptedConnections, TransactionTopic, h, accB)
	deleted := closeQuietOutbound(TransactionTopic, h, a, connA)
	if len(deleted) != 0 {
		t.Fatalf("quiet death of A's stream reported %v removed under B's handle", deleted)
	}
	if !connA.closed.Load() {
		t.Fatal("quiet death left A's own stream open")
	}
	if connB.closed.Load() || accB.closed.Load() {
		t.Fatal("quiet death of A's stream closed B's connections under the reused handle")
	}
	if registeredUnder(TransactionTopic, h) != connB {
		t.Fatal("quiet death of A's stream unregistered B's send path")
	}
	PeersMutex.RLock()
	acc := acceptedConnections[TransactionTopic][h]
	PeersMutex.RUnlock()
	if acc != accB {
		t.Fatal("quiet death of A's stream unregistered B's accepted stream")
	}
}

// The owner of a handle it still holds: quiet death removes everything under
// the key, as before.
func TestQuietDeathOwnHandleRemovesTopic(t *testing.T) {
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	a := nodeIDn(36021)
	h := HandleForPeer(a, staleHandleIP)
	out := trackedPipe(t)
	send := trackedPipe(t)
	register(outboundConns, TransactionTopic, h, out)
	register(tcpConnections, TransactionTopic, h, send)
	deleted := closeQuietOutbound(TransactionTopic, h, a, out)
	if len(deleted) != 1 {
		t.Fatalf("quiet death removed %v, want the send path under %v", deleted, h)
	}
	if !out.closed.Load() || !send.closed.Load() || inAnyMap(h) {
		t.Fatal("quiet death of the owner's handle left a connection open or registered")
	}
}
