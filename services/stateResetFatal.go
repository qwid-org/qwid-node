package services

import (
	"fmt"

	"github.com/qwid-org/qwid-node/blocks"
)

// StateResetFatal stops the node when the reset to the parent was refused
// after a failed block application that had already changed the state
// (blocks.StateChanged; AUD5-3A-4, design section 2, X-4): the state in
// memory is half applied and nothing could bring it back. It persists
// nothing first - start-up falls back to the last persist point - and
// stops as blocks.EVMStateFatal does (tests replace that hook).
//
// Never for a refused reset after a failure that changed nothing, nor for
// a refused fork rewind: the state is intact there and the caller goes on.
func StateResetFatal(height int64, reason string) {
	blocks.EVMStateFatal(fmt.Sprintf("FATAL: the state could not be reset to height %d after a failed block: %s", height, reason) + blocks.EVMStateFatalStep)
}

// ResetAfterFailedBlockLocked resets to parent after a failed block
// application whose error is applyErr (the live path, the sync batch, the
// kept-suffix re-application). A refused reset stops the node when applyErr
// may have changed the state (StateResetFatal); otherwise the state is the
// parent's and the refusal is only reported (the rewind logged it). The
// caller holds common.BlockMutex. It reports whether the reset was done.
func ResetAfterFailedBlockLocked(parent int64, applyErr error) bool {
	if ResetAccountsAndBlocksSyncLocked(parent) {
		return true
	}
	if blocks.StateChanged(applyErr) {
		StateResetFatal(parent, applyErr.Error())
	}
	return false
}
