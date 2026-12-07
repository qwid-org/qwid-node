package blocks

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// Difficulty controller (stage 3E section 4, DEVNET-05, DEVNET-02).
//
// A block's difficulty follows from its parent's and from ONE ancestor
// timestamp, the anchor: for a block at height h >= 3, w = min(W, h-2) and
// span = ts(h-1) - ts(h-1-w), the time the parent's last w intervals took;
// step = K x (T x w - span) / w (int64, truncating toward zero), clamped to
// +-DifficultyMaxStep, and d_h = d_{h-1} + step clamped to
// MinDifficulty..MaxDifficulty. Blocks 1 and 2 keep their parent's
// difficulty: block 0's timestamp is the config's date, not a block time.
//
// The difficulty does not depend on the block's own timestamp: one value per
// block, the same for every second a producer may stamp. Integers only.
//
// The anchor comes from a TimeSource, which differs by path (section 4.2):
// the stored chain for a block on our tip (live path, producer, kept suffix,
// fork gate), the batch's earlier blocks and then the stored chain in a sync
// batch, the run of headers and then the stored chain in a fork walk. A run
// of headers whose first parent is not ours knows no anchor below it: its
// lowest headers are judged at the join (syncService.branchTipFrom).

// ErrAnchorUnavailable: the time source does not hold the timestamp of a
// height a difficulty judgement needs - the block does not extend the chain
// the source answers for. A refusal of the block on that source, never a
// local fault.
var ErrAnchorUnavailable = errors.New("difficulty anchor not available")

// TimeSource answers the timestamp of the block at height on the chain a
// judgement runs on. An error wrapping ErrLocalStorage is a failed read of
// this node's storage (no verdict); ErrAnchorUnavailable a height the source
// does not hold.
type TimeSource interface {
	TimestampAt(height int64) (int64, error)
}

// AnchorHeight is the height of the ancestor whose timestamp a block at
// height h is judged with: h-1-min(DifficultyWindow, h-2) for h >= 3, -1
// (none) below.
func AnchorHeight(h int64) int64 {
	if h < 3 {
		return -1
	}
	return h - 1 - min(common.DifficultyWindow, h-2)
}

// DifficultyAt is the difficulty of the block at height h whose parent
// declares parentD and is stamped parentTs, anchorTs being the timestamp of
// the block at AnchorHeight(h) (ignored for h < 3).
func DifficultyAt(parentD int32, parentTs, anchorTs, h int64) int32 {
	if h < 3 {
		return parentD
	}
	w := min(common.DifficultyWindow, h-2)
	span := parentTs - anchorTs
	step := common.DifficultyGain * (common.BlockTimeInterval*w - span) / w
	step = max(-common.DifficultyMaxStep, min(common.DifficultyMaxStep, step))
	d := int64(parentD) + step
	d = max(int64(common.MinDifficulty), min(int64(common.MaxDifficulty), d))
	return int32(d)
}

// ValidDifficulty reports whether newD is the difficulty DifficultyAt
// derives for a block at height h: the one value a producer may declare.
func ValidDifficulty(newD, parentD int32, parentTs, anchorTs, h int64) bool {
	return newD == DifficultyAt(parentD, parentTs, anchorTs, h)
}

// DifficultyWithinOneStep reports whether d can follow parentD at height h
// under the controller whatever the anchor's timestamp: within the global
// bounds and one step of parentD - a fall of at most DifficultyMaxStep, a
// rise of at most DifficultyGain*(T-1) (timestamps strictly increase, so a
// span of w blocks is at least w seconds), capped at DifficultyMaxStep. It
// bounds a header whose anchor is not known yet (a deferred header of a
// deeper fork, stage 3E section 4.2); heights 1 and 2 keep the parent's.
func DifficultyWithinOneStep(d, parentD int32, h int64) bool {
	if h < 3 {
		return d == parentD
	}
	rise := min(common.DifficultyMaxStep, common.DifficultyGain*(common.BlockTimeInterval-1))
	lo := max(int64(common.MinDifficulty), int64(parentD)-common.DifficultyMaxStep)
	hi := min(int64(common.MaxDifficulty), int64(parentD)+rise)
	return int64(d) >= lo && int64(d) <= hi
}

// NextDifficulty is the difficulty of the block built on parent, its anchor
// read from times. An error is the source's: ErrAnchorUnavailable, or a
// local fault wrapping ErrLocalStorage.
func NextDifficulty(parent Block, times TimeSource) (int32, error) {
	h := parent.GetHeader().Height + 1
	a := AnchorHeight(h)
	if a < 0 {
		return parent.GetHeader().Difficulty, nil
	}
	anchorTs, err := times.TimestampAt(a)
	if err != nil {
		return 0, err
	}
	return DifficultyAt(parent.GetHeader().Difficulty, parent.GetBlockTimeStamp(), anchorTs, h), nil
}

// storedTimes answers from our stored chain, for a block built on parent.
// It reads parent's own ancestry: from parent down, each block by the hash
// its child names (the BI record, never the height index BH), so whatever
// another handler does to our chain meanwhile - a fork rewind, a kept-suffix
// restore - no answer is a timestamp of another branch (stage 3E fix round
// 1). A record missing on that walk means our chain moved (ErrAnchorUnavailable)
// unless parent is still our stored block (then our storage failed).
type storedTimes struct {
	parent  Block
	checked bool
	// walked holds parent's ancestors read so far, from parent's height - 1
	// down.
	walked []Block
}

// StoredTimes is the time source of a block on parent read from our stored
// chain: heights up to parent's. It refuses with ErrAnchorUnavailable while
// the block stored at parent's height is not parent (the block does not
// extend our stored chain) or parent's ancestry is no longer stored; a
// failed read of our storage, or an ancestor missing below a parent still
// stored, wraps ErrLocalStorage. The parent is checked at the first read
// only; every ancestor is read by hash. Nothing is read until a timestamp is
// asked for.
func StoredTimes(parent Block) TimeSource {
	return &storedTimes{parent: parent}
}

// readStoredBlockHash reads the hash our chain stores at height.
func readStoredBlockHash(height int64) (hash []byte, found bool, err error) {
	if database.MainDB == nil {
		return nil, false, fmt.Errorf("%w: no block database", ErrLocalStorage)
	}
	hash, found, err = database.MainDB.GetOptional(append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(height)...))
	if err != nil {
		return nil, false, fmt.Errorf("%w: reading the block hash at height %d: %v", ErrLocalStorage, height, err)
	}
	return hash, found, nil
}

// parentStored reports whether our chain stores parent at its height.
func (s *storedTimes) parentStored() (bool, error) {
	hash, found, err := readStoredBlockHash(s.parent.GetHeader().Height)
	if err != nil {
		return false, err
	}
	return found && bytes.Equal(hash, s.parent.BlockHash.GetBytes()), nil
}

func (s *storedTimes) TimestampAt(height int64) (int64, error) {
	ph := s.parent.GetHeader().Height
	if height < 0 || height > ph {
		return 0, fmt.Errorf("%w: height %d is not below the parent %d", ErrAnchorUnavailable, height, ph)
	}
	if !s.checked {
		ours, err := s.parentStored()
		if err != nil {
			return 0, err
		}
		if !ours {
			return 0, fmt.Errorf("%w: the parent at height %d is not our stored block", ErrAnchorUnavailable, ph)
		}
		s.checked = true
	}
	if height == ph {
		return s.parent.GetBlockTimeStamp(), nil
	}
	for {
		if i := ph - 1 - height; i < int64(len(s.walked)) {
			return s.walked[i].GetBlockTimeStamp(), nil
		}
		child := s.parent
		if n := len(s.walked); n > 0 {
			child = s.walked[n-1]
		}
		want := child.GetHeader().Height - 1
		raw, found, err := database.MainDB.GetOptional(append(common.BlocksDBPrefix[:], child.GetHeader().PreviousHash.GetBytes()...))
		if err != nil {
			return 0, fmt.Errorf("%w: reading the block at height %d: %v", ErrLocalStorage, want, err)
		}
		if !found {
			ours, err := s.parentStored()
			if err != nil {
				return 0, err
			}
			if !ours {
				return 0, fmt.Errorf("%w: the ancestor at height %d of the parent at %d is no longer stored", ErrAnchorUnavailable, want, ph)
			}
			return 0, fmt.Errorf("%w: no stored block at height %d below our block %d", ErrLocalStorage, want, ph)
		}
		bl, err := Block{}.GetFromBytes(raw)
		if err != nil {
			return 0, fmt.Errorf("%w: the stored block at height %d does not decode: %v", ErrLocalStorage, want, err)
		}
		if bl.GetHeader().Height != want {
			return 0, fmt.Errorf("%w: the stored ancestor at height %d says height %d", ErrLocalStorage, want, bl.GetHeader().Height)
		}
		s.walked = append(s.walked, bl)
	}
}

// chainTimes answers from a run of blocks, then from below.
type chainTimes struct {
	run   []Block
	below TimeSource
}

// ChainTimes is the time source of a run of blocks - a sync batch's earlier
// blocks, a fork walk's headers - answering the heights it holds from it and
// every other one from below (nil: ErrAnchorUnavailable).
func ChainTimes(run []Block, below TimeSource) TimeSource {
	return chainTimes{run: run, below: below}
}

func (c chainTimes) TimestampAt(height int64) (int64, error) {
	for i := len(c.run) - 1; i >= 0; i-- {
		if c.run[i].GetHeader().Height == height {
			return c.run[i].GetBlockTimeStamp(), nil
		}
	}
	if c.below == nil {
		return 0, fmt.Errorf("%w: height %d lies below the run", ErrAnchorUnavailable, height)
	}
	return c.below.TimestampAt(height)
}

// checkDeclaredDifficulty refuses newBlock unless it declares the difficulty
// that follows from lastBlock and the anchor times holds. A failed read of
// our storage is returned wrapping ErrLocalStorage (no verdict).
func checkDeclaredDifficulty(newBlock, lastBlock Block, times TimeSource) error {
	want, err := NextDifficulty(lastBlock, times)
	if errors.Is(err, ErrLocalStorage) {
		return fmt.Errorf("difficulty anchor of block %d: %w", newBlock.GetHeader().Height, err)
	}
	if err != nil {
		return fmt.Errorf("difficulty of block %d cannot be derived on this chain: %w", newBlock.GetHeader().Height, err)
	}
	if got := newBlock.GetHeader().Difficulty; got != want {
		return fmt.Errorf("declared difficulty %d does not match the expected difficulty %d", got, want)
	}
	return nil
}
