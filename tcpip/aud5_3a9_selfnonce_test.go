package tcpip

import (
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// acceptOne listens on a loopback port, runs completeInboundHandshake on
// the first accepted connection as the topic's listener would, and returns
// the dialing end and the handshake's result.
func acceptOne(t *testing.T, topic [2]byte, src [4]byte) (net.Conn, <-chan error) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	res := make(chan error, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			res <- err
			return
		}
		res <- completeInboundHandshake(topic, c.(*net.TCPConn), src)
	}()
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, res
}

func selfNonceKeys() [][4]byte {
	PeersMutex.RLock()
	defer PeersMutex.RUnlock()
	var keys [][4]byte
	for _, m := range []map[[2]byte]map[[4]byte]net.Conn{tcpConnections, acceptedConnections} {
		for k := range m[SelfNonceTopic] {
			keys = append(keys, k)
		}
	}
	return keys
}

// NETWORK-04: on the self-nonce topic a handshake by another node is refused
// - closed, nothing published, nobody banned - whatever address it comes from.
func TestSelfNonceRefusesOtherNode(t *testing.T) {
	withListenerWallet(t)
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	src := [4]byte{198, 51, 100, 7} // e.g. the router of a hairpin NAT
	c, res := acceptOne(t, SelfNonceTopic, src)
	if _, _, err := HandshakeInitiator(c, newTestIdentity(t)); err != nil {
		t.Fatalf("handshake itself should complete: %v", err)
	}
	select {
	case err := <-res:
		if err == nil || !strings.Contains(err.Error(), "self-nonce connection from another node") {
			t.Fatalf("inbound self-nonce handshake by another node: err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("handshake did not finish")
	}
	if keys := selfNonceKeys(); len(keys) != 0 {
		t.Fatalf("another node's self-nonce connection was published under %v", keys)
	}
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("refused connection not closed: read err = %v", err)
	}
	if IsIPBanned(src) {
		t.Fatal("a refused self-nonce connection must not ban its source")
	}
}

// NETWORK-04: our own self-nonce connection is recognised by its node id,
// from loopback and from the external address alike.
func TestSelfNonceAcceptsSelf(t *testing.T) {
	withListenerWallet(t)
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	self, err := activeWalletIdentity()
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range [][4]byte{{127, 0, 0, 1}, {198, 51, 100, 8}} {
		c, res := acceptOne(t, SelfNonceTopic, src)
		if _, _, err := HandshakeInitiator(c, self); err != nil {
			t.Fatalf("self handshake from %v: %v", src, err)
		}
		select {
		case err := <-res:
			if err != nil {
				t.Fatalf("own self-nonce connection from %v refused: %v", src, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("handshake did not finish")
		}
		if !HasConnection(SelfNonceTopic, src) {
			t.Fatalf("own self-nonce connection from %v not published under its transport address", src)
		}
	}
}

// NETWORK-04, dialing side: when the address our self-nonce link dials is
// answered by another node (a NAT forwarding to the wrong host), the link is
// refused and nothing is registered.
func TestSelfNonceDialRefusesOtherNode(t *testing.T) {
	withListenerWallet(t)
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	old := Ports[SelfNonceTopic]
	Ports[SelfNonceTopic] = l.Addr().(*net.TCPAddr).Port
	t.Cleanup(func() { Ports[SelfNonceTopic] = old })
	other := newTestIdentity(t)
	closed := make(chan error, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			closed <- err
			return
		}
		defer c.Close()
		if _, _, err := HandshakeResponder(c, other); err != nil {
			closed <- err
			return
		}
		c.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, err = c.Read(make([]byte, 1))
		closed <- err
	}()
	recv := make(chan []byte, 4)
	done := make(chan struct{})
	go func() { StartNewConnection([4]byte{127, 0, 0, 1}, recv, SelfNonceTopic); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("self-nonce dial answered by another node did not end")
	}
	if err := <-closed; err != io.EOF {
		t.Fatalf("the other node's end saw %v, want EOF (connection closed)", err)
	}
	if keys := selfNonceKeys(); len(keys) != 0 {
		t.Fatalf("self-nonce link to another node registered under %v", keys)
	}
	PeersMutex.RLock()
	n := len(outboundConns[SelfNonceTopic])
	PeersMutex.RUnlock()
	if n != 0 {
		t.Fatal("self-nonce link to another node registered as an outbound stream")
	}
}

// NETWORK-04: a ban severs the source's connections on the self-nonce topic
// too.
func TestBanIPClosesSelfNonceConnections(t *testing.T) {
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	ip := [4]byte{203, 0, 113, 92}
	t.Cleanup(func() {
		bannedIPMutex.Lock()
		delete(bannedIP, ip)
		delete(banHistory, ip)
		bannedIPMutex.Unlock()
	})
	h := HandleForPeer(nodeIDn(9300), ip)
	conn := trackedPipe(t)
	register(tcpConnections, SelfNonceTopic, h, conn)
	BanIP(ip)
	if !conn.closed.Load() {
		t.Fatal("ban left a self-nonce connection of the banned source open")
	}
	if HasConnection(SelfNonceTopic, h) {
		t.Fatal("banned source's self-nonce connection still registered")
	}
}
