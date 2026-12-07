package tcpip

import (
	"bytes"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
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
	// Stage 3B: the handshake itself refuses another node on SS, before
	// any KEM work or signature (ErrHandshakeNotSelf).
	if _, _, err := HandshakeInitiator(c, newTestIdentity(t), SelfNonceTopic); err == nil {
		t.Fatal("another node's self-nonce handshake completed")
	}
	select {
	case err := <-res:
		if !errors.Is(err, ErrHandshakeNotSelf) {
			t.Fatalf("inbound self-nonce handshake by another node: err = %v, want ErrHandshakeNotSelf", err)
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
		if _, _, err := HandshakeInitiator(c, self, SelfNonceTopic); err != nil {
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
	setPortForTest(t, SelfNonceTopic, l.Addr().(*net.TCPAddr).Port)
	other := newTestIdentity(t)
	closed := make(chan error, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			closed <- err
			return
		}
		defer c.Close()
		// Stage 3B: the other node's responder refuses our key on SS
		// itself, before answering.
		_, _, err = HandshakeResponder(c, other, SelfNonceTopic)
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
	if err := <-closed; !errors.Is(err, ErrHandshakeNotSelf) {
		t.Fatalf("the other node's responder returned %v, want ErrHandshakeNotSelf", err)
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

// R20: a ban never closes the node's own self-nonce link - behind a hairpin
// NAT it is keyed by the router's address - and the other topics are severed
// as before.
func TestBanKeepsOwnSelfNonceLink(t *testing.T) {
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	fakeBanClock(t, 9_000_000)
	router := [4]byte{203, 0, 113, 99}
	self := trackedPipe(t)
	register(tcpConnections, SelfNonceTopic, router, self)
	h := HandleForPeer(nodeIDn(9500), router)
	other := trackedPipe(t)
	register(tcpConnections, SyncTopic, h, other)
	BanIP(router)
	if self.closed.Load() || !HasConnection(SelfNonceTopic, router) {
		t.Fatal("a ban of the router's address cut our own self-nonce link")
	}
	if !other.closed.Load() {
		t.Fatal("the ban left the source's sync connection open")
	}
}

// R20: a banned source address is admitted on the self-nonce topic when the
// handshake proves the peer is this node; another node is still refused
// there, and the ban holds on every other topic.
func TestBannedSourceAdmittedForOwnSelfNonceLink(t *testing.T) {
	withListenerWallet(t)
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	fakeBanClock(t, common.GetCurrentTimeStampInSecond())
	src := [4]byte{127, 0, 0, 1}
	// Loopback stands for a router's address here: never whitelisted.
	bannedIPMutex.Lock()
	wasWhite := whiteListIPs[src]
	delete(whiteListIPs, src)
	bannedIPMutex.Unlock()
	t.Cleanup(func() {
		bannedIPMutex.Lock()
		if wasWhite {
			whiteListIPs[src] = true
		}
		bannedIPMutex.Unlock()
	})
	BanIP(src)
	if !IsIPBanned(src) {
		t.Fatal("setup: source not banned")
	}
	connRateMutex.Lock()
	delete(connRate, src)
	connRateMutex.Unlock()
	self, err := activeWalletIdentity()
	if err != nil {
		t.Fatal(err)
	}
	accept := func(topic [2]byte, id HandshakeIdentity) error {
		l, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		res := make(chan error, 1)
		go func() { _, err := Accept(topic, l); res <- err }()
		c, err := net.Dial("tcp", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if err := <-res; err != nil {
			return err
		}
		_, _, err = HandshakeInitiator(c, id, topic)
		return err
	}
	if err := accept(SyncTopic, self); err == nil {
		t.Fatal("a banned source was admitted on the sync topic")
	}
	if err := accept(SelfNonceTopic, self); err != nil {
		t.Fatalf("our own self-nonce re-dial from a banned address refused: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !HasConnection(SelfNonceTopic, src) {
		if time.Now().After(deadline) {
			t.Fatal("our own self-nonce link from a banned address not published")
		}
		time.Sleep(10 * time.Millisecond)
	}
	PeersMutex.Lock()
	CloseAndRemoveConnection(tcpConnections[SelfNonceTopic][src])
	PeersMutex.Unlock()
	_ = accept(SelfNonceTopic, newTestIdentity(t))
	time.Sleep(300 * time.Millisecond)
	if keys := selfNonceKeys(); len(keys) != 0 {
		t.Fatalf("another node's self-nonce connection from a banned address published under %v", keys)
	}
}

// M-3: when a RE-DIAL of our self-nonce link is answered by another node, the
// link is refused and discovery is asked to establish it again (the
// subscriber quits on EXIT; without the notification the self link stayed
// down until restart).
func TestSelfNonceRedialRefusalAsksReconnect(t *testing.T) {
	withListenerWallet(t)
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	self, err := activeWalletIdentity()
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	setPortForTest(t, SelfNonceTopic, l.Addr().(*net.TCPAddr).Port)
	connRateMutex.Lock()
	delete(connRate, [4]byte{127, 0, 0, 1})
	connRateMutex.Unlock()
	for len(ChanPeer) > 0 {
		<-ChanPeer
	}
	foreign := newTestIdentity(t)
	foreignErr := make(chan error, 1)
	go func() {
		// First dial: answered by this node. The test then closes the
		// dialer's own stream - a transient read error (not a corrupt
		// record, which since stage 3B ends the lifecycle instead), which
		// makes the loop re-dial after ConnectionMaxTries.
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		if _, _, err := HandshakeResponder(c, self, SelfNonceTopic); err != nil {
			return
		}
		// The re-dial: answered by another node.
		c2, err := l.Accept()
		if err != nil {
			return
		}
		defer c2.Close()
		// Stage 3B: the other node refuses our key on SS itself.
		_, _, err = HandshakeResponder(c2, foreign, SelfNonceTopic)
		foreignErr <- err
	}()
	recv := make(chan []byte, 8)
	done := make(chan struct{})
	go func() { StartNewConnection([4]byte{127, 0, 0, 1}, recv, SelfNonceTopic); close(done) }()
	closed := false
	for wait := time.Now().Add(3 * time.Second); !closed; time.Sleep(10 * time.Millisecond) {
		PeersMutex.Lock()
		for _, oc := range outboundConns[SelfNonceTopic] {
			oc.Close()
			closed = true
		}
		PeersMutex.Unlock()
		if !closed && time.Now().After(wait) {
			t.Fatal("the first self-nonce stream was not registered")
		}
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("refused self-nonce re-dial did not end the loop")
	}
	want := append(SelfNonceTopic[:], 127, 0, 0, 1)
	deadline := time.After(time.Second)
	for {
		select {
		case d := <-ChanPeer:
			if bytes.Equal(d, want) {
				if keys := selfNonceKeys(); len(keys) != 0 {
					t.Fatalf("refused re-dial left a registration under %v", keys)
				}
				select {
				case err := <-foreignErr:
					if !errors.Is(err, ErrHandshakeNotSelf) {
						t.Fatalf("the other node's responder returned %v, want ErrHandshakeNotSelf", err)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("the other node's responder did not end")
				}
				return
			}
		case <-deadline:
			t.Fatal("refused self-nonce re-dial did not ask discovery to reconnect")
		}
	}
}
