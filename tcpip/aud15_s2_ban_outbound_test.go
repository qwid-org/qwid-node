package tcpip

import (
	"net"
	"testing"
	"time"
)

// Audit 2026-12-15 S2: a ban severs every connection to its source - also a
// stream we dialled that is no send path, and an accepted one that is none -
// and no link to that address comes back while the ban runs.

func clearBan(t *testing.T, ip [4]byte) {
	t.Helper()
	unban := func() {
		bannedIPMutex.Lock()
		delete(bannedIP, ip)
		delete(banHistory, ip)
		bannedIPMutex.Unlock()
	}
	unban()
	t.Cleanup(unban)
}

func TestBanClosesOutboundAndAcceptedOnlyStreams(t *testing.T) {
	isolateConnMaps(t)
	resetHandlesForEviction(t)
	ip := [4]byte{198, 51, 100, 78}
	clearBan(t, ip)
	out, outFar := net.Pipe()
	acc, accFar := net.Pipe()
	defer outFar.Close()
	defer accFar.Close()
	PeersMutex.Lock()
	outboundConns[SyncTopic][ip] = out        // dialled, not the send path
	acceptedConnections[NonceTopic][ip] = acc // accepted, not the send path
	PeersMutex.Unlock()

	BanIP(ip)

	PeersMutex.RLock()
	_, outLeft := outboundConns[SyncTopic][ip]
	_, accLeft := acceptedConnections[NonceTopic][ip]
	PeersMutex.RUnlock()
	if outLeft || accLeft {
		t.Fatalf("registrations left after the ban: outbound %v, accepted %v", outLeft, accLeft)
	}
	if _, err := out.Write([]byte("x")); err == nil {
		t.Fatal("the stream we dialled to a banned address is still open")
	}
	if _, err := acc.Write([]byte("x")); err == nil {
		t.Fatal("the accepted stream of a banned address is still open")
	}
}

// A dial that began before the ban registers nothing once the ban is on.
func TestBannedAddressRegistersNoDialledStream(t *testing.T) {
	isolateConnMaps(t)
	resetHandlesForEviction(t)
	ip, id := [4]byte{198, 51, 100, 79}, nodeIDn(79)
	clearBan(t, ip)
	key := HandleForPeer(id, ip)
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	BanIP(ip)
	if _, registered := registerDialedOutbound(SyncTopic, key, ip, id, a); registered {
		t.Fatal("a stream to a banned address was registered")
	}
	PeersMutex.RLock()
	n := len(tcpConnections[SyncTopic]) + len(outboundConns[SyncTopic])
	PeersMutex.RUnlock()
	if n != 0 {
		t.Fatalf("%d registrations for a banned address", n)
	}
}

// The lifecycle of a link we dialled ends when its address is banned, and
// does not re-dial in place.
func TestOutboundLifecycleEndsOnBanWithoutRedial(t *testing.T) {
	withListenerWallet(t)
	resetHandlesForEviction(t)
	isolateConnMaps(t)
	ip := [4]byte{127, 0, 0, 1}
	clearBan(t, ip)
	// Loopback is whitelisted in a node's set-up, and a whitelisted address
	// is never banned: lift that for this test.
	bannedIPMutex.Lock()
	wasWhite := whiteListIPs[ip]
	delete(whiteListIPs, ip)
	bannedIPMutex.Unlock()
	t.Cleanup(func() {
		bannedIPMutex.Lock()
		if wasWhite {
			whiteListIPs[ip] = true
		}
		bannedIPMutex.Unlock()
	})
	l := prepareLoopbackDial(t, SyncTopic)
	served := serveOutboundPeer(t, l, SyncTopic)
	recv, done := startOutboundLifecycle(SyncTopic)
	select {
	case far := <-served:
		t.Cleanup(func() { far.Close() })
	case <-time.After(3 * time.Second):
		t.Fatal("the responder did not serve")
	}
	time.Sleep(100 * time.Millisecond)
	banIP(ip, true)
	if !IsIPBanned(ip) {
		t.Fatal("test setup: the ban did not take")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the lifecycle of a link to a banned address did not end")
	}
	if !gotExit(recv) {
		t.Fatal("no EXIT to the subscriber")
	}
	l.SetDeadline(time.Now().Add(time.Second))
	if c, err := l.Accept(); err == nil {
		c.Close()
		t.Fatal("the loop re-dialled a banned address")
	}
	// A new lifecycle does not connect either.
	_, done2 := startOutboundLifecycle(SyncTopic)
	select {
	case <-done2:
	case <-time.After(3 * time.Second):
		t.Fatal("a lifecycle to a banned address did not return")
	}
	l.SetDeadline(time.Now().Add(500 * time.Millisecond))
	if c, err := l.Accept(); err == nil {
		c.Close()
		t.Fatal("a banned address was dialled")
	}
}
