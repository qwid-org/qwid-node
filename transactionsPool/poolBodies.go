package transactionsPool

import (
	"bytes"
	"sort"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// D0 (TransactionPoolHashesDBPrefix) holds the body of every transaction the
// main pool admitted, until block application moves it to TT. A main-pool
// entry that leaves the pool WITHOUT inclusion - evicted by a better-paying
// one, aged out, cancelled, dropped as unbuildable, flushed on a scheme change
// - used to leave its body there for good, so a funded sender could persist
// unlimited signed bodies that no block would ever include (audit 2026-12-04,
// new issue 1).
//
// Such an entry is RELEASED: its hash is recorded, and SweepReleasedBodies
// deletes the D0 record later, under common.BlockMutex. Deleting at once was
// not safe: block application reads a transaction's body from D0 more than
// once (CheckBlockTransfers, ProcessBlockTransfers, the commit batch), and an
// eviction by concurrent gossip between those reads would fail a valid block.
//
// Only the main pool releases. The escrow and multisig pools hold transactions
// a block already put on the chain (F-POOL-02); their bodies live under TT and
// their persistence under their own prefixes, which this leaves alone.

// maxReleasedBodies bounds the release set between two sweeps. Sweeps run
// after every applied block; beyond the bound (a chain that stopped) a release
// is dropped and its body stays, as before this fix.
func (tp *TransactionPool) maxReleasedBodies() int {
	return 4*tp.maxTransactions + 1024
}

// releaseLocked records that the entry hash left the main pool without
// inclusion. The caller holds tp.rwmutex.
func (tp *TransactionPool) releaseLocked(hash [common.HashLength]byte) {
	if tp.typePool != 0 {
		return
	}
	if len(tp.released) >= tp.maxReleasedBodies() {
		return
	}
	tp.released[hash] = struct{}{}
}

// DropTransactionByHash removes an entry that leaves the pool WITHOUT being
// included and releases its D0 body. Inclusion paths use
// RemoveTransactionByHash, which keeps the body: block application moves it
// to TT itself.
func (tp *TransactionPool) DropTransactionByHash(hash []byte) {
	h := [common.HashLength]byte{}
	copy(h[:], hash)
	tp.rwmutex.Lock()
	defer tp.rwmutex.Unlock()
	item, exists := tp.items[h]
	if !exists {
		return
	}
	tp.removeItemLocked(item)
	if tx, ok := tp.transactions[h]; ok {
		tp.subPendingLocked(tx)
	}
	delete(tp.transactions, h)
	delete(tp.items, h)
	tp.releaseLocked(h)
}

// SweepReleasedBodies deletes the D0 records of the released entries and
// returns how many it deleted. A body is kept when a block references it (the
// inclusion mark IX, or the confirmed copy TT), or when the transaction is
// pooled again - here, or in the escrow or multisig pool.
//
// The caller holds common.BlockMutex, so no block is being applied: a block
// application never finds its body gone between two of its reads. The
// presence test and the delete run under the pool's lock, and admission adds
// to the pool before it writes D0, so a re-admission racing the sweep either
// keeps the body or rewrites it.
func (tp *TransactionPool) SweepReleasedBodies() int {
	tp.rwmutex.Lock()
	released := tp.released
	tp.released = make(map[[common.HashLength]byte]struct{})
	tp.rwmutex.Unlock()
	deleted := 0
	now := SweepNow()
	var keep [][common.HashLength]byte
	for h := range released {
		hb := h[:]
		// A solicited body inside its window stays released for a later
		// sweep (AUD-FINAL I2): its block may still be applied.
		tp.rwmutex.Lock()
		if until, ok := tp.solicited[h]; ok {
			if now.Before(until) {
				keep = append(keep, h)
				tp.rwmutex.Unlock()
				continue
			}
			delete(tp.solicited, h)
		}
		tp.rwmutex.Unlock()
		if _, included := IncludedTxHeight(hb); included ||
			transactionsDefinition.CheckFromDBPoolTx(common.TransactionDBPrefix[:], hb) ||
			PoolTxEscrow.HasTransaction(hb) || PoolTxMultiSign.HasTransaction(hb) {
			continue
		}
		tp.rwmutex.Lock()
		if _, pooled := tp.transactions[h]; !pooled &&
			transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], hb) {
			if err := transactionsDefinition.RemoveTransactionFromDBbyHash(common.TransactionPoolHashesDBPrefix[:], hb); err != nil {
				logger.GetLogger().Println("sweep released pool body:", err)
			} else {
				deleted++
			}
		}
		tp.rwmutex.Unlock()
	}
	if len(keep) > 0 {
		tp.rwmutex.Lock()
		for _, h := range keep {
			tp.released[h] = struct{}{}
		}
		tp.rwmutex.Unlock()
	}
	return deleted
}

// IsFull reports whether the pool holds as many entries as it may: one more
// evicts (main pool) or is refused (escrow, multisig). NP-H9: the admission
// guard used to test "more than the capacity", which the pool never reaches.
func (tp *TransactionPool) IsFull() bool {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	return tp.priorityQueue.Len() >= tp.maxTransactions
}

// AdmitsPriority reports whether a candidate of the given priority would stay
// in the pool: there is room, or it strictly outbids the cheapest entry, which
// it would evict. A candidate that only ties the cheapest one would be the
// entry evicted (or one of equal pay), so it is not admitted.
func (tp *TransactionPool) AdmitsPriority(priority int64) bool {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	if tp.priorityQueue.Len() < tp.maxTransactions {
		return true
	}
	if len(tp.minQueue) == 0 {
		return false
	}
	return !tp.minQueue[0].reveal && priority > tp.minQueue[0].priority
}

// AdmitsReveal reports whether a recovery reveal would stay in the pool: there
// is room, or a priced (non-reveal) entry is left to evict (audit 2026-12-05
// KEYS-12). Reveals are not evicted for price, so a full pool of better-paying
// transfers cannot keep one out.
func (tp *TransactionPool) AdmitsReveal() bool {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	if tp.priorityQueue.Len() < tp.maxTransactions {
		return true
	}
	return len(tp.minQueue) > 0 && !tp.minQueue[0].reveal
}

// PeekRecoveryReveals returns every pooled recovery reveal, however little it
// pays: the producer places usable ones ahead of the priced transactions
// (blocks.AssembleCandidate), so they must reach it even when the best-paying
// MaxTransactionsPerBlock entries leave them out. Ordered by hash.
func (tp *TransactionPool) PeekRecoveryReveals() []transactionsDefinition.Transaction {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	var out []transactionsDefinition.Transaction
	for _, item := range tp.items {
		if !item.reveal {
			continue
		}
		if tx, ok := tp.transactions[item.value]; ok {
			out = append(out, tx)
		}
	}
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i].Hash.GetBytes(), out[j].Hash.GetBytes()) < 0 })
	return out
}

// KeepBody withdraws a release: the body under hash is not the pool's to
// delete (D0 held it before this admission - a bx body for a block not
// applied yet).
func (tp *TransactionPool) KeepBody(hash []byte) {
	h := [common.HashLength]byte{}
	copy(h[:], hash)
	tp.rwmutex.Lock()
	delete(tp.released, h)
	tp.rwmutex.Unlock()
}

// blockBatchDepth counts the open batches of block applications.
var blockBatchDepth atomic.Int32

// BeginBlockBatch opens a batch of block applications - a sync batch, a
// kept-suffix re-application - and returns its end. Inside a batch the
// per-block SweepAfterBlock does nothing: a later block of the batch may
// read a body an earlier pool exit released. The outermost end sweeps.
// Begin and end run under common.BlockMutex.
func BeginBlockBatch() func() {
	blockBatchDepth.Add(1)
	return func() {
		if blockBatchDepth.Add(-1) == 0 {
			sweepAndLog()
		}
	}
}

// SweepAfterBlock sweeps the main pool's released bodies after one applied
// block, unless a batch is open. The caller holds common.BlockMutex.
func SweepAfterBlock() int {
	if blockBatchDepth.Load() > 0 {
		return 0
	}
	return sweepAndLog()
}

func sweepAndLog() int {
	n := PoolsTx.SweepReleasedBodies()
	if n > 0 {
		logger.GetLogger().Printf("deleted %d stored body(ies) of transaction(s) that left the pool unincluded", n)
	}
	return n
}

// SweepNow is the sweep's clock; a variable so tests can move it.
var SweepNow = time.Now

// KeepSolicitedBody records a body this node stored because a block it is
// applying lacked it (AUD-FINAL I2, the answer to an st request): until
// keepUntil the sweep leaves it alone even when the pool releases its hash -
// gossip may admit the same transaction and evict it before the block
// applies. The hash is also released, so a body whose block never applies is
// swept once the window has passed (an included one carries IX and is kept).
func (tp *TransactionPool) KeepSolicitedBody(hash []byte, keepUntil time.Time) {
	if tp.typePool != 0 {
		return
	}
	h := [common.HashLength]byte{}
	copy(h[:], hash)
	tp.rwmutex.Lock()
	defer tp.rwmutex.Unlock()
	tp.solicited[h] = keepUntil
	tp.released[h] = struct{}{} // past the cap too: bounded by the requests
}

// ReleaseForTest releases hash as a pool exit would.
func (tp *TransactionPool) ReleaseForTest(hash []byte) {
	h := [common.HashLength]byte{}
	copy(h[:], hash)
	tp.rwmutex.Lock()
	tp.releaseLocked(h)
	tp.rwmutex.Unlock()
}
