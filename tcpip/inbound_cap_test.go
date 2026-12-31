package tcpip

import (
	"net"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func TestInboundCapReached(t *testing.T) {
	topic := [2]byte{'Z', 'Z'} // a test-only topic, not a real one
	PeersMutex.Lock()
	tcpConnections[topic] = make(map[[4]byte]net.Conn)
	PeersMutex.Unlock()
	defer func() {
		PeersMutex.Lock()
		delete(tcpConnections, topic)
		PeersMutex.Unlock()
	}()

	if inboundCapReached(topic) {
		t.Fatal("empty topic must not be at cap")
	}

	// Fill to cap-1 distinct fake connections (nil net.Conn is fine — only the count matters).
	PeersMutex.Lock()
	for i := 0; i < common.MaxInboundConnectionsPerTopic-1; i++ {
		ip := [4]byte{byte(i / 256), byte(i % 256), 0, 0}
		tcpConnections[topic][ip] = nil
	}
	PeersMutex.Unlock()
	if inboundCapReached(topic) {
		t.Fatalf("cap-1 (%d) connections must not be at cap", common.MaxInboundConnectionsPerTopic-1)
	}

	// One more reaches the cap.
	PeersMutex.Lock()
	tcpConnections[topic][[4]byte{255, 255, 255, 255}] = nil
	PeersMutex.Unlock()
	if !inboundCapReached(topic) {
		t.Fatalf("%d connections must be at cap", common.MaxInboundConnectionsPerTopic)
	}
}

// GHSA-64hr-qc3f-55mf: handshakes let in below the cap do not publish past it.
func TestInboundCapHoldsAfterHandshakes(t *testing.T) {
	topic := [2]byte{'Z', 'Y'}
	PeersMutex.Lock()
	tcpConnections[topic] = make(map[[4]byte]net.Conn)
	for i := 0; i < common.MaxInboundConnectionsPerTopic-1; i++ {
		tcpConnections[topic][[4]byte{100, 1, byte(i), 1}] = nil
	}
	PeersMutex.Unlock()
	trusted := [4]byte{203, 0, 113, 9}
	bannedIPMutex.Lock()
	saved, had := whiteListIPs[trusted]
	whiteListIPs[trusted] = true
	bannedIPMutex.Unlock()
	t.Cleanup(func() {
		PeersMutex.Lock()
		delete(tcpConnections, topic)
		delete(acceptedConnections, topic)
		PeersMutex.Unlock()
		bannedIPMutex.Lock()
		if delete(whiteListIPs, trusted); had {
			whiteListIPs[trusted] = saved
		}
		bannedIPMutex.Unlock()
	})
	publish := func(ip [4]byte) (bool, *closeSpy) {
		a, b := net.Pipe()
		t.Cleanup(func() { a.Close(); b.Close() })
		c := &closeSpy{Conn: a}
		return publishAcceptedConn(topic, ip, common.Address{}, c), c
	}
	count := func() int {
		PeersMutex.RLock()
		defer PeersMutex.RUnlock()
		return len(tcpConnections[topic])
	}
	first := [4]byte{198, 51, 101, 1}
	for i := 0; i < maxPendingHandshakesPerTopic; i++ {
		ok, c := publish([4]byte{198, 51, 101, byte(i + 1)})
		if ok != (i == 0) || c.closed == ok {
			t.Fatalf("handshake %d: published %v, closed %v", i, ok, c.closed)
		}
	}
	if got := count(); got != common.MaxInboundConnectionsPerTopic {
		t.Fatalf("%d connections, cap %d", got, common.MaxInboundConnectionsPerTopic)
	}
	// A peer may still replace its own connection, and a trusted one connect.
	if ok, _ := publish(first); !ok || count() != common.MaxInboundConnectionsPerTopic {
		t.Fatal("a full topic refuses a peer's replacement")
	}
	if ok, _ := publish(trusted); !ok {
		t.Fatal("a full topic refuses a whitelisted source")
	}
}

type closeSpy struct {
	net.Conn
	closed bool
}

func (c *closeSpy) Close() error { c.closed = true; return c.Conn.Close() }
