package blocks

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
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

// EVMStateFatal stops the node on a failure of the EVM state that leaves the
// node unable to continue consistently (design R1/R5): a failed persist, a
// rewind that fails after the native state was loaded, no database for the
// EVM state. Tests replace it.
var EVMStateFatal = func(msg string) { logger.GetLogger().Fatal(msg) }

// PersistEVMState makes height a persist point (design sec. 5): holding
// StateMutex exclusively it computes the state root of height and writes the
// EVM store's batch with SC+height in it. It is the LAST write of a persist
// point, after the accounts, staking and DEX snapshots of height. Height must
// lie above the store's E.
func PersistEVMState(height int64) error {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	root, err := computeStateRootLocked(height)
	if err != nil {
		return fmt.Errorf("state root of %d: %w", height, err)
	}
	return State.Persist(height, []stateDB.KV{{Key: stateCommitKey(height), Value: root.GetBytes()}})
}

// PersistEVMStateOrDie is PersistEVMState whose failure stops the node: the
// native snapshots of height are already written, and nothing of a later
// height may be written ahead of the EVM state (R5). On restart the height
// has no SC and start-up falls back to the store's E.
func PersistEVMStateOrDie(height int64) {
	if err := PersistEVMState(height); err != nil {
		EVMStateFatal(fmt.Sprintf("FATAL: persisting the EVM state at height %d failed: %v", height, err))
	}
}

// CanRewindEVMState reports whether a rewind to target can be done; it
// touches nothing and runs before the native loads. It refuses (store:
// target above E or below the journal floor, a journal chain that does not
// reach target, a record that does not decode) and when SC+target does not
// exist.
func CanRewindEVMState(target int64) error {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	if err := State.CanRewind(target); err != nil {
		return err
	}
	if database.MainDB == nil {
		return fmt.Errorf("rewind to %d: no database", target)
	}
	v, found, err := database.MainDB.GetOptional(stateCommitKey(target))
	if err != nil {
		return fmt.Errorf("rewind to %d: reading its state commit marker: %w", target, err)
	}
	if !found || len(v) != common.HashLength {
		return fmt.Errorf("%w: height %d has no state commit marker", stateDB.ErrRewindRefused, target)
	}
	return nil
}

// RewindEVMState rewinds the EVM state to target (design sec. 6, B). The
// caller has loaded the native state of target. No transaction journal is
// replayed: the overlay is discarded and rebuilt from the undo records, the
// recomputed state root over the loaded native state must equal SC+target,
// and one batch writes the rewind, deleting the SC markers of the undone
// heights. Every error leaves the database at the old E; the caller treats
// it as fatal (R1).
func RewindEVMState(target int64) error {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	e := State.Height()
	evmRoot, undone, err := State.PrepareRewind(target)
	if err != nil {
		return fmt.Errorf("rewind of the EVM state from %d to %d: %w", e, target, err)
	}
	root, err := computeStateRootLocked(target)
	if err != nil {
		_ = State.Discard()
		return fmt.Errorf("rewind from %d to %d: %w", e, target, err)
	}
	want, err := database.MainDB.Get(stateCommitKey(target))
	if err != nil || !bytes.Equal(want, root.GetBytes()) {
		_ = State.Discard()
		return fmt.Errorf("rewind from %d to %d: state root %x (evmRoot %x) does not match SC %x (%v)",
			e, target, root.GetBytes(), evmRoot.GetBytes(), want, err)
	}
	deletes := make([][]byte, 0, len(undone))
	for _, h := range undone {
		deletes = append(deletes, stateCommitKey(h))
	}
	if err := State.CommitRewind(target, deletes); err != nil {
		return fmt.Errorf("rewind from %d to %d (evmRoot %x): %w", e, target, evmRoot.GetBytes(), err)
	}
	return nil
}

// EVMRootAt is the evmRoot the store holds for the persist point height.
func EVMRootAt(height int64) (common.Hash, error) {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	return State.RootAt(height)
}
