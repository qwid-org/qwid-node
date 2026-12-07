package tcpip

import (
	"net"
	"testing"
)

// Task 9 deferred (1), final review: an outbound loop reading under a key no
// longer its peer's closes its own stream - closed, its sender stopped, its
// registrations removed by pointer - with no penalty, and leaves what
// another node holds under that key alone.
func TestStaleOutboundStreamClosed(t *testing.T) {
	isolateConnMaps(t)
	// Plain addresses stand for the keys: the helper does not judge them.
	h := [4]byte{198, 51, 100, 9}
	other := [4]byte{198, 51, 100, 10}
	ours := trackedPipe(t)
	bSend, bRead := trackedPipe(t), trackedPipe(t)
	PeersMutex.Lock()
	tcpConnections[SyncTopic][h] = bSend
	outboundConns[SyncTopic][h] = bRead
	tcpConnections[SyncTopic][other] = ours // our stream, still a send path
	validPeersConnected[h], validPeersConnected[other] = 100, 100
	PeersMutex.Unlock()
	if n := QueueFramesForTest(SyncTopic, other, 1, []byte("ours")); n != 1 {
		t.Fatalf("queued %d frames on our stream", n)
	}
	if n := QueueFramesForTest(SyncTopic, h, 1, []byte("b")); n != 1 {
		t.Fatalf("queued %d frames on B's stream", n)
	}
	t.Cleanup(func() { stopSender(bSend) })

	dropStaleOutboundStream(SyncTopic, h, ours)

	if !ours.closed.Load() {
		t.Fatal("our stale stream was not closed")
	}
	if exists, stopped := senderStopped(ours); exists && !stopped {
		t.Fatal("our stale stream's sender still runs")
	}
	PeersMutex.RLock()
	_, stillOurs := tcpConnections[SyncTopic][other]
	send, read := tcpConnections[SyncTopic][h], outboundConns[SyncTopic][h]
	PeersMutex.RUnlock()
	if stillOurs {
		t.Fatal("our stale stream is still registered")
	}
	if send != net.Conn(bSend) || read != net.Conn(bRead) {
		t.Fatal("another node's registration under the key was removed")
	}
	if bSend.closed.Load() || bRead.closed.Load() {
		t.Fatal("another node's connections were closed")
	}
	if exists, stopped := senderStopped(bSend); !exists || stopped {
		t.Fatalf("B's sender: exists %v, stopped %v", exists, stopped)
	}
}
