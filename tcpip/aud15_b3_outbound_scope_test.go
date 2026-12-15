package tcpip

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// Audit 2026-12-15 B3/B4: outbound lifecycles are bounded for addresses the
// network told us about, operator-configured addresses keep their room, and
// inbound connections count for nothing here.

func resetOutboundScope(t *testing.T) {
	t.Helper()
	dialingMutex.Lock()
	savedDial := dialing
	dialing = map[[6]byte]dialState{}
	dialingMutex.Unlock()
	operatorPeersMutex.Lock()
	savedOps := operatorPeers
	operatorPeers = map[[4]byte]bool{}
	operatorPeersMutex.Unlock()
	chosenPeers.Lock()
	savedChosen := chosenPeers.at
	chosenPeers.at = map[[4]byte]time.Time{}
	chosenPeers.Unlock()
	t.Cleanup(func() {
		dialingMutex.Lock()
		dialing = savedDial
		dialingMutex.Unlock()
		operatorPeersMutex.Lock()
		operatorPeers = savedOps
		operatorPeersMutex.Unlock()
		chosenPeers.Lock()
		chosenPeers.at = savedChosen
		chosenPeers.Unlock()
	})
}

func TestDiscoveredOutboundLifecyclesAreCapped(t *testing.T) {
	resetOutboundScope(t)
	limit := MaxDiscoveredOutbound()
	if limit != 3*common.MaxPeersConnected {
		t.Fatalf("limit %d, want three topics for each of %d peers", limit, common.MaxPeersConnected)
	}
	topics := [][2]byte{NonceTopic, SyncTopic, TransactionTopic}
	n := 0
	for i := 0; n < limit; i++ {
		ip := [4]byte{8, 8, byte(i), 1}
		for _, topic := range topics {
			if n == limit {
				break
			}
			if why := beginDial(topic, ip); why != "" {
				t.Fatalf("lifecycle %d refused below the limit: %s", n, why)
			}
			n++
		}
	}
	over := [4]byte{9, 9, 9, 9}
	if why := beginDial(SyncTopic, over); why == "" {
		t.Fatal("a discovered address got a lifecycle past the limit")
	}
	// Racing requests never exceed it.
	done := make(chan bool, 32)
	for i := 0; i < 32; i++ {
		go func(i int) { done <- beginDial(SyncTopic, [4]byte{7, 7, 7, byte(i)}) == "" }(i)
	}
	for i := 0; i < 32; i++ {
		if <-done {
			t.Fatal("a racing request passed a full limit")
		}
	}
	// An operator's peer keeps its room, on every topic.
	op := [4]byte{10, 1, 1, 1}
	AddOperatorPeer(op)
	for _, topic := range topics {
		if why := beginDial(topic, op); why != "" {
			t.Fatalf("an operator's peer was refused its link on %c%c: %s", topic[0], topic[1], why)
		}
	}
	// The self-nonce link is outside the limit.
	if why := beginDial(SelfNonceTopic, [4]byte{127, 0, 0, 1}); why != "" {
		t.Fatalf("the self-nonce link was refused: %s", why)
	}
	// One lifecycle per (topic, address).
	if why := beginDial(SyncTopic, op); why == "" {
		t.Fatal("a second lifecycle for one topic and address started")
	}
	// A lifecycle that ends frees its place.
	endDial(SyncTopic, [4]byte{8, 8, 0, 1})
	if why := beginDial(SyncTopic, over); why != "" {
		t.Fatalf("a freed place was not given out: %s", why)
	}
}

func TestOutboundCountsIgnoreInboundConnections(t *testing.T) {
	resetOutboundScope(t)
	isolateConnMaps(t)
	resetHandlesForEviction(t)
	// Six inbound peers on every topic: accepted connections that are also
	// our send legs.
	PeersMutex.Lock()
	for i := 0; i < 6; i++ {
		ip := [4]byte{203, 0, 113, byte(10 + i)}
		for _, topic := range [][2]byte{NonceTopic, SyncTopic, TransactionTopic} {
			tcpConnections[topic][ip] = nil
			acceptedConnections[topic][ip] = nil
		}
	}
	PeersMutex.Unlock()
	if GetPeersCount() < common.MaxPeersConnected {
		t.Fatal("test setup: the inbound peers are not counted as peers")
	}
	if n := DiscoveredOutboundPeers(); n != 0 {
		t.Fatalf("%d discovered outbound peers with inbound connections only", n)
	}
	op1, op2 := [4]byte{10, 1, 1, 1}, [4]byte{10, 1, 1, 2}
	AddOperatorPeer(op1)
	AddOperatorPeer(op2)
	for _, topic := range [][2]byte{NonceTopic, SyncTopic, TransactionTopic} {
		if beginDial(topic, op1) != "" {
			t.Fatal("setup")
		}
	}
	if !OutboundLifecycle(SyncTopic, op1) || OutboundLifecycle(SyncTopic, op2) {
		t.Fatal("OutboundLifecycle does not tell the linked operator peer from the missing one")
	}
	// An inbound connection FROM op2 is no outbound link to it.
	PeersMutex.Lock()
	tcpConnections[SyncTopic][op2] = nil
	acceptedConnections[SyncTopic][op2] = nil
	PeersMutex.Unlock()
	if OutboundLifecycle(SyncTopic, op2) {
		t.Fatal("an inbound connection counted as an outbound link")
	}
	if n := DiscoveredOutboundPeers(); n != 0 {
		t.Fatalf("operator peers counted as discovered: %d", n)
	}
	// An attempt in progress is no peer yet; an established link is.
	if beginDial(SyncTopic, [4]byte{8, 8, 8, 8}) != "" || beginDial(NonceTopic, [4]byte{8, 8, 8, 8}) != "" {
		t.Fatal("setup")
	}
	if n := DiscoveredOutboundPeers(); n != 0 {
		t.Fatalf("%d discovered outbound peers while their dials are still pending", n)
	}
	PeersMutex.Lock()
	outboundConns[SyncTopic][[4]byte{8, 8, 8, 8}] = nil
	outboundConns[NonceTopic][[4]byte{8, 8, 8, 8}] = nil
	outboundConns[SyncTopic][op1] = nil
	PeersMutex.Unlock()
	if n := DiscoveredOutboundPeers(); n != 1 {
		t.Fatalf("%d discovered outbound peers, want 1 (two topics of one address)", n)
	}
}

// Whom the node may dial when a notification names it: an operator's peer,
// or one discovery chose a short while ago - never a peer only because it
// connected to us.
func TestMayDialOnlyOperatorAndChosenPeers(t *testing.T) {
	resetOutboundScope(t)
	now := time.Now()
	inbound, chosen, op := [4]byte{203, 0, 113, 50}, [4]byte{8, 8, 4, 4}, [4]byte{10, 1, 1, 1}
	AddOperatorPeer(op)
	markChosenPeerAt(chosen, now)
	if MayDialAt(inbound, now) {
		t.Fatal("a peer that only connected to us may be dialled back")
	}
	if !MayDialAt(op, now) || !MayDialAt(chosen, now) {
		t.Fatal("an operator's or a chosen peer may not be dialled")
	}
	if MayDialAt(chosen, now.Add(chosenPeerLifetime+time.Second)) {
		t.Fatal("a chosen peer stayed dialable past its lifetime")
	}
	for i := 0; i < maxChosenPeers+10; i++ {
		markChosenPeerAt([4]byte{8, 9, byte(i >> 8), byte(i)}, now.Add(time.Duration(i)*time.Millisecond))
	}
	chosenPeers.Lock()
	n := len(chosenPeers.at)
	chosenPeers.Unlock()
	if n > maxChosenPeers {
		t.Fatalf("%d chosen peers kept, bound %d", n, maxChosenPeers)
	}
}
