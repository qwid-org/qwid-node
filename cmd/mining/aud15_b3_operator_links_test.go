package main

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/tcpip"
)

// Audit 2026-12-15 B3: the links to the operator's peers are kept up one by
// one, whatever else is connected.

func TestOperatorLinkKeeperRedialsEveryMissingLink(t *testing.T) {
	a, b := [4]byte{10, 1, 1, 1}, [4]byte{10, 1, 1, 2}
	up := map[[6]byte]bool{}
	link := func(topic [2]byte, ip [4]byte) [6]byte {
		var k [6]byte
		copy(k[:2], topic[:])
		copy(k[2:], ip[:])
		return k
	}
	for _, topic := range peerTopics {
		up[link(topic, a)] = true
	}
	var dialled [][6]byte
	k := &operatorLinkKeeper{
		peers:  [][4]byte{a, b},
		linked: func(topic [2]byte, ip [4]byte) bool { return up[link(topic, ip)] },
		banned: func([4]byte) bool { return false },
		dial:   func(topic [2]byte, ip [4]byte) { dialled = append(dialled, link(topic, ip)) },
		next:   map[[4]byte]time.Time{},
		wait:   map[[4]byte]time.Duration{},
	}
	now := time.Now()
	k.tick(now)
	if len(dialled) != len(peerTopics) {
		t.Fatalf("dialled %v, want the three links of the missing peer", dialled)
	}
	for _, d := range dialled {
		if [4]byte(d[2:]) != b {
			t.Fatalf("dialled %v, a peer whose links are up", d)
		}
	}
	// It keeps trying after the first series failed, with a growing pause.
	dialled = nil
	k.tick(now.Add(time.Second))
	if len(dialled) != 0 {
		t.Fatal("re-dialled inside the pause")
	}
	at := now
	var gaps []time.Duration
	for i := 0; i < 8; i++ {
		start := at
		for len(dialled) == 0 {
			at = at.Add(time.Second)
			k.tick(at)
			if at.Sub(start) > time.Hour {
				t.Fatal("the keeper gave up on a missing peer")
			}
		}
		gaps = append(gaps, at.Sub(start))
		dialled = nil
	}
	if gaps[len(gaps)-1] > operatorRedialMax+time.Second {
		t.Fatalf("pause %v above the bound %v", gaps[len(gaps)-1], operatorRedialMax)
	}
	if gaps[len(gaps)-1] <= gaps[0] {
		t.Fatalf("the pause does not grow: %v", gaps)
	}
	// One missing topic of an otherwise linked peer is re-dialled alone.
	delete(up, link(tcpip.TransactionTopic, a))
	for _, topic := range peerTopics {
		up[link(topic, b)] = true
	}
	dialled = nil
	k.tick(at.Add(time.Hour))
	if len(dialled) != 1 || dialled[0] != link(tcpip.TransactionTopic, a) {
		t.Fatalf("dialled %v, want the one missing link", dialled)
	}
	// A peer whose links are all up has its pause reset.
	if k.wait[b] != 0 {
		t.Fatalf("pause of a linked peer: %v", k.wait[b])
	}
	// A banned peer is not dialled.
	k.banned = func(ip [4]byte) bool { return ip == a }
	dialled = nil
	k.tick(at.Add(2 * time.Hour))
	if len(dialled) != 0 {
		t.Fatal("dialled a banned peer")
	}
}
