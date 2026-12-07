package tcpip

import (
	"net"
	"net/netip"
	"testing"
)

func TestDiscoveredPeerScope(t *testing.T) {
	AllowPrivatePeers = false
	blocked := []string{
		"127.0.0.1", "127.5.5.5", "10.1.2.3", "172.16.0.1", "172.31.255.255", "192.168.1.1",
		"169.254.169.254", "224.0.0.1", "239.1.1.1", "0.0.0.0", "0.1.2.3", "100.64.0.1", "100.127.255.255",
		"192.0.2.1", "198.51.100.7", "203.0.113.9", "198.18.0.1", "198.19.255.255",
		"240.1.1.1", "255.255.255.255", "192.0.0.8",
		"::1", "::", "fc00::1", "fd12:3456::1", "fe80::1", "ff02::1", "2001:db8::1", "::ffff:10.0.0.1",
	}
	for _, s := range blocked {
		if IsGlobalUnicastAddr(netip.MustParseAddr(s)) {
			t.Errorf("%s must not be dialled", s)
		}
	}
	allowed := []string{"8.8.8.8", "1.1.1.1", "45.33.32.156", "100.63.255.255", "100.128.0.1", "172.15.0.1", "172.32.0.1", "2606:4700::1111", "::ffff:8.8.8.8"}
	for _, s := range allowed {
		if !IsGlobalUnicastAddr(netip.MustParseAddr(s)) {
			t.Errorf("%s is public and must be dialled", s)
		}
	}
}

func TestDiscoveredPeerDialableOverrides(t *testing.T) {
	priv := [4]byte{192, 168, 77, 5}
	op := [4]byte{10, 9, 9, 9}
	// Every global the test sets goes back, so it passes under -count>1.
	savedAllow := AllowPrivatePeers
	bannedIPMutex.Lock()
	savedWhite := whiteListIPs
	whiteListIPs = map[[4]byte]bool{}
	bannedIPMutex.Unlock()
	t.Cleanup(func() {
		AllowPrivatePeers = savedAllow
		bannedIPMutex.Lock()
		whiteListIPs = savedWhite
		bannedIPMutex.Unlock()
		operatorPeersMutex.Lock()
		delete(operatorPeers, op)
		operatorPeersMutex.Unlock()
	})
	AllowPrivatePeers = false
	if DiscoveredPeerDialable(priv) {
		t.Fatal("private address dialled by default")
	}
	if !DiscoveredPeerDialable([4]byte{8, 8, 8, 8}) {
		t.Fatal("public address refused")
	}
	AddWhiteListIPs(priv)
	if !DiscoveredPeerDialable(priv) {
		t.Fatal("whitelisted address refused")
	}
	bannedIPMutex.Lock()
	whiteListIPs = map[[4]byte]bool{}
	bannedIPMutex.Unlock()
	if DiscoveredPeerDialable(op) {
		t.Fatal("unconfigured private address dialled")
	}
	AddOperatorPeer(op) // the CLI bootstrap peer
	if !DiscoveredPeerDialable(op) {
		t.Fatal("operator-configured (CLI) peer on a private IP refused")
	}
	AllowPrivatePeers = true
	if !DiscoveredPeerDialable([4]byte{127, 0, 0, 1}) || !DiscoveredPeerDialable([4]byte{240, 0, 0, 1}) {
		t.Fatal("ALLOW_PRIVATE_PEERS did not lift the scope")
	}
}

// Stage 2C final fix wave (task 9 a): the sources the operator chose - a
// WHITELIST_IP address, a CLI peer argument, a peer this node dialled out to
// on the topic - and no other.
func TestOperatorChosenSource(t *testing.T) {
	topic := SyncTopic
	wl, cli, out, other := [4]byte{10, 77, 0, 1}, [4]byte{10, 77, 0, 2}, [4]byte{10, 77, 0, 3}, [4]byte{10, 77, 0, 4}
	for _, ip := range [][4]byte{wl, cli, out, other} {
		if IsOperatorChosenSource(topic, ip) {
			t.Fatalf("%v chosen before anything was configured", ip)
		}
	}
	AddWhiteListIPs(wl)
	defer func() {
		bannedIPMutex.Lock()
		delete(whiteListIPs, wl)
		bannedIPMutex.Unlock()
	}()
	AddOperatorPeer(cli)
	defer func() {
		operatorPeersMutex.Lock()
		delete(operatorPeers, cli)
		operatorPeersMutex.Unlock()
	}()
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	PeersMutex.Lock()
	if _, ok := outboundConns[topic]; !ok {
		outboundConns[topic] = make(map[[4]byte]net.Conn)
	}
	outboundConns[topic][out] = conn
	PeersMutex.Unlock()
	defer func() {
		PeersMutex.Lock()
		delete(outboundConns[topic], out)
		PeersMutex.Unlock()
	}()
	for _, ip := range [][4]byte{wl, cli, out} {
		if !IsOperatorChosenSource(topic, ip) {
			t.Errorf("%v not reported as operator-chosen", ip)
		}
	}
	if IsOperatorChosenSource(TransactionTopic, out) {
		t.Error("an outbound peer of another topic counted")
	}
	if IsOperatorChosenSource(topic, other) {
		t.Error("an inbound-only source counted as operator-chosen")
	}
}
