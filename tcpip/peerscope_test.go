package tcpip

import (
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
	whiteListIPs = map[[4]byte]bool{}
	op := [4]byte{10, 9, 9, 9}
	if DiscoveredPeerDialable(op) {
		t.Fatal("unconfigured private address dialled")
	}
	AddOperatorPeer(op) // the CLI bootstrap peer
	if !DiscoveredPeerDialable(op) {
		t.Fatal("operator-configured (CLI) peer on a private IP refused")
	}
	AllowPrivatePeers = true
	defer func() { AllowPrivatePeers = false }()
	if !DiscoveredPeerDialable([4]byte{127, 0, 0, 1}) || !DiscoveredPeerDialable([4]byte{240, 0, 0, 1}) {
		t.Fatal("ALLOW_PRIVATE_PEERS did not lift the scope")
	}
}
