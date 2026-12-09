package main

import "time"

// maxReconnectEntries bounds the main loop's reconnect table (AUD5-3B-10,
// design section 5 item 6): before a NEW key goes in while it holds this
// many, the entries whose cooldown has passed leave, then - if it is still
// full - the oldest. Known limit (ruling R17): an evicted key still inside its
// cooldown may re-dial early, which needs more than maxReconnectEntries
// distinct keys within one cooldown.
const maxReconnectEntries = 4096

// reconnectGate is the main loop's cooldown per (topic, ip): a reconnect
// notification for a key is acted on at most once per cooldown. Used by one
// goroutine (the main loop): no lock.
type reconnectGate struct {
	cooldown time.Duration
	last     map[[6]byte]time.Time
}

func newReconnectGate(cooldown time.Duration) *reconnectGate {
	return &reconnectGate{cooldown: cooldown, last: make(map[[6]byte]time.Time)}
}

// allow reports whether a reconnect of key may start at now - not within
// cooldown of the key's previous one - and records it if so.
func (g *reconnectGate) allow(key [6]byte, now time.Time) bool {
	last, ok := g.last[key]
	if ok && now.Sub(last) < g.cooldown {
		return false
	}
	if !ok {
		g.makeRoom(now)
	}
	g.last[key] = now
	return true
}

// makeRoom makes room for a new key when the table is full: entries whose
// cooldown has passed leave (they would be allowed anyway), then the oldest.
func (g *reconnectGate) makeRoom(now time.Time) {
	if len(g.last) < maxReconnectEntries {
		return
	}
	for k, t := range g.last {
		if now.Sub(t) >= g.cooldown {
			delete(g.last, k)
		}
	}
	if len(g.last) < maxReconnectEntries {
		return
	}
	var oldestKey [6]byte
	var oldest time.Time
	first := true
	for k, t := range g.last {
		if first || t.Before(oldest) {
			oldestKey, oldest, first = k, t, false
		}
	}
	delete(g.last, oldestKey)
}
