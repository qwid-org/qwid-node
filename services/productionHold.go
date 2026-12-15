package services

import (
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// Production hold (AUD5-3A-4, design section 3, DEVNET-02).
//
// A fork rewind (RewindForFork) makes room for a branch that has not been
// applied yet. A node producing in the seconds after it would build its own
// block at the fork height - or, on a deep fork, one above the branch's
// first block - which the equal-height order then rewinds again: validators
// looped at one height. So after a fork rewind the node produces no block
// and sends no own nonce (attestations included, ruling R4) until the
// adopted branch has passed the height it must pass.
//
// The hold is memory only - a restart starts without one - and time-bounded
// in every branch: it ends when our height reaches required, when
// productionHoldGrace passes without a block of the branch applied (each
// one renews it), at productionHoldCap after the rewind whatever happens,
// and when the kept suffix is restored or dropped (clearKeptSuffix). Only a
// node that rewound holds: the winner of the equal-height order never
// rewinds, so two nodes cannot hold each other.

const (
	// productionHoldGrace is how long the hold stands without progress
	// along the adopted branch.
	productionHoldGrace = common.CatchUpGrace
	// productionHoldCap bounds a hold from its rewind, progress or not.
	productionHoldCap = 2 * time.Minute
)

var productionHold struct {
	sync.Mutex
	active     bool
	required   int64     // the height the adopted branch must reach
	until      time.Time // progress deadline, renewed by each block applied
	capAt      time.Time // rewind + productionHoldCap
	lastHeight int64     // our height at the last progress seen
}

// startProductionHold holds own production after a fork rewind until our
// height reaches required (see above); a later rewind replaces the hold.
func startProductionHold(required int64, now time.Time) {
	forkWalkTakenOver(now) // the walk found its fork point: this hold takes over
	productionHold.Lock()
	defer productionHold.Unlock()
	productionHold.active = true
	productionHold.required = required
	productionHold.until = now.Add(productionHoldGrace)
	productionHold.capAt = now.Add(productionHoldCap)
	productionHold.lastHeight = common.GetHeight()
	logger.GetLogger().Printf("fork rewind: no own blocks or nonces until height %d is reached (at most %v, %v without progress)",
		required, productionHoldCap, productionHoldGrace)
}

// clearProductionHold ends the hold (the kept suffix restored or dropped).
func clearProductionHold() {
	productionHold.Lock()
	defer productionHold.Unlock()
	productionHold.active = false
}

// ProductionHeld reports whether a fork walk in progress (forkWalkHold.go) or
// a fork rewind holds own production at now:
// no block and no own nonce. It ends the hold when its time is up or the
// required height is reached, and renews it when our height grew since the
// last look (after the rewind every block applied is the adopted branch's).
func ProductionHeld(now time.Time) bool {
	if forkWalkHeld(now) {
		return true
	}
	productionHold.Lock()
	defer productionHold.Unlock()
	if !productionHold.active {
		return false
	}
	h := common.GetHeight()
	if h >= productionHold.required || now.After(productionHold.capAt) {
		productionHold.active = false
		return false
	}
	if h > productionHold.lastHeight {
		productionHold.lastHeight = h
		productionHold.until = now.Add(productionHoldGrace)
	}
	if now.After(productionHold.until) {
		productionHold.active = false
		return false
	}
	return true
}
