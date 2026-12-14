//go:build !qwid256

package index

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Crediter decides what a block credits. OnBlock gets the block being
// written and its transactions in c, their locations as the node gave them,
// and the node's tip; it fills c.Credits, c.SetWaiting, c.ClearWaiting
// and c.UpdateTx, and may change the State, Pool and CreditHeight of c.Txs.
type Crediter interface {
	OnBlock(c *Change, locs map[[32]byte]node.Location, tip node.Tip) error
}

// ErrRewindTooDeep: the node's chain and the index share no block within
// common.MaxForkRewindDepth of the indexed height. The node itself never
// rewinds that far; the index is of another chain history.
var ErrRewindTooDeep = errors.New("the node's chain left the index more than 128 blocks back")

const defaultPassBlocks = 256

// Indexer follows the node and writes the store.
type Indexer struct {
	n         node.Node
	s         Store
	cr        Crediter
	maxBlocks int

	mu         sync.Mutex
	indexed    int64
	nodeHeight int64
	stopped    error
}

func NewIndexer(n node.Node, s Store, cr Crediter) *Indexer {
	return &Indexer{n: n, s: s, cr: cr, maxBlocks: defaultPassBlocks, indexed: -1}
}

// Lag is the indexed height and the node's, as last seen.
func (ix *Indexer) Lag() (indexed, nodeHeight int64) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.indexed, ix.nodeHeight
}

// Stopped is the error that ended Run, nil while it runs.
func (ix *Indexer) Stopped() error {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.stopped
}

func (ix *Indexer) note(indexed, nodeHeight int64) {
	ix.mu.Lock()
	ix.indexed, ix.nodeHeight = indexed, nodeHeight
	ix.mu.Unlock()
}

// Pass indexes at most maxBlocks blocks and returns how many it wrote. Each
// block is read between two TIPS reads and written only when the rewind
// sequence and the node's height stood still between them; a reply
// that is no answer ends the pass with that block unwritten.
func (ix *Indexer) Pass() (advanced int, err error) {
	tip, err := ix.n.Tip()
	if err != nil {
		return 0, err
	}
	_, _, indexed, err := ix.s.Meta()
	if err != nil {
		return 0, err
	}
	ix.note(indexed, tip.Height)
	if indexed >= 0 {
		rolled, err := ix.rollbackIfForked(indexed, tip.Height)
		if err != nil || rolled {
			return 0, err
		}
	}
	for h := indexed + 1; h <= tip.Height && advanced < ix.maxBlocks; h++ {
		c, locs, ok, err := ix.readBlock(h)
		if err != nil || !ok {
			return advanced, err
		}
		if err := ix.cr.OnBlock(c, locs, tip); err != nil {
			return advanced, err
		}
		after, err := ix.n.Tip()
		if err != nil {
			return advanced, err
		}
		if after != tip {
			// Read across a rewind, or while the node took a block: the
			// crediter's reads must all have seen the node at one height.
			// Discarded; the next pass reads it again.
			return advanced, nil
		}
		if err := ix.s.Apply(*c); err != nil {
			return advanced, err
		}
		advanced++
		tip = after
		ix.note(h, tip.Height)
	}
	return advanced, nil
}

// rollbackIfForked compares the index with the node and, when the node is on
// another branch, rolls the index back to the highest block both hold. A
// node that is only behind on the same chain - restarted from its last
// persist point, or resyncing from scratch - is no fork: the index waits for
// it (rolled is true, nothing written).
func (ix *Indexer) rollbackIfForked(indexed, nodeHeight int64) (rolled bool, err error) {
	same := func(h int64) (bool, error) {
		ours, _, err := ix.s.BlockHash(h)
		if err != nil {
			return false, err
		}
		theirs, found, err := ix.n.BlockHash(h)
		return found && theirs == ours, err
	}
	top := min(indexed, nodeHeight)
	if ok, err := same(top); err != nil {
		return false, err
	} else if ok {
		return top < indexed, nil
	}
	for h := top - 1; h >= 0 && indexed-h <= common.MaxForkRewindDepth; h-- {
		ok, err := same(h)
		if err != nil {
			return false, err
		}
		if ok {
			logger.GetLogger().Printf("index: the node's chain changed above block %d - rolling back from %d", h, indexed)
			return true, ix.s.Rollback(h)
		}
	}
	return false, ErrRewindTooDeep
}

// readBlock reads block h and its transactions. ok is false, with no error,
// when the block does not link to the indexed one (the next pass rolls
// back) or the node no longer has it.
func (ix *Indexer) readBlock(h int64) (*Change, map[[32]byte]node.Location, bool, error) {
	b, found, err := ix.n.Block(h)
	if err != nil || !found {
		return nil, nil, false, err
	}
	hd := b.BaseBlock.BaseHeader
	if h > 0 {
		parent, _, err := ix.s.BlockHash(h - 1)
		if err != nil {
			return nil, nil, false, err
		}
		if hd.PreviousHash != parent {
			return nil, nil, false, nil
		}
	}
	c := &Change{Block: BlockRow{Height: h, Hash: b.BlockHash, Parent: hd.PreviousHash,
		Time: b.BaseBlock.BlockTimeStamp, Producer: hd.DelegatedAccount.ByteValue,
		RewardPerMille: b.BaseBlock.RewardPercentage}, Attesters: attesters(b.BaseBlock.Attestations, h)}
	locs := make(map[[32]byte]node.Location, len(b.TransactionsHashes))
	for i, hash := range b.TransactionsHashes {
		loc, tx, err := ix.n.Tx(hash)
		if err != nil {
			return nil, nil, false, err
		}
		switch loc {
		case node.LocConfirmed, node.LocConfEscrow, node.LocConfMulti, node.LocCancelled, node.LocExpired:
		default:
			// The block lists it and the node does not place it on the
			// chain: a read between two of the node's own writes.
			return nil, nil, false, fmt.Errorf("%w: transaction %x of block %d is at %q", node.ErrNoAnswer, hash[:4], h, loc)
		}
		if tx.Hash != hash || !tx.HashMatchesBody() {
			return nil, nil, false, fmt.Errorf("%w: the body answered for %x of block %d does not hash to it", node.ErrNoAnswer, hash[:4], h)
		}
		fee, err := tx.CalcFee()
		if err != nil {
			return nil, nil, false, fmt.Errorf("transaction %x of block %d: %w", hash[:4], h, err)
		}
		names, _ := Names(tx)
		c.Block.TxHashes = append(c.Block.TxHashes, hash)
		c.Txs = append(c.Txs, TxRow{Hash: hash, Height: h, Index: i, Sender: tx.TxParam.Sender.ByteValue,
			Recipient: tx.TxData.Recipient.ByteValue, Amount: tx.TxData.Amount, Fee: fee, Kind: Classify(tx),
			State: StateOf(loc), CreditHeight: -1, DecidedAt: -1, Names: names, Raw: tx.GetBytes()})
		locs[hash] = loc
	}
	return c, locs, true, nil
}

// Run passes until ctx ends: at once while a pass advanced, else once a
// second. ErrRewindTooDeep stops it for good (Stopped reports it).
func (ix *Indexer) Run(ctx context.Context) {
	var lastText string
	var lastLog time.Time
	for ctx.Err() == nil {
		n, err := ix.Pass()
		if errors.Is(err, ErrRewindTooDeep) {
			ix.mu.Lock()
			ix.stopped = err
			ix.mu.Unlock()
			logger.GetLogger().Println("index: stopped:", err)
			return
		}
		if err != nil && (err.Error() != lastText || time.Since(lastLog) > time.Minute) {
			lastText, lastLog = err.Error(), time.Now()
			logger.GetLogger().Println("index:", err)
		}
		if n > 0 && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

// attesters lists the delegated accounts whose attestation a block embeds:
// each item is a validator nonce whose recipient is its delegated account
// (blocks.freshNonceAccountOf). The index is no validator: an item that does
// not decode, or names no delegated account, is skipped, and whether the node
// counted and paid each one is not judged here.
func attesters(items [][]byte, height int64) []int {
	seen := map[int]bool{}
	var out []int
	for _, raw := range items {
		var tx transactionsDefinition.Transaction
		tx, rest, err := tx.GetFromBytes(raw)
		if err != nil || len(rest) != 0 || tx.Height != height {
			continue
		}
		id, err := common.GetIDFromDelegatedAccountAddress(tx.TxData.Recipient)
		if err != nil || id < 1 || id > 255 || seen[int(id)] {
			continue
		}
		seen[int(id)] = true
		out = append(out, int(id))
	}
	sort.Ints(out)
	return out
}
