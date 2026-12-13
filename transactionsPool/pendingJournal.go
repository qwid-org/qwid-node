package transactionsPool

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"sync"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Pending-pool journal (audit 2026-10-07 F3-07).
//
// The escrow and multisig pools are consensus state: block application adds
// held transfers to them and settles, cancels or moves them out again. Both
// are mirrored to the database, but a rewind restored balances from snapshots
// and left the pools as they were. A settlement inside the rewound range was
// never repeated when the canonical blocks were applied again - the entry was
// gone - and an entry added by an orphaned block stayed pending. After a fork
// or a kill -9 under escrow traffic the node's balances drifted from the
// network's and every later block failed its state root check.
//
// Every pool change made while a block is applied is therefore journalled
// under that block's height, with the transaction itself, and
// UndoPendingPoolsAbove reverts the changes above a rewind target, newest
// first. Key: prefix + height (8, big-endian) + sequence (4, big-endian);
// value: pool ('E' escrow, 'M' multisig) + kind ('A' added, 'R' removed) +
// transaction bytes.

const (
	journalEscrow   = 'E'
	journalMultiSig = 'M'
	journalAdded    = 'A'
	journalRemoved  = 'R'
)

var (
	journalMu     sync.Mutex
	journalHeight int64 // 0: no block is being applied, nothing is journalled
	journalSeq    uint32
	// journalPaused is set while the journal itself is being undone.
	journalPaused bool
)

func pendingJournalPrefix(height int64) []byte {
	k := append([]byte{}, common.PendingPoolJournalDBPrefix[:]...)
	return binary.BigEndian.AppendUint64(k, uint64(height))
}

// BeginPendingPoolJournal starts journalling pool changes for the block at
// height. Entries already journalled at that height belong to an apply that
// failed or was cut short by a crash, against the same parent state, so they
// are undone first; an error is a local storage fault of that undo (see
// UndoPendingPoolsAbove), and nothing is journalled then.
func BeginPendingPoolJournal(height int64) error {
	if err := undoPendingPoolsAt(height); err != nil {
		return err
	}
	journalMu.Lock()
	journalHeight, journalSeq = height, 0
	journalMu.Unlock()
	return nil
}

// ResumePendingPoolJournal journals further pool changes of the block at
// height, after the ones BeginPendingPoolJournal..EndPendingPoolJournal
// recorded for it: nothing is undone and the sequence continues. For work the
// same block does on the pools after its transfers (P-04: voiding held
// commitment changes at a scheme break).
func ResumePendingPoolJournal(height int64) {
	journalMu.Lock()
	journalHeight = height
	journalMu.Unlock()
}

// EndPendingPoolJournal stops journalling.
func EndPendingPoolJournal() {
	journalMu.Lock()
	journalHeight = 0
	journalMu.Unlock()
}

// pendingChangeBatchTag is the batch that writes one escrow or multisig pool
// change: the journal entry, while a block is applied, and the record.
const pendingChangeBatchTag = "pending-pool-change"

// commitPendingChange writes one pool change in a single batch. put stores
// the transaction under recordKey; otherwise recordKey is deleted. With no
// database nothing is written. The caller panics on the error outside the
// pool lock and journalMu.
func commitPendingChange(pool, kind byte, tx transactionsDefinition.Transaction, recordKey []byte, put bool) error {
	if database.MainDB == nil {
		return nil
	}
	b := database.NewBatch()
	b.SetTag(pendingChangeBatchTag)
	journalMu.Lock()
	var jkey []byte
	if journalHeight > 0 && !journalPaused {
		jkey = binary.BigEndian.AppendUint32(pendingJournalPrefix(journalHeight), journalSeq)
		journalSeq++
	}
	journalMu.Unlock()
	if jkey != nil {
		b.Put(jkey, append([]byte{pool, kind}, tx.GetBytes()...))
	}
	if put {
		b.Put(recordKey, tx.GetBytes())
	} else {
		b.Delete(recordKey)
	}
	return database.MainDB.CommitBatch(b)
}

func poolRecordKey(prefix [2]byte, hash []byte) []byte {
	key := make([]byte, len(prefix)+len(hash))
	copy(key, prefix[:])
	copy(key[len(prefix):], hash)
	return key
}

// raisePendingFault panics with a storage fault. Call it with no pool lock
// and no journal lock held.
func raisePendingFault(err error) {
	if err != nil {
		panic(common.StorageError{Err: err})
	}
}

// addPending inserts tx, then commits its record. The pool decides a full
// pool or a refusal. A failed commit takes back an insertion this call made.
func addPending(pool *TransactionPool, tx transactionsDefinition.Transaction, poolKey common.Hash, poolByte byte, prefix [2]byte) bool {
	hash := tx.GetHash().GetBytes()
	already := pool.HasTransaction(hash)
	if !pool.AddTransaction(tx, poolKey) {
		return false
	}
	record := poolRecordKey(prefix, hash)
	if err := commitPendingChange(poolByte, journalAdded, tx, record, true); err != nil {
		if !already {
			pool.RemoveTransactionByHash(hash)
			if database.MainDB != nil {
				_ = database.MainDB.Delete(record)
			}
		}
		raisePendingFault(err)
	}
	return true
}

// removePending commits the deletion, then drops the entry from memory.
// A failed commit leaves the entry pooled and its record in place.
func removePending(pool *TransactionPool, hash []byte, poolByte byte, prefix [2]byte) {
	tx, ok := pool.GetTransactionByHash(hash)
	record := poolRecordKey(prefix, hash)
	if !ok {
		if database.MainDB != nil {
			raisePendingFault(database.MainDB.Delete(record))
		}
		return
	}
	if err := commitPendingChange(poolByte, journalRemoved, tx, record, false); err != nil {
		if database.MainDB != nil {
			raisePendingFault(tx.StoreToDBPoolTx(prefix[:]))
		}
		raisePendingFault(err)
	}
	pool.RemoveTransactionByHash(hash)
}

// pendingJournalPage is how many journal keys a rewind holds at a time. It
// undoes one page, newest first, before it reads the next older one.
const pendingJournalPage = 64

// notePendingJournalReadForTest, when set, is called with each journal key
// UndoPendingPoolsAbove reads. Tests use it to show keys at or below the
// target are not read.
var notePendingJournalReadForTest func([]byte)

// UndoPendingPoolsAbove reverts every journalled pool change of the blocks
// above target, newest first, and drops those journal entries. It reads only
// the keys of those heights, a page at a time from the newest, and undoes
// each page before it reads the next. It is called on every rewind and at
// startup, where a block cut short by a crash may have changed the pools
// without being stored. A key of the wrong length, an entry whose body does
// not decode exactly, one naming no known pool change, or a restore the pool
// refuses stops the undo and is left in place: the rewind or the start stops
// with that error, and the next one stops on the same entry. Newer entries
// already undone stay undone.
//
// Each entry is undone in one batch with the deletion of its journal key: the
// restored or removed pool record and, for a restored transaction, the
// deletion of the void marker the rewound block wrote (R2-SALE-02). A failed
// read or write returns an error and leaves that entry and the older ones
// journalled, so the next undo - the start-up after the caller's fatal stop -
// does them again; it never leaves a pending transaction marked as voided,
// which RPC VOID would report. Undoing an entry twice is harmless: the pools
// keep a transaction once, and the records are written whole.
func UndoPendingPoolsAbove(target int64) error {
	if database.MainDB == nil {
		return nil // no database, nothing journalled
	}
	if target == math.MaxInt64 {
		return nil // no height is above the target
	}
	prefix := common.PendingPoolJournalDBPrefix[:]
	// First key of the next height. Byte order is height order, so every
	// key at or below the target sorts before this and is not returned.
	first := target + 1
	if first < 0 {
		first = 0 // heights are never negative; a uint64 seek key must not wrap
	}
	floor := pendingJournalPrefix(first)
	var before []byte // nil: from the newest entry
	for {
		page, err := database.MainDB.KeysDescending(prefix, floor, before, pendingJournalPage)
		if err != nil {
			return fmt.Errorf("pending-pool journal scan failed: %w", err)
		}
		for _, k := range page {
			if notePendingJournalReadForTest != nil {
				notePendingJournalReadForTest(k)
			}
		}
		if err := undoJournalKeys(page); err != nil {
			return err
		}
		if len(page) < pendingJournalPage {
			return nil
		}
		before = page[len(page)-1]
	}
}

func undoPendingPoolsAt(height int64) error {
	if database.MainDB == nil {
		return nil
	}
	keys, err := database.MainDB.LoadAllKeys(pendingJournalPrefix(height))
	if err != nil {
		return fmt.Errorf("pending-pool journal scan failed at height %d: %w", height, err)
	}
	return undoJournalKeys(keys)
}

// pendingUndoBatchTag labels the batch that undoes one journal entry
// (database.SetBatchFaultForTest).
const pendingUndoBatchTag = "pending-pool-undo"

func undoJournalKeys(keys [][]byte) error {
	const keyLen = 2 + 8 + 4
	sel := make([][]byte, 0, len(keys))
	for _, k := range keys {
		if len(k) != keyLen {
			return fmt.Errorf("pending-pool journal key %x has length %d", k, len(k))
		}
		sel = append(sel, k)
	}
	if len(sel) == 0 {
		return nil
	}
	// Big-endian height and sequence: byte order is apply order.
	sort.Slice(sel, func(i, j int) bool { return string(sel[i]) > string(sel[j]) })
	journalMu.Lock()
	journalPaused = true
	journalMu.Unlock()
	defer func() {
		journalMu.Lock()
		journalPaused = false
		journalMu.Unlock()
	}()
	undone := 0
	defer func() { logger.GetLogger().Printf("pending pools: undid %d journalled change(s)", undone) }()
	for _, k := range sel {
		v, found, err := database.MainDB.GetOptional(k)
		if err != nil {
			return fmt.Errorf("reading pending-pool journal entry %x: %w", k, err)
		}
		b := database.NewBatch()
		b.SetTag(pendingUndoBatchTag)
		if found {
			if len(v) <= 2 {
				return fmt.Errorf("pending-pool journal entry %x does not decode", k)
			}
			mt := &transactionsDefinition.Transaction{}
			tx, rest, derr := mt.GetFromBytes(v[2:])
			if derr == nil && len(rest) != 0 {
				derr = fmt.Errorf("%d bytes after the transaction", len(rest))
			}
			if derr != nil {
				return fmt.Errorf("pending-pool journal entry %x does not decode: %v", k, derr)
			}
			if err := undoPendingChange(b, v[0], v[1], tx, int64(binary.BigEndian.Uint64(k[2:10]))); err != nil {
				return fmt.Errorf("pending-pool journal entry %x: %w", k, err)
			}
			undone++
		}
		b.Delete(k)
		if err := database.MainDB.CommitBatch(b); err != nil {
			return fmt.Errorf("undoing pending-pool journal entry %x: %w", k, err)
		}
	}
	return nil
}

// undoPendingChange reverts one journalled change in memory and adds its
// database writes to b, as AddEscrowTransaction and the other three helpers
// would write them. A transaction already pooled is added again with ok, so
// an undo done again after a failed batch writes its record too. A change of
// no known pool and kind, or a restore the pool refuses, is an error and
// changes nothing: the caller keeps the journal entry.
func undoPendingChange(b *database.Batch, pool, kind byte, tx transactionsDefinition.Transaction, height int64) error {
	hash := tx.GetHash().GetBytes()
	switch {
	case pool == journalEscrow && kind == journalAdded:
		PoolTxEscrow.RemoveTransactionByHash(hash)
		b.Delete(append(common.EscrowPoolDBPrefix[:], hash...))
	case pool == journalEscrow && kind == journalRemoved:
		if !PoolTxEscrow.AddTransaction(tx, tx.GetHash()) {
			return fmt.Errorf("the escrow pool refused to restore %x", hash[:8])
		}
		b.Put(append(common.EscrowPoolDBPrefix[:], hash...), tx.GetBytes())
		for _, reason := range []byte{common.VoidedCancelled, common.VoidedExpired} {
			if err := clearRewoundVoid(b, hash, height, reason); err != nil {
				return err
			}
		}
	case pool == journalMultiSig && kind == journalAdded:
		PoolTxMultiSign.RemoveTransactionByHash(hash)
		b.Delete(append(common.MultiSignPoolDBPrefix[:], hash...))
	case pool == journalMultiSig && kind == journalRemoved:
		if !PoolTxMultiSign.AddTransaction(tx, MultiSignPoolKeyFor(tx)) {
			return fmt.Errorf("the multisig pool refused to restore %x", hash[:8])
		}
		b.Put(append(common.MultiSignPoolDBPrefix[:], hash...), tx.GetBytes())
		return clearRewoundVoid(b, hash, height, common.VoidedExpired)
	default:
		return fmt.Errorf("unknown pool change %q%q", pool, kind)
	}
	return nil
}

// clearRewoundVoid adds to b the deletion of hash's void marker when the
// rewound block at height wrote it for reason.
func clearRewoundVoid(b *database.Batch, hash []byte, height int64, reason byte) error {
	key := append(common.VoidedTxDBPrefix[:], hash...)
	marker, found, err := database.MainDB.GetOptional(key)
	if err != nil {
		return fmt.Errorf("reading the void record of %x: %w", hash[:8], err)
	}
	if found && bytes.Equal(marker, common.VoidedRecord(height, reason)) {
		b.Delete(key)
	}
	return nil
}

// pendingJournalPruneKeys is how many journal keys one PrunePendingPoolJournal
// call deletes at most: four blocks' worth of transactions, above the two
// entries (held, then settled or voided) a transaction writes on average.
const pendingJournalPruneKeys = 4 * int(common.MaxTransactionsPerBlock)

// PrunePendingPoolJournal deletes journal entries at heights at or below
// floor - the EVM journal floor F: no rewind targets a height below F and an
// undo reads only the heights above its target, so no such entry is read
// again. It reads only keys below the first key of height floor+1, a key of
// any length included, newest first, and deletes at most
// pendingJournalPruneKeys of them in one batch; it returns how many.
// PersistStateOrDie runs it at every persist point, so the journal keeps
// about the rewindable window instead of the chain's whole history.
// ponytail: the backward read also steps over the tombstones of keys deleted
// since RocksDB last compacted the prefix; keep a pruned-to mark if that shows.
func PrunePendingPoolJournal(floor int64) (int, error) {
	if database.MainDB == nil || floor < 0 || floor == math.MaxInt64 {
		return 0, nil
	}
	prefix := common.PendingPoolJournalDBPrefix[:]
	keys, err := database.MainDB.KeysDescending(prefix, prefix, pendingJournalPrefix(floor+1), pendingJournalPruneKeys)
	if err != nil {
		return 0, fmt.Errorf("pending-pool journal scan failed: %w", err)
	}
	if len(keys) == 0 {
		return 0, nil
	}
	b := database.NewBatch()
	for _, k := range keys {
		b.Delete(k)
	}
	if err := database.MainDB.CommitBatch(b); err != nil {
		return 0, fmt.Errorf("pruning the pending-pool journal to height %d: %w", floor, err)
	}
	return len(keys), nil
}
