package stateDB

// Rewind from the undo journal (design sec. 6). CanRewind reads only;
// PrepareRewind writes the journal's old values into the overlay (per key
// the OLDEST undone record wins), recomputes the touched tree nodes through
// the same tree code a block uses and checks the root against the one the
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

// RewindRootMismatchError: the state recomputed from the journal does not
// hash to the root the journal names for the target.
type RewindRootMismatchError struct {
	Target, Height int64 // the target and E
	Want, Got      common.Hash
}

func (e *RewindRootMismatchError) Error() string {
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
	target  int64
	root    common.Hash
	undone  []undoneRecord
	created []common.Hash // EC keys the undone records created, distinct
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
// keeping none. Reads only. It returns the root the last record names for
// target (EM's root when target == E).
func (s *Store) walkChain(target int64, visit func(h int64, chunks int, j *journalRecord) error) (common.Hash, error) {
	if err := s.checkTarget(target); err != nil {
		return common.Hash{}, err
	}
	root := s.meta.root
	for h := s.meta.height; h != target; {
		j, chunks, err := s.readJournal(h)
		if err != nil {
			return common.Hash{}, err
		}
		if j.prevHeight >= h {
			return common.Hash{}, fmt.Errorf("%w: the journal record of %d names a later height %d", ErrRewindRefused, h, j.prevHeight)
		}
		if j.prevHeight < target {
			return common.Hash{}, fmt.Errorf("%w: %d is not a persist point (the record of %d names %d)", ErrRewindRefused, target, h, j.prevHeight)
		}
		if visit != nil {
			if err := visit(h, chunks, &j); err != nil {
				return common.Hash{}, err
			}
		}
		root = j.prevRoot
		h = j.prevHeight
	}
	return root, nil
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
	_, err := s.walkChain(target, nil)
	return err
}

// RootAt is the evmRoot at height: EM's when height == E, else the root the
// journal record directly above height names. An error when the chain of
// records from E does not reach height exactly, or height lies outside
// [max(F, 0), E]. It reads record headers only.
func (s *Store) RootAt(height int64) (common.Hash, error) {
	if s.broken != nil {
		return common.Hash{}, s.broken
	}
	if height == s.meta.height {
		return s.meta.root, nil
	}
	if err := s.checkTarget(height); err != nil {
		return common.Hash{}, err
	}
	for h := s.meta.height; ; {
		prev, root, err := s.readJournalHeader(h)
		if err != nil {
			return common.Hash{}, err
		}
		if prev >= h || prev < height {
			return common.Hash{}, fmt.Errorf("%w: %d is not a persist point below %d (the record of %d names %d)", ErrRewindRefused, height, s.meta.height, h, prev)
		}
		if prev == height {
			return root, nil
		}
		h = prev
	}
}

// PrepareRewind discards the overlay, writes the old values of every record
// above target into it and checks the recomputed root against the root the
// journal names for target. Memory only. It returns that root and the
// heights of the undone records, descending. The chain is streamed: each
// record's old values go into the overlay as it is read (newest first, so
// the OLDEST record's value is written last and wins) and the record is
// dropped. On any error the overlay is discarded again; a root mismatch is
// a *RewindRootMismatchError.
func (s *Store) PrepareRewind(target int64) (evmRoot common.Hash, undone []int64, err error) {
	if s.broken != nil {
		return common.Hash{}, nil, s.broken
	}
	s.clearOverlay()
	plan := &rewindPlan{target: target}
	seen := map[common.Hash]bool{}
	want, err := s.walkChain(target, func(h int64, chunks int, j *journalRecord) error {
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
	fail := func(err error) (common.Hash, []int64, error) {
		s.clearOverlay()
		return common.Hash{}, nil, err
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
	plan.root = root
	s.rewind = plan
	return root, undone, nil
}

// CommitRewind writes the prepared rewind to target in ONE
// Write(RewindBatchTag): the changed ES/ER/ET/EN/EA keys, the deletion of
// the EC keys the undone records created and of the undone EU records, EM
// with E = target, and extraDeletes (the caller's SC markers). No journal
// record is written. On success the overlay is cleared. An error before the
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
	meta := storeMeta{height: target, floor: s.meta.floor, root: p.root, contract: s.contract}
	d.puts = append(d.puts, KV{Key: metaKey(), Value: encodeMeta(meta)})
	d.deletes = append(d.deletes, extraDeletes...)
	if err := s.b.Write(RewindBatchTag, d.puts, d.deletes); err != nil {
		return s.breakWith(fmt.Errorf("rewind to %d: %w", target, err))
	}
	s.meta = meta
	s.clearOverlay()
	return nil
}
