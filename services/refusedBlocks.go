package services

import (
	"errors"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// Blocks this node applied on their own parent and refused. Their headers are
// sound - signature, lottery, producer - so without this memory one such block
// stopped the node for good: its header held production (common.VerifiedAhead)
// and, at equal height, made the node rewind for it again and again, served by
// any peer that keeps it.
var (
	refusedBlocksMutex sync.Mutex
	refusedBlocks      = map[[common.HashLength]byte]blockRefusals{}
)

type blockRefusals struct {
	count int
	last  time.Time
}

const (
	// refusalsToSettle: the second refusal comes after a reset to the parent,
	// so a fault of the moment does not condemn a good block.
	refusalsToSettle = 2
	maxRefusedBlocks = 256
	// refusedBlockMemory: judged once more after it, should it have been us.
	refusedBlockMemory = time.Hour
)

// NoteBlockRefused counts a refusal of the block hash with err, by its
// application - never by CheckBaseBlock, whose verdict also depends on our
// clock - and reports whether it is settled now. A local storage fault says nothing about the
// block; nor does a transaction's failed signature - its hash does not cover
// it, so another copy of the body may be good.
func NoteBlockRefused(hash common.Hash, err error) bool {
	var sig *blocks.TxSignatureError
	if err == nil || errors.Is(err, blocks.ErrLocalStorage) || errors.Is(err, blocks.ErrAnchorUnavailable) || errors.As(err, &sig) {
		return false
	}
	now := time.Now()
	refusedBlocksMutex.Lock()
	r := refusedBlocks[hash]
	if now.Sub(r.last) > refusedBlockMemory {
		r.count = 0
	}
	r.count, r.last = r.count+1, now
	refusedBlocks[hash] = r
	if len(refusedBlocks) > maxRefusedBlocks {
		oldest := hash
		for h, x := range refusedBlocks {
			if x.last.Before(refusedBlocks[oldest].last) {
				oldest = h
			}
		}
		delete(refusedBlocks, oldest)
	}
	settled := r.count >= refusalsToSettle
	refusedBlocksMutex.Unlock()
	if settled {
		// Its headers held our production; they prove nothing any more.
		common.ClearVerifiedAhead()
		logger.GetLogger().Printf("WARNING: block %x is refused for %v, with every block on it: %v", hash.GetBytes()[:8], refusedBlockMemory, err)
	}
	return settled
}

// IsRefusedBlock reports whether this node settled on refusing the block hash.
func IsRefusedBlock(hash common.Hash) bool {
	refusedBlocksMutex.Lock()
	defer refusedBlocksMutex.Unlock()
	r, ok := refusedBlocks[hash]
	return ok && r.count >= refusalsToSettle && time.Since(r.last) <= refusedBlockMemory
}
