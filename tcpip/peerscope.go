package tcpip

import (
	"net/netip"
	"sync"
)

// NP-H12: scope of the destinations the node dials on a peer's say-so.
//
// An address learned from a peer's 'hi' (PP tag) is attacker-chosen. Without a
// scope a peer can aim the node at its own LAN, at loopback services or at
// link-local/metadata endpoints. Only globally routable unicast addresses are
// dialled, except for operator-configured ones (see below).

var (
	// AllowPrivatePeers (env ALLOW_PRIVATE_PEERS=true) lifts the scope for LAN
	// and devnet setups. Set once at startup from the environment.
	AllowPrivatePeers bool

	operatorPeersMutex sync.RWMutex
	operatorPeers      = map[[4]byte]bool{}
)

// AddOperatorPeer records an address the operator configured (the CLI peer
// arguments): it stays dialable when a peer advertises it, whatever its range.
func AddOperatorPeer(ip [4]byte) {
	operatorPeersMutex.Lock()
	operatorPeers[ip] = true
	operatorPeersMutex.Unlock()
}

// ranges that are not global unicast although netip does not flag them.
var nonGlobalPrefixes = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8",       // "this network"
		"100.64.0.0/10",   // shared address space (CGNAT)
		"192.0.0.0/24",    // IETF protocol assignments
		"192.0.2.0/24",    // documentation TEST-NET-1
		"192.88.99.0/24",  // deprecated 6to4 relay
		"198.18.0.0/15",   // benchmarking
		"198.51.100.0/24", // documentation TEST-NET-2
		"203.0.113.0/24",  // documentation TEST-NET-3
		"240.0.0.0/4",     // reserved (includes broadcast)
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// IsGlobalUnicastPeer reports whether ip is a routable public unicast address.
func IsGlobalUnicastPeer(ip [4]byte) bool {
	a := netip.AddrFrom4(ip)
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() ||
		a.IsMulticast() || a.IsUnspecified() {
		return false
	}
	for _, p := range nonGlobalPrefixes {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// IsGlobalUnicastAddr is the same test for an address of either family (IPv4
// mapped IPv6 is unmapped first).
func IsGlobalUnicastAddr(a netip.Addr) bool {
	a = a.Unmap()
	if a.Is4() {
		return IsGlobalUnicastPeer(a.As4())
	}
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() ||
		a.IsMulticast() || a.IsUnspecified() {
		return false
	}
	// 2000::/3 is the only global unicast block assigned; documentation
	// 2001:db8::/32 inside it is not routable.
	if !netip.MustParsePrefix("2000::/3").Contains(a) || netip.MustParsePrefix("2001:db8::/32").Contains(a) {
		return false
	}
	return true
}

// DiscoveredPeerDialable reports whether an address learned from a peer may be
// dialled: global unicast, or whitelisted, or an operator-configured peer, or
// everything when ALLOW_PRIVATE_PEERS is on.
func DiscoveredPeerDialable(ip [4]byte) bool {
	if AllowPrivatePeers || IsGlobalUnicastPeer(ip) || isWhitelisted(ip) {
		return true
	}
	operatorPeersMutex.RLock()
	defer operatorPeersMutex.RUnlock()
	return operatorPeers[ip]
}

// isConfiguredSource reports whether ip is an address the operator
// configured: a WHITELIST_IP address or a CLI peer argument
// (AddOperatorPeer). Unlike IsOperatorChosenSource it does not name the
// peers we hold an outbound connection to, which peer discovery can make us
// dial on a remote party's say-so (ruling R15: the reserved handshake slots).
// It takes no PeersMutex.
func isConfiguredSource(ip [4]byte) bool {
	if isWhitelisted(ip) {
		return true
	}
	operatorPeersMutex.RLock()
	defer operatorPeersMutex.RUnlock()
	return operatorPeers[ip]
}

// IsConfiguredSource is isConfiguredSource or one of this node's own
// addresses (IsSelfIP): the sources the node-wide budgets keep their floors
// for - the gossip verification reserve (LEDGER-08) and the sync run bodies'
// floor (NETWORK-02). Not the peers we merely dialled, which peer discovery
// can make us dial on a remote party's say-so (ruling R15).
func IsConfiguredSource(ip [4]byte) bool {
	return isConfiguredSource(ip) || IsSelfIP(ip)
}

// IsOperatorChosenSource reports whether source IP ip is one the operator
// chose rather than one that reached us: a WHITELIST_IP address, a CLI peer
// argument (AddOperatorPeer), or a peer this node holds an outbound
// connection to on topic (stage 2C final, task 9 a). Their number is set by
// the operator's configuration and by our own dialling, never by inbound
// sources.
func IsOperatorChosenSource(topic [2]byte, ip [4]byte) bool {
	if isWhitelisted(ip) {
		return true
	}
	operatorPeersMutex.RLock()
	cli := operatorPeers[ip]
	operatorPeersMutex.RUnlock()
	if cli {
		return true
	}
	PeersMutex.RLock()
	defer PeersMutex.RUnlock()
	for key := range outboundConns[topic] {
		if key == ip || canonicalIP(key) == ip {
			return true
		}
	}
	return false
}
