package transactionsDefinition

import (
	"errors"

	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/pubkeys"
)

// RaiseRegistryFault turns a failed read of the key registry
// (pubkeys.ErrRegistryRead) into the stateDB.StorageError panic, the local
// fault of this node's storage (AUD5-3A-2, design section 1): verification
// and the registry reads that feed block application never answer on a
// read that failed, so their results keep meaning "the signature or rule
// holds". Every entry point runs under blocks.GuardLocalFault, or under the
// recover of block application, and handles the fault without judging the
// block, the transaction or the peer. Any other error - "not found"
// included - returns, and the caller decides as before.
func RaiseRegistryFault(err error) {
	if errors.Is(err, pubkeys.ErrRegistryRead) {
		panic(stateDB.StorageError{Err: err})
	}
}
