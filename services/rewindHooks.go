package services

import (
	"sync"

	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/voting"
)

// Rewind hooks (AUD-M10): node-local caches in packages that import services
// (so services cannot call them) register here to forget what they recorded
// for an abandoned branch. The rewind calls them with its target height once
// the chain is back at it.
var (
	rewindHooksMu sync.Mutex
	rewindHooks   []func(height int64)
)

// RegisterRewindHook adds f to the functions every rewind calls with its
// target height.
func RegisterRewindHook(f func(height int64)) {
	rewindHooksMu.Lock()
	rewindHooks = append(rewindHooks, f)
	rewindHooksMu.Unlock()
}

// NotifyRewind calls the registered rewind hooks with the rewind target.
func NotifyRewind(height int64) {
	rewindHooksMu.Lock()
	hooks := append([]func(int64){}, rewindHooks...)
	rewindHooksMu.Unlock()
	for _, f := range hooks {
		f(height)
	}
}

// nonceRecordsMu orders a rewind's drop of the abandoned heights' nonce
// records against a nonce being recorded (M10). A nonce receipt reads our tip
// without common.BlockMutex; a rewind that ran between that read and the
// save used to have dropped its records already, so the stale proof or
// attestation and its validator's replay slot stayed. Now the drop waits for
// a receipt in progress and removes what it saved.
var nonceRecordsMu sync.RWMutex

// HoldNonceRecords keeps a rewind from dropping nonce records until the
// returned function is called. The holder must not wait for
// common.BlockMutex: a rewind holds it while it waits here.
func HoldNonceRecords() (release func()) {
	nonceRecordsMu.RLock()
	return nonceRecordsMu.RUnlock
}

// DropAbandonedNonceRecords forgets what nonces recorded for the heights
// above target + 1 - oracle submissions, votes, attestations and the rewind
// hooks' records - once no nonce receipt is between reading our tip and
// saving. Records for target + 1 build on the kept tip and stay.
func DropAbandonedNonceRecords(target int64) {
	nonceRecordsMu.Lock()
	defer nonceRecordsMu.Unlock()
	oracles.DropSubmissionsAbove(target + 1)
	voting.DropVotesAbove(target + 1)
	oracles.DropAttestationsAbove(target + 1)
	NotifyRewind(target)
}
