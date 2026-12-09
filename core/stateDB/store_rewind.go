package stateDB

// Rewind from the undo journal (design sec. 6; stage 3F sec. 1.4, 11.4:
// both key spaces). CanRewind reads only; PrepareRewind writes the
// journal's old values, EVM and native, into the overlays (per key the
// OLDEST undone record wins), recomputes the touched tree nodes through the
// same tree code a block uses and checks both roots against the ones the
// journal names for the target - memory only; CommitRewind writes the
// result in one batch. A failure before CommitRewind's write leaves the
// database at E; what to do after a failed or mismatched rewind is the
// caller's decision (in the node: fatal).

import (
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/common"
)

// ErrRewindRefused is wrapped by every refusal of a rewind target: above E,
// below 0 or F, not a persist point, or a journal chain that is broken,
// missing or undecodable. Nothing was touched.
var ErrRewindRefused = errors.New("evm store: rewind refused")

// ErrJournalStructure is wrapped, together with ErrRewindRefused, when a
// RewindTargets walk meets a damaged record between E and F (missing,
// undecodable, not canonical, naming a later height): the chain the store
// keeps whole is broken - a corruption for the offline checker, not a target
// that merely is not a persist point.
var ErrJournalStructure = errors.New("evm store: the undo journal is damaged")

// RewindRootMismatchError: the state recomputed from the journal does not
// hash to the root the journal names for the target. Native says which
// root: the native tree's, or (false) the EVM contract tree's.
type RewindRootMismatchError struct {
	Target, Height int64 // the target and E
	Want, Got      common.Hash
	Native         bool
}

func (e *RewindRootMismatchError) Error() string {
	if e.Native {
		return fmt.Sprintf("native store: rewind from %d to %d: recomputed native root %x, the journal names %x", e.Height, e.Target, e.Got[:], e.Want[:])
	}
	return fmt.Sprintf("evm store: rewind from %d to %d: recomputed root %x, the journal names %x", e.Height, e.Target, e.Got[:], e.Want[:])
}

// undoneRecord is one persist point a rewind undoes: its height and the
// number of its journal chunks (to delete).
type undoneRecord struct {
	height int64
	chunks int
}

// rewindPlan is a prepared rewind: what CommitRewind needs and nothing more
// (the old values are already in the overlay).
type rewindPlan struct {
	target     int64
	root       common.Hash
	nativeRoot common.Hash
	undone     []undoneRecord
	created    []common.Hash // EC keys the undone records created, distinct
}

// checkTarget refuses a target outside [max(F, 0), E].
func (s *Store) checkTarget(target int64) error {
	switch {
	case target > s.meta.height:
		return fmt.Errorf("%w: target %d is above the stored height %d", ErrRewindRefused, target, s.meta.height)
	case target < 0:
		return fmt.Errorf("%w: target %d is below genesis", ErrRewindRefused, target)
	case target < s.meta.floor:
		return fmt.Errorf("%w: target %d is below the journal floor %d", ErrRewindRefused, target, s.meta.floor)
	}
	return nil
}

// walkChain reads and decodes the journal records from E down to the one
// whose previous height is target, newest first, handing each to visit and
// keeping none. Reads only. It returns the roots the last record names for
// target (EM's when target == E): evmRoot and nativeRoot.
func (s *Store) walkChain(target int64, visit func(h int64, chunks int, j *journalRecord) error) (common.Hash, common.Hash, error) {
	if err := s.checkTarget(target); err != nil {
		return common.Hash{}, common.Hash{}, err
	}
	root, nativeRoot := s.meta.root, s.meta.nativeRoot
	for h := s.meta.height; h != target; {
		j, chunks, err := s.readJournal(h)
		if err != nil {
			return common.Hash{}, common.Hash{}, err
		}
		if j.prevHeight >= h {
			return common.Hash{}, common.Hash{}, fmt.Errorf("%w: the journal record of %d names a later height %d", ErrRewindRefused, h, j.prevHeight)
		}
		if j.prevHeight < target {
			return common.Hash{}, common.Hash{}, fmt.Errorf("%w: %d is not a persist point (the record of %d names %d)", ErrRewindRefused, target, h, j.prevHeight)
		}
		if visit != nil {
			if err := visit(h, chunks, &j); err != nil {
				return common.Hash{}, common.Hash{}, err
			}
		}
		root, nativeRoot = j.prevRoot, j.prevNativeRoot
		h = j.prevHeight
	}
	return root, nativeRoot, nil
}

// CanRewind reports whether the stored state can be rewound to target:
// refusals wrap ErrRewindRefused; a backend failure is returned as it is.
// It reads only and does not touch the overlay. It decodes every record
// of the chain in full (one at a time, none kept): a record that does not
// decode must be refused before anything is touched, and its header alone
// cannot tell.
func (s *Store) CanRewind(target int64) error {
	if s.broken != nil {
		return s.broken
	}
	_, _, err := s.walkChain(target, nil)
	return err
}

// RewindTargets is one walk of the journal chain from E downwards, extended
// on demand, that decides many candidate rewind targets: Check(h) answers
// what CanRewind(h) and RootAt(h) answer, but every record is read and
// decoded once for all candidates (the rewind-target search and the
// start-up walk try up to MaxStartupRewind heights; a walk per candidate
// was quadratic). It keeps the persist points reached and their roots, not
// the records. It is valid for the E it was taken at: after a persist or a
// rewind it refuses. The caller serialises it with the store's other calls.
type RewindTargets struct {
	s        *Store
	revision uint64
	e        int64
	reached  int64                 // the lowest persist point the walk has verified
	roots    map[int64]targetRoots // persist points reached -> their roots
	stop     error                 // why the walk cannot go below reached (nil: not tried)
}

// targetRoots are the roots of a persist point.
type targetRoots struct{ evm, native common.Hash }

// RewindTargets starts a walk at E (nothing is read yet).
func (s *Store) RewindTargets() (*RewindTargets, error) {
	if s.broken != nil {
		return nil, s.broken
	}
	return &RewindTargets{s: s, revision: s.revision, e: s.meta.height, reached: s.meta.height,
		roots: map[int64]targetRoots{s.meta.height: {s.meta.root, s.meta.nativeRoot}}}, nil
}

// Check reports whether the store can be rewound to target - the same
// refusals as CanRewind, wrapping ErrRewindRefused, a backend failure as it
// is - and the roots at target: evmRoot and nativeRoot. It reads the
// records between the lowest point reached so far and target, each once,
// decoding each in full (native section included).
func (w *RewindTargets) Check(target int64) (evmRoot, nativeRoot common.Hash, err error) {
	s := w.s
	if s.broken != nil {
		return common.Hash{}, common.Hash{}, s.broken
	}
	if s.revision != w.revision || s.rewind != nil {
		return common.Hash{}, common.Hash{}, fmt.Errorf("evm store: the rewind-target walk was taken at E = %d, the store has moved", w.e)
	}
	if err := s.checkTarget(target); err != nil {
		return common.Hash{}, common.Hash{}, err
	}
	for w.reached > target && w.stop == nil {
		h := w.reached
		j, _, err := s.readJournal(h)
		if err != nil && !errors.Is(err, ErrRewindRefused) {
			// A backend failure may be transient: read once more, and if
			// that fails too return it without remembering it - it says
			// nothing about the journal.
			if j, _, err = s.readJournal(h); err != nil && !errors.Is(err, ErrRewindRefused) {
				return common.Hash{}, common.Hash{}, fmt.Errorf("evm store: reading the journal record of %d (retried once): %w", h, err)
			}
		}
		if err != nil {
			w.stop = fmt.Errorf("%w: %w", ErrJournalStructure, err)
			break
		}
		if j.prevHeight >= h {
			w.stop = fmt.Errorf("%w: %w: the journal record of %d names a later height %d", ErrJournalStructure, ErrRewindRefused, h, j.prevHeight)
			break
		}
		w.roots[j.prevHeight] = targetRoots{j.prevRoot, j.prevNativeRoot}
		w.reached = j.prevHeight
	}
	if r, ok := w.roots[target]; ok {
		return r.evm, r.native, nil
	}
	if w.reached < target {
		return common.Hash{}, common.Hash{}, fmt.Errorf("%w: %d is not a persist point", ErrRewindRefused, target)
	}
	return common.Hash{}, common.Hash{}, w.stop
}

// RootAt is the pair (evmRoot, nativeRoot) at height: EM's when height ==
// E, else the roots the journal record directly above height names. An
// error when the chain of records from E does not reach height exactly, or
// height lies outside [max(F, 0), E]. It reads record headers only on the
// way down, and the record directly above height in full (its native root
// follows the 2D body).
func (s *Store) RootAt(height int64) (evmRoot, nativeRoot common.Hash, err error) {
	if s.broken != nil {
		return common.Hash{}, common.Hash{}, s.broken
	}
	if height == s.meta.height {
		return s.meta.root, s.meta.nativeRoot, nil
	}
	if err := s.checkTarget(height); err != nil {
		return common.Hash{}, common.Hash{}, err
	}
	for h := s.meta.height; ; {
		prev, _, err := s.readJournalHeader(h)
		if err != nil {
			return common.Hash{}, common.Hash{}, err
		}
		if prev >= h || prev < height {
			return common.Hash{}, common.Hash{}, fmt.Errorf("%w: %d is not a persist point below %d (the record of %d names %d)", ErrRewindRefused, height, s.meta.height, h, prev)
		}
		if prev == height {
			j, _, err := s.readJournal(h)
			if err != nil {
				return common.Hash{}, common.Hash{}, err
			}
			if j.prevHeight != height {
				return common.Hash{}, common.Hash{}, fmt.Errorf("%w: the record of %d changed while it was read", ErrRewindRefused, h)
			}
			return j.prevRoot, j.prevNativeRoot, nil
		}
		h = prev
	}
}

// PrepareRewind discards the overlays, writes the old values of every
// record above target into them - EVM and native - and checks the
// recomputed roots against the roots the journal names for target. Memory
// only. It returns those roots and the heights of the undone records,
// descending. The chain is streamed: each record's old values go into the
// overlays as it is read (newest first, so the OLDEST record's value is
// written last and wins) and the record is dropped. Until CommitRewind or
// Discard the setters of both spaces refuse. On any error the overlays are
// discarded again; a root mismatch is a *RewindRootMismatchError.
func (s *Store) PrepareRewind(target int64) (evmRoot, nativeRoot common.Hash, undone []int64, err error) {
	if s.broken != nil {
		return common.Hash{}, common.Hash{}, nil, s.broken
	}
	s.clearOverlay()
	plan := &rewindPlan{target: target}
	seen := map[common.Hash]bool{}
	want, wantNative, err := s.walkChain(target, func(h int64, chunks int, j *journalRecord) error {
		for _, e := range j.slots {
			if err := s.SetSlot(e.addr, e.key, e.old); err != nil {
				return err
			}
		}
		for _, e := range j.records {
			en, err := s.mutable(e.addr)
			if err != nil {
				return err
			}
			en.cur = e.old
		}
		if err := s.native.restore(j.native); err != nil {
			return err
		}
		for _, c := range j.created {
			if !seen[c] {
				seen[c] = true
				plan.created = append(plan.created, c)
			}
		}
		plan.undone = append(plan.undone, undoneRecord{height: h, chunks: chunks})
		undone = append(undone, h)
		return nil
	})
	fail := func(err error) (common.Hash, common.Hash, []int64, error) {
		s.clearOverlay()
		return common.Hash{}, common.Hash{}, nil, err
	}
	if err != nil {
		return fail(err)
	}
	root, err := s.EVMRoot()
	if err != nil {
		return fail(err)
	}
	if root != want {
		return fail(&RewindRootMismatchError{Target: target, Height: s.meta.height, Want: want, Got: root})
	}
	nroot, err := s.NativeRoot()
	if err != nil {
		return fail(err)
	}
	if nroot != wantNative {
		return fail(&RewindRootMismatchError{Target: target, Height: s.meta.height, Want: wantNative, Got: nroot, Native: true})
	}
	plan.root, plan.nativeRoot = root, nroot
	s.rewind = plan
	s.native.setRewindPending()
	return root, nroot, undone, nil
}

// CommitRewind writes the prepared rewind to target in ONE
// Write(RewindBatchTag): the changed ES/ER/ET/EN/EA keys, the changed NV
// keys and NT nodes, the deletion of the EC keys the undone records created
// and of the undone EU records, EM with E = target and both roots, and
// extraDeletes (the caller's SC markers). No journal record is written. On
// success the EVM overlay is cleared and the native one folded into its
// read cache (the generation moves). An error before the
// Write changes nothing (the prepared rewind stays); an error from the Write
// breaks the store (ErrStoreBroken until a new OpenStore).
func (s *Store) CommitRewind(target int64, extraDeletes [][]byte) error {
	if s.broken != nil {
		return s.broken
	}
	p := s.rewind
	if p == nil || p.target != target {
		return fmt.Errorf("evm store: no rewind to %d prepared", target)
	}
	d := s.collectChanges()
	nd, err := s.native.collectChanges()
	if err != nil {
		return fmt.Errorf("rewind to %d: %w", target, err)
	}
	if nd.root.RootHash() != p.nativeRoot {
		return fmt.Errorf("native store: rewind to %d: the native tree moved since the rewind was prepared (a second writer)", target)
	}
	d.puts = append(d.puts, nd.puts...)
	d.deletes = append(d.deletes, nd.deletes...)
	removed := map[common.Hash]bool{}
	for _, h := range p.created {
		removed[h] = true
		d.deletes = append(d.deletes, codeKey(h))
	}
	for _, u := range p.undone {
		for i := 0; i < u.chunks; i++ {
			d.deletes = append(d.deletes, journalKey(u.height, uint32(i)))
		}
	}
	// The codes the rewound records name must stay: they were stored at
	// target, so no undone record created them.
	for _, h := range d.newCodes {
		key := codeKey(h)
		_, found, err := s.b.GetOptional(key)
		if err != nil {
			return fmt.Errorf("evm store: rewind to %d: reading %x: %w", target, key, err)
		}
		if !found || removed[h] {
			return fmt.Errorf("evm store: rewind to %d: code key %x named by a rewound record is missing or created above the target", target, key)
		}
	}
	meta := storeMeta{height: target, floor: s.meta.floor, root: p.root, contract: s.contract,
		nativeRoot: p.nativeRoot, native: nd.root}
	d.puts = append(d.puts, KV{Key: metaKey(), Value: encodeMeta(meta)})
	d.deletes = append(d.deletes, extraDeletes...)
	if err := s.b.Write(RewindBatchTag, d.puts, d.deletes); err != nil {
		return s.breakWith(fmt.Errorf("rewind to %d: %w", target, err))
	}
	s.meta = meta
	s.revision++
	tokenListGeneration.Add(1)
	s.clearEVMOverlay()
	if err := s.native.fold(nd); err != nil {
		return s.breakWith(fmt.Errorf("rewind to %d: %w", target, err))
	}
	return nil
}
