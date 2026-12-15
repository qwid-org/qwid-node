package services

import (
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/tcpip"
)

// Fork-walk hold (node-local, no consensus or wire change).
//
// Two validators cut off from each other each build a branch of their own.
// The difficulty controller steers every branch to one block per
// common.BlockTimeInterval, so both grow at the same rate. When the link
// comes back, the node on the shorter branch walks down the longer one to its
// fork point (sendForkHeaderRequest, one bucket of headers per step). Each
// step judges the peer's branch against our CURRENT height, and the evidence
// it carries was taken when the step began: on a slow link (a step took
// almost two minutes on the 2026-12-14 testnet) our own new blocks overtook
// the evidence at every step ("competing branch ... reaches only X, below our
// Y"), and once the fork point sank below common.MaxForkRewindDepth the split
// was for good.
//
// So while a fork walk toward a branch that was LONGER than ours when the
// peer showed it is in progress, the node produces no block and sends no own
// nonce. The hold is memory only and bounded three ways (audit 2026-12-15 B1:
// a hold that ended after one step left no cooldown, so one eligible producer
// could renew it for ever with evidence it never completed):
//
//   - one walk: at most forkWalkHoldMax from its FIRST step; later steps of
//     the walk raise the tip it must reach, never the deadline. It also ends
//     when our height reaches that tip, when the walk gives up
//     (ClearForkWalkHold, by its own source only) and when a fork rewind
//     takes over (productionHold.go);
//   - one source (transport IP): after a hold of its own that ended WITHOUT a
//     rewind - timed out or given up alike - it starts no hold for
//     forkWalkSourceCooldown. Another source may;
//   - all sources: the time actually held within any forkWalkWindow is at
//     most forkWalkWindowBudget; a hold that starts with less left lasts only
//     that long.
//
// A source whose first request was never answered by the time its hold ran
// out loses one point of trust, once (forkWalkPenalize; the point also counts
// toward the ban threshold, as every trust loss does). One that answered -
// further steps, or a branch we then judged weaker or caught up with - keeps
// its trust: a slow link is no offence.
//
// None of this touches sync: the node still asks any peer for headers,
// verifies the branch and moves to a stronger fork as before. Only own
// blocks and own nonces are held.

const (
	// forkWalkHoldMax bounds one walk's hold from its first step.
	forkWalkHoldMax = 3 * time.Minute
	// forkWalkSourceCooldown follows a source's hold that ended without a
	// rewind, counted from its end.
	forkWalkSourceCooldown = 10 * time.Minute
	// forkWalkWindow and forkWalkWindowBudget: at most the budget is held
	// in any window, over all sources.
	forkWalkWindow       = 30 * time.Minute
	forkWalkWindowBudget = 10 * time.Minute
	// maxForkWalkSources bounds the cooldown table: expired entries leave
	// first, then the one ending soonest.
	maxForkWalkSources = 1024
)

type forkWalkSpan struct{ from, to time.Time }

var forkWalkHold struct {
	sync.Mutex
	active   bool
	source   [4]byte               // the transport IP whose walk holds
	peerTip  int64                 // the highest branch tip that walk was shown
	start    time.Time             // its first step
	until    time.Time             // start + what the walk was granted
	steps    int                   // steps of the walk: above 1, the source answered
	past     []forkWalkSpan        // ended holds still inside the window
	cooldown map[[4]byte]time.Time // source -> no new hold before
}

// forkWalkPenalize takes one point of trust from a source whose walk was
// never answered; replaced in tests.
var forkWalkPenalize = func(ip [4]byte) { tcpip.ReduceAndCheckIfBanIP(ip) }

// forkWalkSource is the key a peer's holds and cooldown are kept under: its
// transport IP, so a recycled handle or a second node id changes nothing.
func forkWalkSource(addr [4]byte) [4]byte {
	if ip, ok := tcpip.RealIPForHandle(addr); ok {
		return ip
	}
	return addr
}

// HoldProductionForForkWalk records a step of source's fork walk toward a
// branch that reaches peerTip, above our height: the first step starts the
// hold if the source and the window allow one; later steps of the same walk
// only raise the tip. It reports whether production is held.
func HoldProductionForForkWalk(source [4]byte, peerTip int64, now time.Time) bool {
	source = forkWalkSource(source)
	forkWalkHold.Lock()
	charge, held := holdForForkWalkLocked(source, peerTip, now)
	forkWalkHold.Unlock()
	if charge != nil {
		forkWalkPenalize(*charge)
	}
	return held
}

func holdForForkWalkLocked(source [4]byte, peerTip int64, now time.Time) (charge *[4]byte, held bool) {
	if peerTip <= common.GetHeight() {
		return nil, false
	}
	if forkWalkHold.active && now.After(forkWalkHold.until) {
		charge = endForkWalkHoldLocked(forkWalkHold.until, false)
	}
	if forkWalkHold.active {
		if forkWalkHold.source == source {
			forkWalkHold.steps++
			forkWalkHold.peerTip = max(forkWalkHold.peerTip, peerTip)
		}
		return charge, true
	}
	if until, ok := forkWalkHold.cooldown[source]; ok && now.Before(until) {
		return charge, false
	}
	left := forkWalkWindowBudget - forkWalkHeldInWindowLocked(now)
	if left <= 0 {
		return charge, false
	}
	grant := min(forkWalkHoldMax, left)
	forkWalkHold.active = true
	forkWalkHold.source = source
	forkWalkHold.peerTip = peerTip
	forkWalkHold.start = now
	forkWalkHold.until = now.Add(grant)
	forkWalkHold.steps = 1
	logger.GetLogger().Printf("fork walk toward a branch reaching %d: no own blocks or nonces while its fork point is located (at most %v)",
		peerTip, grant)
	return charge, true
}

// forkWalkHeldInWindowLocked is the time held within the window ending at
// now, by ended holds; it drops those that left the window.
func forkWalkHeldInWindowLocked(now time.Time) time.Duration {
	from := now.Add(-forkWalkWindow)
	kept := forkWalkHold.past[:0]
	var held time.Duration
	for _, sp := range forkWalkHold.past {
		if !sp.to.After(from) {
			continue
		}
		kept = append(kept, sp)
		if sp.from.Before(from) {
			held += sp.to.Sub(from)
		} else {
			held += sp.to.Sub(sp.from)
		}
	}
	forkWalkHold.past = kept
	return held
}

// ClearForkWalkHold ends source's hold at now: its walk gave up - the branch
// was not stronger, failed verification, lies too deep - after the source
// answered. A hold of another source stays. The source gets its cooldown and
// keeps its trust.
func ClearForkWalkHold(source [4]byte, now time.Time) {
	source = forkWalkSource(source)
	forkWalkHold.Lock()
	defer forkWalkHold.Unlock()
	if !forkWalkHold.active || forkWalkHold.source != source {
		return
	}
	forkWalkHold.steps++ // it answered
	endForkWalkHoldLocked(now, false)
}

// forkWalkTakenOver ends whatever hold runs because a fork rewind's own hold
// starts: the walk did its work, so its source gets no cooldown.
func forkWalkTakenOver(now time.Time) {
	forkWalkHold.Lock()
	defer forkWalkHold.Unlock()
	if forkWalkHold.active {
		endForkWalkHoldLocked(now, true)
	}
}

// endForkWalkHoldLocked ends the running hold at end (never past its bound),
// books its time in the window and, unless a rewind took over, starts its
// source's cooldown. It returns the source to charge: one whose first request
// was still unanswered when its time ran out.
func endForkWalkHoldLocked(end time.Time, rewound bool) (charge *[4]byte) {
	timedOut := !end.Before(forkWalkHold.until)
	if end.After(forkWalkHold.until) {
		end = forkWalkHold.until
	}
	if end.After(forkWalkHold.start) {
		forkWalkHold.past = append(forkWalkHold.past, forkWalkSpan{forkWalkHold.start, end})
	}
	forkWalkHold.active = false
	if rewound {
		return nil
	}
	if forkWalkHold.cooldown == nil {
		forkWalkHold.cooldown = map[[4]byte]time.Time{}
	}
	if len(forkWalkHold.cooldown) >= maxForkWalkSources {
		var soonest [4]byte
		first := true
		for ip, until := range forkWalkHold.cooldown {
			if !until.After(end) {
				delete(forkWalkHold.cooldown, ip)
				continue
			}
			if first || until.Before(forkWalkHold.cooldown[soonest]) {
				soonest, first = ip, false
			}
		}
		if len(forkWalkHold.cooldown) >= maxForkWalkSources && !first {
			delete(forkWalkHold.cooldown, soonest)
		}
	}
	forkWalkHold.cooldown[forkWalkHold.source] = end.Add(forkWalkSourceCooldown)
	if timedOut && forkWalkHold.steps <= 1 {
		src := forkWalkHold.source
		return &src
	}
	return nil
}

// forkWalkHeld reports whether a fork walk holds own production at now.
func forkWalkHeld(now time.Time) bool {
	forkWalkHold.Lock()
	if !forkWalkHold.active {
		forkWalkHold.Unlock()
		return false
	}
	var charge *[4]byte
	held := true
	switch {
	case common.GetHeight() >= forkWalkHold.peerTip:
		// We reached what the walk saw: the source answered or was right.
		forkWalkHold.steps++
		endForkWalkHoldLocked(now, false)
		held = false
	case now.After(forkWalkHold.until):
		charge = endForkWalkHoldLocked(forkWalkHold.until, false)
		held = false
	}
	forkWalkHold.Unlock()
	if charge != nil {
		forkWalkPenalize(*charge)
	}
	return held
}

// resetForkWalkHoldForTest forgets every hold, cooldown and booked span.
func resetForkWalkHoldForTest() {
	forkWalkHold.Lock()
	defer forkWalkHold.Unlock()
	forkWalkHold.active = false
	forkWalkHold.past = nil
	forkWalkHold.cooldown = nil
}
