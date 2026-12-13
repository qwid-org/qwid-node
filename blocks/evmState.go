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
	"github.com/qwid-org/qwid-node/transactionsPool"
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

// ErrStateCommitMismatch means the stored marker conflicts with the journal
// roots or with the block stored at its height.
var ErrStateCommitMismatch = errors.New("state commit marker disagrees with durable roots")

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
const StateFatalStep = " - restart the node; if the same stop repeats, stop it and run `go run ./cmd/checkState`: " +
	"exit 2 (corruption) means delete the blockchain database (never the wallets) and resync"

// PersistState atomically commits both trees, the historical view inputs and
// the final SC marker: the state root and the hash of the block stored at
// height, which the caller stores first.
func PersistState(height int64) error {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	// HOSTSUPPLY-08: SC+height names the block it is the state after; every
	// writer (live, sync batch end, kept suffix, genesis) stores it first.
	block, found, err := indexedBlockHash(height)
	if err != nil {
		return fmt.Errorf("block index at %d: %w", height, err)
	}
	if !found {
		return fmt.Errorf("no block is stored at %d: a persist point follows the storage of its block", height)
	}
	if len(block) != common.HashLength {
		return fmt.Errorf("block index at %d holds %d bytes", height, len(block))
	}
	root, err := computeStateRootLocked()
	if err != nil {
		return fmt.Errorf("state root of %d: %w", height, err)
	}
	commit := stateDB.KV{Key: stateCommitKey(height), Value: append(root.GetBytes(), block...)}
	k, v := account.ViewInputsPut(height)
	deletes, err := account.ViewInputsPrune(height, 64)
	if err != nil {
		return fmt.Errorf("pruning native views at %d: %w", height, err)
	}
	return State.Persist(height, []stateDB.KV{{Key: k, Value: v}, commit}, deletes)
}

// PersistStateOrDie stops the node if the state batch fails.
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
	if _, err := transactionsPool.PrunePendingPoolJournal(floor); err != nil {
		logger.GetLogger().Printf("WARNING: pruning the pending-pool journal up to height %d failed (retried at the next persist point): %v", floor, err)
	}
}

// CanRewindState reports whether a rewind to target can be done; it
// touches nothing and runs before the native loads. It refuses (store:
// target above E or below the journal floor, a journal chain that does not
// reach target, a record that does not decode) and when SC+target does not
// exist. To decide many heights use StateRewindTargets: one walk for all.
func CanRewindState(target int64) error {
	w, err := NewStateRewindTargets()
	if err != nil {
		return err
	}
	return w.Check(target)
}

// stateCommit is the SC value: the state root after a block, then that
// block's hash (HOSTSUPPLY-08).
type stateCommit struct{ root, block common.Hash }

func readStateCommit(target int64) (stateCommit, error) {
	if database.MainDB == nil {
		return stateCommit{}, fmt.Errorf("rewind to %d: no database", target)
	}
	if f := stateCommitReadFault.Load(); f != nil {
		if err := (*f)(target); err != nil {
			return stateCommit{}, fmt.Errorf("rewind to %d: reading its state commit marker: %w", target, err)
		}
	}
	v, found, err := database.MainDB.GetOptional(stateCommitKey(target))
	if err != nil {
		return stateCommit{}, fmt.Errorf("rewind to %d: reading its state commit marker: %w", target, err)
	}
	if !found {
		return stateCommit{}, fmt.Errorf("%w: height %d has no state commit marker", stateDB.ErrRewindRefused, target)
	}
	switch len(v) {
	case 2 * common.HashLength:
		return stateCommit{root: common.GetHashFromBytes(v[:common.HashLength]), block: common.GetHashFromBytes(v[common.HashLength:])}, nil
	case common.HashLength:
		return stateCommit{}, fmt.Errorf("%w at height %d: the marker names no block (written by an older node): "+
			"this database cannot be used - delete the blockchain database (not the wallets) and resync", ErrStateCommitMismatch, target)
	}
	return stateCommit{}, fmt.Errorf("%w at height %d: marker has %d bytes", ErrStateCommitMismatch, target, len(v))
}

// indexedBlockHash reads the block index at height (BH+height); found is
// false when no block is indexed there.
func indexedBlockHash(height int64) ([]byte, bool, error) {
	if database.MainDB == nil {
		return nil, false, errors.New("no database")
	}
	return database.MainDB.GetOptional(append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(height)...))
}

// checkCommittedBlock requires the block indexed at height to be the one
// its marker names: a block index changed apart from the state (a hand
// repair, a block store copied from another database) is a contradiction,
// a height with no block is no rewind target.
func checkCommittedBlock(height int64, block common.Hash) error {
	got, found, err := indexedBlockHash(height)
	switch {
	case err != nil:
		return fmt.Errorf("%w: reading the hash of block %d: %v", ErrLocalStorage, height, err)
	case !found:
		return fmt.Errorf("%w: height %d has no block stored", stateDB.ErrRewindRefused, height)
	case !bytes.Equal(got, block[:]):
		return fmt.Errorf("%w at height %d: its marker names block %x, the block index holds %x", ErrStateCommitMismatch, height, block[:], got)
	}
	return nil
}

// StateRewindTargets decides many candidate rewind targets with ONE walk of
// the EVM undo journal (stage 2D, Task 7: the rewind-target search and the
// start-up walk tried a walk per candidate, quadratic in the depth). It is
// taken at the store's current E and refuses once the store has moved; the
// caller holds common.BlockMutex across its use, so no block persists
// meanwhile.
type StateRewindTargets struct {
	w     *stateDB.RewindTargets
	owner *stateDB.NativeSpace
}

// NewStateRewindTargets starts a walk at the store's E.
func NewStateRewindTargets() (*StateRewindTargets, error) {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	w, err := State.RewindTargets()
	if err != nil {
		return nil, err
	}
	return &StateRewindTargets{w: w, owner: State.Native()}, nil
}

// Check verifies the journal roots against the commit marker without changing state.
func (t *StateRewindTargets) Check(target int64) error {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	_, err := t.checkedRoot(target)
	return err
}

func (t *StateRewindTargets) checkedRoot(target int64) (common.Hash, error) {
	if t.owner != State.Native() {
		return common.Hash{}, fmt.Errorf("%w: state store was reopened", stateDB.ErrRewindRefused)
	}
	evm, native, err := t.w.Check(target)
	if err != nil {
		return common.Hash{}, err
	}
	want, err := readStateCommit(target)
	if err != nil {
		return common.Hash{}, err
	}
	if root := StateRootOf(native, evm); want.root != root {
		return common.Hash{}, fmt.Errorf("%w at height %d: SC %x, computed %x", ErrStateCommitMismatch, target, want.root, root)
	}
	if err := checkCommittedBlock(target, want.block); err != nil {
		return common.Hash{}, err
	}
	return want.root, nil
}

// RewindState restores both roots, verifies SC and reloads the mirrors. The caller holds BlockMutex.
func RewindState(target int64) error {
	StateMutex.Lock()
	w, err := State.RewindTargets()
	if err != nil {
		from := State.Height()
		StateMutex.Unlock()
		return &StateRewindError{From: from, Target: target, err: err}
	}
	t := StateRewindTargets{w: w, owner: State.Native()}
	defer StateMutex.Unlock()
	return t.rewindLocked(target)
}

// Rewind reuses the journal walk that selected the target and checks its current marker.
func (t *StateRewindTargets) Rewind(target int64) error {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	return t.rewindLocked(target)
}

func (t *StateRewindTargets) rewindLocked(target int64) error {
	e := State.Height()
	fail := func(err error) error { return &StateRewindError{From: e, Target: target, err: err} }
	want, err := t.checkedRoot(target)
	if err != nil {
		return fail(err)
	}
	defer account.BeginStateRestore()()
	// A failed live block or an unfinished sync batch can leave dirty changes
	// above E. The durable parent already holds both trees and its SC marker.
	if target == e {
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
	if root != want {
		_ = State.Discard()
		return fail(fmt.Errorf("%w at height %d: SC %x, reconstructed %x", ErrStateCommitMismatch, target, want, root))
	}
	deletes := make([][]byte, 0, len(undone))
	for _, h := range undone {
		deletes = append(deletes, stateCommitKey(h))
		deletes = append(deletes, account.ViewInputsKey(h))
	}
	if err := State.CommitRewind(target, deletes); err != nil {
		return fail(fmt.Errorf("rewind from %d to %d (evmRoot %x): %w", e, target, evmRoot.GetBytes(), err))
	}
	if err := GuardLocalFault(account.ReloadMirrors); err != nil {
		return fail(err)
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
