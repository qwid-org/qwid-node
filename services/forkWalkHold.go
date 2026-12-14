package services

import (
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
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
// nonce. The hold is memory only and bounded in every branch: it ends when
// our height reaches the branch tip the walk saw, when forkWalkHoldStep
// passes without a further step, at forkWalkHoldCap after the walk began, and
// when the walk gives up (ClearForkWalkHold). After a walk that reached its
// cap no new walk holds production for forkWalkHoldCooldown, so a peer
// serving evidence it never completes cannot keep us from producing - it
// costs us at most half of the time, and only with headers of eligible
// producers winning the lottery above our height (linkedHeader).
//
// A fork rewind's own hold (productionHold.go) takes over once the walk
// finds the fork point.

const (
	// forkWalkHoldStep is how long one step of the walk may take: the
	// answer to a fork header request plus its queueing.
	forkWalkHoldStep = 3 * time.Minute
	// forkWalkHoldCap bounds a walk from its first step: enough for the
	// steps down to common.MaxForkRewindDepth on a slow link.
	forkWalkHoldCap = 10 * time.Minute
	// forkWalkHoldCooldown follows a walk that reached its cap.
	forkWalkHoldCooldown = forkWalkHoldCap
)

var forkWalkHold struct {
	sync.Mutex
	active      bool
	peerTip     int64     // the highest branch tip the walk was shown
	until       time.Time // last step + forkWalkHoldStep
	capAt       time.Time // first step + forkWalkHoldCap
	cooldownEnd time.Time // no new hold before this
}

// HoldProductionForForkWalk records a step of a fork walk toward a branch
// that reaches peerTip, above our height: the first step starts the hold,
// later ones renew it (never past its cap). It reports whether production
// is held.
func HoldProductionForForkWalk(peerTip int64, now time.Time) bool {
	forkWalkHold.Lock()
	defer forkWalkHold.Unlock()
	if peerTip <= common.GetHeight() {
		return false
	}
	if forkWalkHold.active && (now.After(forkWalkHold.until) || now.After(forkWalkHold.capAt)) {
		endForkWalkHoldLocked(now)
	}
	if !forkWalkHold.active {
		if now.Before(forkWalkHold.cooldownEnd) {
			return false
		}
		forkWalkHold.active = true
		forkWalkHold.peerTip = peerTip
		forkWalkHold.capAt = now.Add(forkWalkHoldCap)
		logger.GetLogger().Printf("fork walk toward a branch reaching %d: no own blocks or nonces while its fork point is located (at most %v, %v per step)",
			peerTip, forkWalkHoldCap, forkWalkHoldStep)
	}
	forkWalkHold.peerTip = max(forkWalkHold.peerTip, peerTip)
	forkWalkHold.until = now.Add(forkWalkHoldStep)
	if forkWalkHold.until.After(forkWalkHold.capAt) {
		forkWalkHold.until = forkWalkHold.capAt
	}
	return true
}

// ClearForkWalkHold ends the hold: the walk gave up (the branch was not
// stronger, failed verification, or the fork lies too deep) or a fork
// rewind took over.
func ClearForkWalkHold() {
	forkWalkHold.Lock()
	defer forkWalkHold.Unlock()
	forkWalkHold.active = false
}

// endForkWalkHoldLocked ends a hold whose time ran out; one that reached its
// cap starts the cooldown.
func endForkWalkHoldLocked(now time.Time) {
	if !now.Before(forkWalkHold.capAt) {
		forkWalkHold.cooldownEnd = forkWalkHold.capAt.Add(forkWalkHoldCooldown)
	}
	forkWalkHold.active = false
}

// forkWalkHeld reports whether a fork walk holds own production at now.
func forkWalkHeld(now time.Time) bool {
	forkWalkHold.Lock()
	defer forkWalkHold.Unlock()
	if !forkWalkHold.active {
		return false
	}
	if common.GetHeight() >= forkWalkHold.peerTip {
		forkWalkHold.active = false
		return false
	}
	if now.After(forkWalkHold.until) || now.After(forkWalkHold.capAt) {
		endForkWalkHoldLocked(now)
		return false
	}
	return true
}
