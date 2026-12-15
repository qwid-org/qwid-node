package tcpip

import (
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// Outbound lifecycles (audit 2026-12-15 B3/B4).
//
// One lifecycle (StartNewConnection) is one TCP socket to one (topic,
// address): it holds its entry of the dialing table from its first connect
// attempt until it returns, in-loop re-dials included. So the table is the
// count of attempts in progress and of live outbound sockets together, for
// every path that dials - discovery, the operator's peers, reconnects.
//
//   - An address the operator configured (a CLI peer, WHITELIST_IP) always
//     gets its lifecycle: their number is the operator's.
//   - Every other address - one the network told us about - shares
//     MaxDiscoveredOutbound() lifecycles: three topics for each of
//     MaxPeersConnected peers. A further one is refused before any connect.
//   - The self-nonce link is outside both.
//
// Before this every peer that connected to us was dialled back (one more
// socket and receive loop per topic and source address, without a bound),
// and the thresholds that switch discovery and the re-dial of the operator's
// peers off counted inbound connections, so whoever filled our inbound side
// kept us from finding or regaining honest peers.

type dialState struct{ discovered bool }

// MaxDiscoveredOutbound is the number of outbound lifecycles to addresses
// the operator did not configure.
func MaxDiscoveredOutbound() int { return 3 * common.MaxPeersConnected }

// beginDial reserves the lifecycle of (topic, ip) and returns "", or says
// why it may not start.
func beginDial(topic [2]byte, ip [4]byte) string {
	key := dialKey(topic, ip)
	discovered := topic != SelfNonceTopic && !isConfiguredSource(ip)
	dialingMutex.Lock()
	defer dialingMutex.Unlock()
	if _, exists := dialing[key]; exists {
		return "connection already active or pending"
	}
	if discovered {
		n := 0
		for _, st := range dialing {
			if st.discovered {
				n++
			}
		}
		if n >= MaxDiscoveredOutbound() {
			return "outbound connection limit reached"
		}
	}
	dialing[key] = dialState{discovered: discovered}
	return ""
}

func endDial(topic [2]byte, ip [4]byte) {
	key := dialKey(topic, ip)
	dialingMutex.Lock()
	delete(dialing, key)
	dialingMutex.Unlock()
}

// OutboundLifecycle reports whether an outbound lifecycle to transport
// address ip on topic is live or being attempted. A connection ip made to us
// is none.
func OutboundLifecycle(topic [2]byte, ip [4]byte) bool {
	dialingMutex.Lock()
	defer dialingMutex.Unlock()
	_, ok := dialing[dialKey(topic, ip)]
	return ok
}

// DiscoveredOutboundPeers is the number of distinct addresses the operator
// did not configure to which an outbound link is ESTABLISHED: what discovery
// compares with MaxPeersConnected. Inbound connections are not counted, and
// neither are attempts in progress - addresses that never answer must not
// stand in for peers (the attempts have their own bounds: the lifecycle
// limit above and discovery's pending-dial budget).
func DiscoveredOutboundPeers() int {
	PeersMutex.RLock()
	defer PeersMutex.RUnlock()
	ips := map[[4]byte]struct{}{}
	for topic, conns := range outboundConns {
		if topic == SelfNonceTopic {
			continue
		}
		for key := range conns {
			ip := canonicalIP(key)
			if !isConfiguredSource(ip) && !IsSelfIP(ip) {
				ips[ip] = struct{}{}
			}
		}
	}
	return len(ips)
}

// ConfiguredPeers lists the addresses the operator configured: the CLI peer
// arguments and WHITELIST_IP, each once.
func ConfiguredPeers() [][4]byte {
	seen := map[[4]byte]struct{}{}
	var out [][4]byte
	add := func(ip [4]byte) {
		if _, ok := seen[ip]; !ok {
			seen[ip] = struct{}{}
			out = append(out, ip)
		}
	}
	operatorPeersMutex.RLock()
	for ip := range operatorPeers {
		add(ip)
	}
	operatorPeersMutex.RUnlock()
	bannedIPMutex.RLock()
	for ip := range whiteListIPs {
		add(ip)
	}
	bannedIPMutex.RUnlock()
	return out
}

// Chosen peers: the addresses discovery decided to dial. A reconnect
// notification is acted on only for one of them or for an operator's peer
// (MayDial), so a connection made TO us starts no dial back.
const (
	chosenPeerLifetime = 30 * time.Minute
	maxChosenPeers     = 64
)

var chosenPeers = struct {
	sync.Mutex
	at map[[4]byte]time.Time
}{at: map[[4]byte]time.Time{}}

// MarkChosenPeer records that discovery chose transport address ip.
func MarkChosenPeer(ip [4]byte) { markChosenPeerAt(ip, time.Now()) }

func markChosenPeerAt(ip [4]byte, now time.Time) {
	chosenPeers.Lock()
	defer chosenPeers.Unlock()
	if _, ok := chosenPeers.at[ip]; !ok && len(chosenPeers.at) >= maxChosenPeers {
		var oldest [4]byte
		first := true
		for k, t := range chosenPeers.at {
			if now.Sub(t) > chosenPeerLifetime {
				delete(chosenPeers.at, k)
				continue
			}
			if first || t.Before(chosenPeers.at[oldest]) {
				oldest, first = k, false
			}
		}
		if len(chosenPeers.at) >= maxChosenPeers && !first {
			delete(chosenPeers.at, oldest)
		}
	}
	chosenPeers.at[ip] = now
}

// MayDial reports whether the node may open an outbound link to transport
// address ip because a notification named it: an operator's peer, or one
// discovery chose within chosenPeerLifetime.
func MayDial(ip [4]byte) bool { return MayDialAt(ip, time.Now()) }

func MayDialAt(ip [4]byte, now time.Time) bool {
	if isConfiguredSource(ip) {
		return true
	}
	chosenPeers.Lock()
	defer chosenPeers.Unlock()
	t, ok := chosenPeers.at[ip]
	return ok && now.Sub(t) <= chosenPeerLifetime
}
