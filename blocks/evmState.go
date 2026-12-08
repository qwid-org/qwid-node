package blocks

import (
	"bytes"
	"errors"
	"fmt"
	"github.com/qwid-org/qwid-node/account"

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

// StateFatal stops the node on a failure of the EVM state that leaves the
// node unable to continue consistently (design R1/R5): a failed persist, a
// rewind that fails after the native state was loaded, no database for the
// EVM state. Tests replace it.
var StateFatal = func(msg string) { logger.GetLogger().Fatal(msg) }

// StateFatalStep is the operator's instruction that ends every FATAL
// text of a failed persist or rewind (CLAUDE.md, operator step (a)).
const StateFatalStep = " - restart the node; if the same stop repeats, stop it and run `go run ./cmd/checkEVMState`: " +
	"exit 2 (corruption) means delete the blockchain database (never the wallets) and resync"

// PersistState makes height a persist point (design sec. 5): holding
// StateMutex exclusively it computes the state root of height and writes the
// EVM store's batch with SC+height in it. It is the LAST write of a persist
// point, after the accounts, staking and DEX snapshots of height. Height must
// lie above the store's E.
func PersistState(height int64) error {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	root, err := computeStateRootLocked()
	if err != nil {
		return fmt.Errorf("state root of %d: %w", height, err)
	}
	commit := stateDB.KV{Key: stateCommitKey(height), Value: root.GetBytes()}
	if !account.UsesStore() {
		return State.Persist(height, []stateDB.KV{commit}, nil)
	}
	k, v := account.ViewInputsPut(height)
	deletes, err := account.ViewInputsPrune(height, 64)
	if err != nil {
		return fmt.Errorf("pruning native views at %d: %w", height, err)
	}
	return State.Persist(height, []stateDB.KV{{Key: k, Value: v}, commit}, deletes)
}

// PersistStateOrDie is PersistState whose failure stops the node: the
// native snapshots of height are already written, and nothing of a later
// height may be written ahead of the EVM state (R5). On restart the height
// has no SC and start-up falls back to the store's E.
//
// After a successful persist it prunes the key-registry journal (PJ) up to
// the EVM journal floor F, which the persist may have moved (AUD5-3B-8): no
// rewind targets a height below F, so no entry at or below it is read
// again. A pruning failure is only logged; the next persist point retries.
func PersistStateOrDie(height int64) {
	if err := PersistState(height); err != nil {
		StateFatal(fmt.Sprintf("FATAL: persisting the state at height %d failed: %v", height, err) + StateFatalStep)
		return
	}
	StateMutex.Lock()
	floor := State.JournalFloor()
	StateMutex.Unlock()
	if _, err := pruneJournalAtPersist(floor); err != nil {
		logger.GetLogger().Printf("WARNING: pruning the key-registry journal up to height %d failed (retried at the next persist point): %v", floor, err)
	}
}

// CanRewindState reports whether a rewind to target can be done; it
// touches nothing and runs before the native loads. It refuses (store:
// target above E or below the journal floor, a journal chain that does not
// reach target, a record that does not decode) and when SC+target does not
// exist. To decide many heights use StateRewindTargets: one walk for all.
func CanRewindState(target int64) error {
	if account.UsesStore() {
		w, err := NewStateRewindTargets()
		if err != nil {
			return err
		}
		_, err = w.Check(target)
		return err
	}
	StateMutex.Lock()
	defer StateMutex.Unlock()
	if err := State.CanRewind(target); err != nil {
		return err
	}
	return stateCommitExists(target)
}

// stateCommitExists refuses a target without its SC marker.
func stateCommitExists(target int64) error {
	_, err := readStateCommit(target)
	return err
}
func readStateCommit(target int64) (common.Hash, error) {
	if database.MainDB == nil {
		return common.Hash{}, fmt.Errorf("rewind to %d: no database", target)
	}
	if f := stateCommitReadFault.Load(); f != nil {
		if err := (*f)(target); err != nil {
			return common.Hash{}, fmt.Errorf("rewind to %d: reading its state commit marker: %w", target, err)
		}
	}
	v, found, err := database.MainDB.GetOptional(stateCommitKey(target))
	if err != nil {
		return common.Hash{}, fmt.Errorf("rewind to %d: reading its state commit marker: %w", target, err)
	}
	if !found || len(v) != common.HashLength {
		return common.Hash{}, fmt.Errorf("%w: height %d has no state commit marker", stateDB.ErrRewindRefused, target)
	}
	return common.GetHashFromBytes(v), nil
}

// StateRewindTargets decides many candidate rewind targets with ONE walk of
// the EVM undo journal (stage 2D, Task 7: the rewind-target search and the
// start-up walk tried a walk per candidate, quadratic in the depth). It is
// taken at the store's current E and refuses once the store has moved; the
// caller holds common.BlockMutex across its use, so no block persists
// meanwhile.
type StateRewindTargets struct{ w *stateDB.RewindTargets }

// NewStateRewindTargets starts a walk at the store's E.
func NewStateRewindTargets() (*StateRewindTargets, error) {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	w, err := State.RewindTargets()
	if err != nil {
		return nil, err
	}
	return &StateRewindTargets{w: w}, nil
}

// Check is CanRewindState(target) and EVMRootAt(target) in one: the
// refusals of both, and the evmRoot of target. Reads only.
func (t *StateRewindTargets) Check(target int64) (common.Hash, error) {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	root, native, err := t.w.Check(target)
	if err != nil {
		return common.Hash{}, err
	}
	want, err := readStateCommit(target)
	if err != nil {
		return common.Hash{}, err
	}
	if account.UsesStore() {
		root = StateRootOf(native, root)
		if want != root {
			return common.Hash{}, fmt.Errorf("%w: state root differs from SC at height %d", stateDB.ErrRewindRefused, target)
		}
	}
	return root, nil
}

// RewindState rewinds the EVM state to target (design sec. 6, B). The
// caller has loaded the native state of target. No transaction journal is
// replayed: the overlay is discarded and rebuilt from the undo records, the
// recomputed state root over the loaded native state must equal SC+target,
// and one batch writes the rewind, deleting the SC markers of the undone
// heights. Every error leaves the database at the old E; the caller treats
// it as fatal (R1).
func RewindState(target int64) error {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	e := State.Height()
	fail := func(err error) error { return &StateRewindError{From: e, Target: target, err: err} }
	// A failed live block or an unfinished sync batch can leave dirty changes
	// above E. The durable parent already holds both trees and its SC marker.
	if account.UsesStore() && target == e {
		evm, native, err := State.RootAt(e)
		if err != nil {
			return fail(err)
		}
		want, err := readStateCommit(e)
		if err != nil {
			return fail(err)
		}
		if want != StateRootOf(native, evm) {
			return fail(fmt.Errorf("persisted roots at %d do not match its commit marker", e))
		}
		if err := State.Discard(); err != nil {
			return fail(err)
		}
		if err := GuardLocalFault(account.ReloadMirrors); err != nil {
			return fail(err)
		}
		return nil
	}
	evmRoot, nativeRoot, undone, err := State.PrepareRewind(target)
	if err != nil {
		return fail(fmt.Errorf("rewind of the state from %d to %d: %w", e, target, err))
	}
	root := StateRootOf(nativeRoot, evmRoot)
	if !account.UsesStore() {
		root, err = computeStateRootLocked()
	}
	if err != nil {
		_ = State.Discard()
		return fail(fmt.Errorf("rewind from %d to %d: %w", e, target, err))
	}
	want, err := database.MainDB.Get(stateCommitKey(target))
	if err != nil || !bytes.Equal(want, root.GetBytes()) {
		_ = State.Discard()
		return fail(fmt.Errorf("rewind from %d to %d: state root %x (evmRoot %x) does not match SC %x (%v)",
			e, target, root.GetBytes(), evmRoot.GetBytes(), want, err))
	}
	deletes := make([][]byte, 0, len(undone))
	for _, h := range undone {
		deletes = append(deletes, stateCommitKey(h))
		if account.UsesStore() {
			deletes = append(deletes, account.ViewInputsKey(h))
		}
	}
	if err := State.CommitRewind(target, deletes); err != nil {
		return fail(fmt.Errorf("rewind from %d to %d (evmRoot %x): %w", e, target, evmRoot.GetBytes(), err))
	}
	if account.UsesStore() {
		if err := GuardLocalFault(account.ReloadMirrors); err != nil {
			return fail(err)
		}
	}
	return nil
}

// StateRewindError is every error of RewindState. From is the store's E
// read BEFORE the rewind, while the store was sound: after a failed
// CommitRewind the store is broken and State.Height() may name a height the
// database no longer holds (store contract 1), so a caller reporting the
// failure takes E from here.
type StateRewindError struct {
	From, Target int64
	err          error
}

func (e *StateRewindError) Error() string { return e.err.Error() }
func (e *StateRewindError) Unwrap() error { return e.err }

// EVMRootAt is the evmRoot the store holds for the persist point height.
func EVMRootAt(height int64) (common.Hash, error) {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	root, _, err := State.RootAt(height)
	return root, err
}

// StateRootAt returns the committed state root at a persist point.
func StateRootAt(h int64) (common.Hash, error) {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	evm, native, err := State.RootAt(h)
	if err != nil {
		return common.Hash{}, err
	}
	return StateRootOf(native, evm), nil
}
