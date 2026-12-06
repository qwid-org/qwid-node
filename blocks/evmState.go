package blocks

import (
	"errors"

	"github.com/qwid-org/qwid-node/core/stateDB"
)

// ErrLocalStorage marks a failure of this node's own storage while applying,
// checking or admitting something: a read of the EVM state that failed. It
// is never a verdict about the block, the transaction or the peer (stage 2D
// ruling 1): block application aborts and the state goes back to the parent,
// but the block is not treated as invalid, no transaction of it is
// ban-counted or blocked, the peer is not penalised, pool admission refuses
// without charging the source and the producer filter holds the transaction
// back. Test with errors.Is.
var ErrLocalStorage = errors.New("local storage fault")

// storageErrorOf reports whether a recovered panic value is a failed state
// read (stateDB.StorageError).
func storageErrorOf(r any) (stateDB.StorageError, bool) {
	switch v := r.(type) {
	case stateDB.StorageError:
		return v, true
	case *stateDB.StorageError:
		if v != nil {
			return *v, true
		}
	}
	return stateDB.StorageError{}, false
}
