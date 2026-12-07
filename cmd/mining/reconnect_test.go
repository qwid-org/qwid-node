package main

import (
	"testing"
	"time"
)

// AUD5-3B-10 (design section 5 item 6): the main loop's reconnect cooldown
// per (topic, ip) keeps its rule and holds at most maxReconnectEntries keys.

func reconnectKey(i int) [6]byte {
	return [6]byte{'B', 'B', 100, byte(i >> 16), byte(i >> 8), byte(i)}
}

func TestReconnectGateBoundedAndCooldown(t *testing.T) {
	if maxReconnectEntries != 4096 {
		t.Fatalf("maxReconnectEntries = %d, want 4096", maxReconnectEntries)
	}
	g := newReconnectGate(10 * time.Second)
	now := time.Unix(1_000_000, 0)
	k := [6]byte{'T', 'T', 198, 51, 100, 7}
	if !g.allow(k, now) {
		t.Fatal("a first reconnect was refused")
	}
	if g.allow(k, now.Add(9*time.Second)) {
		t.Fatal("a reconnect within the cooldown was allowed")
	}
	if !g.allow(k, now.Add(10*time.Second)) {
		t.Fatal("a reconnect after the cooldown was refused")
	}

	// 5000 keys within one cooldown: every one is allowed (none is refused
	// because of the others), and the table stays bounded.
	start := now.Add(10 * time.Second)
	for i := 0; i < 5000; i++ {
		if !g.allow(reconnectKey(i), start.Add(time.Duration(i)*time.Microsecond)) {
			t.Fatalf("key %d refused", i)
		}
	}
	if n := len(g.last); n > maxReconnectEntries {
		t.Fatalf("the reconnect table holds %d keys, bound %d", n, maxReconnectEntries)
	}
	// A key still in the table keeps its cooldown.
	if g.allow(reconnectKey(4999), start.Add(time.Second)) {
		t.Fatal("a key in the table was allowed inside its cooldown")
	}
	// Documented limit (ruling R17): the oldest key, evicted by more than
	// maxReconnectEntries keys within its cooldown, may re-dial early.
	if _, stays := g.last[k]; stays {
		t.Fatal("setup: the oldest key was not evicted")
	}
	if !g.allow(k, start.Add(time.Second)) {
		t.Fatal("ruling R17 limit changed: an evicted key is refused inside its cooldown")
	}

	// Entries past the cooldown leave first.
	later := start.Add(time.Minute)
	for i := len(g.last); i < maxReconnectEntries; i++ {
		g.last[reconnectKey(10_000+i)] = later
	}
	if !g.allow([6]byte{'N', 'N', 198, 51, 100, 8}, later) {
		t.Fatal("a new key was refused")
	}
	for key, at := range g.last {
		if later.Sub(at) >= g.cooldown {
			t.Fatalf("an entry past its cooldown %v survived the bound", key)
		}
	}
	if n := len(g.last); n > maxReconnectEntries {
		t.Fatalf("%d entries, bound %d", n, maxReconnectEntries)
	}
}
