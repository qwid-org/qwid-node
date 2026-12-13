package database

import (
	"bytes"
	"errors"
	"fmt"
	"github.com/qwid-org/qwid-node/logger"
	"os"
	"sync"
	"sync/atomic"

	gorocksdb "github.com/linxGnu/grocksdb"
	commoneth "github.com/qwid-org/qwid-node/common"
)

type BlockchainDB struct {
	db       *gorocksdb.DB
	mutex    sync.RWMutex
	readOnly bool
}

func (db *BlockchainDB) GetLdb() *gorocksdb.DB {
	if db == nil {
		return nil
	}
	return db.db
}

// Block-cache sizes. They differ on purpose: the writer is the node itself,
// while the reader is a SEPARATE process (the explorer opens the same data as a
// secondary) that commonly runs on the same host. Giving both the same cache
// would quietly double the memory a single machine needs to run a node and its
// explorer, so the reader gets half.
const (
	writerBlockCacheBytes uint64 = 256 * 1024 * 1024
	readerBlockCacheBytes uint64 = 128 * 1024 * 1024
)

// applyBloomAndCache installs a bloom filter policy and a block cache.
//
// Without a filter policy every NEGATIVE lookup (IsKey/Get of an absent key)
// walks the index of every SST file; the sync census asks "is this transaction
// in the DB" for THOUSANDS of absent hashes per block, and on a grown database
// that took ~10ms per lookup - blocks with many missing transactions needed 30s
// to census while blocks with few were instant. A 10-bit bloom answers
// "definitely not here" from memory.
//
// Filters are written into SST files, so they appear as new files are written
// and old ones are rewritten by compaction. A read-only or secondary opener
// creates no files at all: it gets no filters of its own, and instead READS the
// ones the writer already stored — which requires naming the same policy here,
// since RocksDB ignores a filter it cannot match to the configured policy. The
// block cache helps it either way.
func applyBloomAndCache(opts *gorocksdb.Options, cacheBytes uint64) {
	bbto := gorocksdb.NewDefaultBlockBasedTableOptions()
	bbto.SetFilterPolicy(gorocksdb.NewBloomFilterFull(10))
	bbto.SetBlockCache(gorocksdb.NewLRUCache(cacheBytes))
	opts.SetBlockBasedTableFactory(bbto)
}

func (db *BlockchainDB) InitPermanent(dbPath string) (*BlockchainDB, error) {
	if db == nil {
		return nil, fmt.Errorf("database is nil")
	}
	var err error
	db.mutex.Lock()
	defer db.mutex.Unlock()

	// Create the database directory if it doesn't exist. Owner-only, like the
	// wallet directories (S9-06): besides public chain data it holds the
	// transaction pool and local state snapshots. An existing directory keeps
	// its mode; readers (explorer, website) run as the node's user.
	if err := os.MkdirAll(dbPath, 0700); err != nil {
		return nil, fmt.Errorf("failed to create database directory: %w", err)
	}

	opts := gorocksdb.NewDefaultOptions()
	opts.SetCreateIfMissing(true)
	opts.SetErrorIfExists(false) // Don't error if database exists

	// Set max open files to prevent "too many open files" error
	opts.SetMaxOpenFiles(1000)

	// Set write buffer size and max write buffer number
	opts.SetWriteBufferSize(64 * 1024 * 1024) // 64MB
	opts.SetMaxWriteBufferNumber(3)

	applyBloomAndCache(opts, writerBlockCacheBytes)

	db.db, err = gorocksdb.OpenDb(opts, dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open database at %s (another node instance may be running on this data dir, or it is corrupt): %w", dbPath, err)
	}

	db.readOnly = false
	return db, nil
}

// InitReadOnly opens the database without taking the primary write lock, so a
// diagnostic tool can inspect it while a node is running. It prefers a RocksDB
// secondary instance (supported alongside a live primary) and falls back to a
// plain read-only open when the secondary directory cannot be used.
func (db *BlockchainDB) InitReadOnly(dbPath string, secondaryPath string) (*BlockchainDB, error) {
	if db == nil {
		return nil, fmt.Errorf("database is nil")
	}
	db.mutex.Lock()
	defer db.mutex.Unlock()

	opts := gorocksdb.NewDefaultOptions()
	opts.SetCreateIfMissing(false)
	opts.SetMaxOpenFiles(1000)
	applyBloomAndCache(opts, readerBlockCacheBytes)

	if secondaryPath != "" {
		if err := os.MkdirAll(secondaryPath, 0700); err == nil {
			sdb, serr := gorocksdb.OpenDbAsSecondary(opts, dbPath, secondaryPath)
			if serr == nil {
				db.db = sdb
				db.readOnly = true
				return db, nil
			}
			logger.GetLogger().Println("cannot open db as secondary, falling back to read-only:", serr)
		}
	}

	rdb, err := gorocksdb.OpenDbForReadOnly(opts, dbPath, false)
	if err != nil {
		return nil, fmt.Errorf("failed to open database read-only at %s: %w", dbPath, err)
	}
	db.db = rdb
	db.readOnly = true
	return db, nil
}

func (db *BlockchainDB) InitInMemory() (*BlockchainDB, error) {
	if db == nil {
		return nil, fmt.Errorf("database is nil")
	}
	var err error
	db.mutex.Lock()
	defer db.mutex.Unlock()
	opts := gorocksdb.NewDefaultOptions()
	opts.SetCreateIfMissing(true)
	opts.SetEnv(gorocksdb.NewMemEnv())
	db.db, err = gorocksdb.OpenDb(opts, "qwid_node")
	if err != nil {
		return nil, err
	}
	db.readOnly = false
	return db, nil
}

func (db *BlockchainDB) GetNode(hash commoneth.Hash) ([]byte, error) {
	if db == nil {
		return nil, fmt.Errorf("database is nil")
	}
	return db.Get(hash[:])
}

// Close flushes writable databases and closes the handle under the mutex. It blocks
// until any in-flight operation releases its (R)lock, then closes — so no op can
// ever race a nil-ing d.db (DB-H4). Idempotent.
func (d *BlockchainDB) Close() {
	d.mutex.Lock()
	defer d.mutex.Unlock()
	if d.db == nil {
		return
	}
	if !d.readOnly {
		fo := gorocksdb.NewDefaultFlushOptions()
		defer fo.Destroy()
		if err := d.db.Flush(fo); err != nil {
			logger.GetLogger().Printf("Error flushing database on close: %v", err)
		}
	}
	d.db.Close()
	d.db = nil
	d.readOnly = false
	logger.GetLogger().Println("Database closed")
}

// Batch accumulates Put/Delete operations in memory (a RocksDB WriteBatch, with
// NO DB lock held) and applies them all in ONE locked write via CommitBatch.
// This is the batched-write path for the block-commit hot loop: instead of
// thousands of individually-locked Put/Delete calls per block — each a cgo
// crossing, a WriteOptions allocation and a WAL append — the whole block commits
// in a single write, which is what lets a weak node keep up during sync.
//
// A Batch is owned by ONE goroutine and is not safe for concurrent use. Batching
// is deliberately a caller-owned object, NOT a global "batched" flag on the DB:
// during block apply other goroutines (the bx tx-receive stream) write to the DB
// concurrently, so a single shared buffer would interleave their writes with the
// block's, or flush a half-built block batch. A per-caller Batch keeps each
// producer's writes isolated until it commits.
type Batch struct {
	wb  *gorocksdb.WriteBatch
	tag string
}

// SetTag labels the batch so a test fault hook can single it out (see
// SetBatchFaultForTest). The tag has no other effect.
func (b *Batch) SetTag(tag string) {
	b.tag = tag
}

// BatchFault says how a commit should fail under test.
type BatchFault int

const (
	// BatchFaultNone: commit normally.
	BatchFaultNone BatchFault = iota
	// BatchFaultBeforeWrite: nothing of the batch is written; an error is returned.
	BatchFaultBeforeWrite
	// BatchFaultAfterWrite: the batch is written; an error is still returned.
	BatchFaultAfterWrite
)

// batchFaultHook is nil outside tests. Atomic, because background goroutines
// commit batches while a test installs or removes the hook.
var batchFaultHook atomic.Pointer[func(tag string) BatchFault]

// SetBatchFaultForTest installs a hook that CommitBatch consults once per
// non-empty batch, with the batch's tag ("" if untagged). It returns a function
// that reinstates the previous hook. For tests only.
//
// The hook is NOT consulted for an empty (or nil) batch, nor when the database
// is nil or closed: those commits return before it. A fault test should
// therefore record the tags it saw and assert that the hook ran. The hook runs
// under the database's read lock and must not call into the database.
func SetBatchFaultForTest(hook func(tag string) BatchFault) (restore func()) {
	var next *func(tag string) BatchFault
	if hook != nil {
		next = &hook
	}
	prev := batchFaultHook.Swap(next)
	return func() { batchFaultHook.Store(prev) }
}

// ErrInjectedReadFault is what Get and GetOptional return for a key the
// read-fault test hook fails (FailReadsForTest).
var ErrInjectedReadFault = errors.New("injected read fault (test)")

// readFaultPrefixes is nil outside tests: the 2-byte key prefixes whose reads
// FailReadsForTest makes fail. Atomic, like batchFaultHook.
var readFaultPrefixes atomic.Pointer[[][2]byte]

// FailReadsForTest makes Get and GetOptional, on EVERY *BlockchainDB, return
// ErrInjectedReadFault for a key whose first two bytes equal one of prefixes,
// present or absent, until the returned function reinstates the previous
// setting. IsKey and the iterators are not affected. For tests only.
func FailReadsForTest(prefixes ...[2]byte) (restore func()) {
	var next *[][2]byte
	if len(prefixes) > 0 {
		cp := append([][2]byte(nil), prefixes...)
		next = &cp
	}
	prev := readFaultPrefixes.Swap(next)
	return func() { readFaultPrefixes.Store(prev) }
}

// readFaultWhere is nil outside tests: a predicate FailReadsWhereForTest
// installed, failing the reads of every key it accepts.
var readFaultWhere atomic.Pointer[func(key []byte) bool]

// FailReadsWhereForTest makes Get and GetOptional, on EVERY *BlockchainDB,
// return ErrInjectedReadFault for a key the predicate accepts, until the
// returned function reinstates the previous predicate - a fault that hits
// one reader's read only (a test may look at its caller). The predicate runs
// on the reading goroutine and must not call into the database. IsKey and
// the iterators are not affected. For tests only.
func FailReadsWhereForTest(fails func(key []byte) bool) (restore func()) {
	var next *func(key []byte) bool
	if fails != nil {
		next = &fails
	}
	prev := readFaultWhere.Swap(next)
	return func() { readFaultWhere.Store(prev) }
}

// injectedReadFault reports whether the test hooks fail reads of key.
func injectedReadFault(key []byte) bool {
	if f := readFaultWhere.Load(); f != nil && (*f)(key) {
		return true
	}
	ps := readFaultPrefixes.Load()
	if ps == nil || len(key) < 2 {
		return false
	}
	for _, p := range *ps {
		if key[0] == p[0] && key[1] == p[1] {
			return true
		}
	}
	return false
}

// NewBatch returns an empty in-memory write batch.
func NewBatch() *Batch {
	return &Batch{wb: gorocksdb.NewWriteBatch()}
}

// Put buffers a key=value write. RocksDB copies the key/value into the batch
// immediately, so the caller may reuse the slices afterwards. No DB lock taken.
func (b *Batch) Put(key, value []byte) {
	b.wb.Put(key, value)
}

// Delete buffers a key deletion. No DB lock taken.
func (b *Batch) Delete(key []byte) {
	b.wb.Delete(key)
}

// Count reports how many operations are currently buffered.
func (b *Batch) Count() int {
	if b == nil || b.wb == nil {
		return 0
	}
	return b.wb.Count()
}

// Discard frees an uncommitted batch, including when a read needed to
// assemble it fails. It is safe to defer across a successful commit.
func (b *Batch) Discard() {
	if b != nil && b.wb != nil {
		b.wb.Destroy()
		b.wb = nil
	}
}

// CommitBatch applies every buffered operation atomically in a single locked
// write, then frees the batch (which must not be used afterwards). Committing a
// nil or empty batch is a no-op. The RLock (not Lock) matches Put/Get/Delete:
// it guards the db-handle lifecycle, not the contents — RocksDB serialises the
// batch write internally.
func (db *BlockchainDB) CommitBatch(b *Batch) error {
	if db == nil {
		return fmt.Errorf("database is nil")
	}
	if b == nil || b.wb == nil {
		return nil
	}
	defer b.Discard()
	if b.wb.Count() == 0 {
		return nil
	}

	db.mutex.RLock()
	defer db.mutex.RUnlock()

	if db.db == nil {
		return fmt.Errorf("database is closed")
	}

	fault := BatchFaultNone
	if h := batchFaultHook.Load(); h != nil {
		fault = (*h)(b.tag)
	}
	if fault == BatchFaultBeforeWrite {
		return fmt.Errorf("injected batch fault before write (tag %q)", b.tag)
	}

	wo := gorocksdb.NewDefaultWriteOptions()
	defer wo.Destroy()

	if err := db.db.Write(wo, b.wb); err != nil {
		return err
	}
	if fault == BatchFaultAfterWrite {
		return fmt.Errorf("injected batch fault after write (tag %q)", b.tag)
	}
	return nil
}

func (db *BlockchainDB) Put(k []byte, v []byte) error {
	if db == nil {
		return fmt.Errorf("database is nil")
	}
	if len(k) == 0 {
		return errors.New("key cannot be empty")
	}

	// RLock, not Lock: the mutex guards the LIFECYCLE of the db handle (Close
	// nil-ing db.db under the write lock, DB-H4), not the database contents —
	// RocksDB is internally thread-safe for concurrent Put/Get/Delete. Taking
	// the exclusive lock here serialized every DB operation in the process
	// behind every write: during sync catch-up the incoming "bx" transaction
	// stream (hundreds of Puts per second) starved the block-apply goroutine's
	// thousands of reads (Go's RWMutex is writer-preferring), slowing block
	// application ~60x until the receive loops stopped.
	db.mutex.RLock()
	defer db.mutex.RUnlock()

	if db.db == nil {
		return fmt.Errorf("database is closed")
	}

	wo := gorocksdb.NewDefaultWriteOptions()
	defer wo.Destroy()

	// Make a copy of the value to ensure it's not modified after the Put
	valueCopy := make([]byte, len(v))
	copy(valueCopy, v)

	err := db.db.Put(wo, k, valueCopy)
	if err != nil {
		return fmt.Errorf("failed to put key-value pair: %w", err)
	}
	return nil
}

func (db *BlockchainDB) LoadAllKeys(prefix []byte) ([][]byte, error) {
	if db == nil {
		return nil, fmt.Errorf("database is nil")
	}
	if len(prefix) == 0 {
		return nil, errors.New("prefix cannot be empty")
	}
	db.mutex.RLock()
	defer db.mutex.RUnlock()

	if db.db == nil {
		return nil, fmt.Errorf("database is closed")
	}

	ro := gorocksdb.NewDefaultReadOptions()
	defer ro.Destroy()

	iter := db.db.NewIterator(ro)
	defer iter.Close()

	keys := [][]byte{}
	for iter.Seek(prefix); iter.ValidForPrefix(prefix); iter.Next() {
		key := make([]byte, len(iter.Key().Data()))
		copy(key, iter.Key().Data())
		keys = append(keys, key)
	}

	if err := iter.Err(); err != nil {
		return nil, err
	}
	return keys, nil
}

// KeysAfter returns at most limit keys under prefix that sort strictly after
// after (from the first key when after is empty), in order. Callers walk a
// large prefix page by page, holding one page in memory, and may change the
// database between pages.
func (db *BlockchainDB) KeysAfter(prefix, after []byte, limit int) ([][]byte, error) {
	if db == nil {
		return nil, fmt.Errorf("database is nil")
	}
	if len(prefix) == 0 {
		return nil, errors.New("prefix cannot be empty")
	}
	db.mutex.RLock()
	defer db.mutex.RUnlock()
	if db.db == nil {
		return nil, fmt.Errorf("database is closed")
	}
	ro := gorocksdb.NewDefaultReadOptions()
	defer ro.Destroy()
	iter := db.db.NewIterator(ro)
	defer iter.Close()
	start := prefix
	if len(after) > 0 {
		start = after
	}
	keys := [][]byte{}
	for iter.Seek(start); iter.ValidForPrefix(prefix) && len(keys) < limit; iter.Next() {
		k := iter.Key().Data()
		if len(after) > 0 && string(k) == string(after) {
			continue
		}
		keys = append(keys, append([]byte(nil), k...))
	}
	if err := iter.Err(); err != nil {
		return nil, err
	}
	return keys, nil
}

// KeysDescending returns at most limit keys k under prefix with
// floor <= k < before, largest first; a nil before starts at the last key
// under prefix. Nothing below floor is returned. Callers walk a large prefix
// backwards a page at a time, passing the last key returned as before.
func (db *BlockchainDB) KeysDescending(prefix, floor, before []byte, limit int) ([][]byte, error) {
	if db == nil {
		return nil, fmt.Errorf("database is nil")
	}
	if len(prefix) == 0 {
		return nil, errors.New("prefix cannot be empty")
	}
	db.mutex.RLock()
	defer db.mutex.RUnlock()
	if db.db == nil {
		return nil, fmt.Errorf("database is closed")
	}
	ro := gorocksdb.NewDefaultReadOptions()
	defer ro.Destroy()
	iter := db.db.NewIterator(ro)
	defer iter.Close()
	switch end := prefixEnd(prefix); {
	case before != nil:
		iter.SeekForPrev(before)
	case end != nil:
		iter.SeekForPrev(end)
	default:
		iter.SeekToLast()
	}
	keys := [][]byte{}
	for ; iter.Valid() && len(keys) < limit; iter.Prev() {
		k := iter.Key().Data()
		if before != nil && bytes.Compare(k, before) >= 0 {
			continue // SeekForPrev lands on before itself
		}
		if !bytes.HasPrefix(k, prefix) {
			if bytes.Compare(k, prefix) > 0 {
				continue // the key just past the prefix
			}
			break
		}
		if bytes.Compare(k, floor) < 0 {
			break
		}
		keys = append(keys, append([]byte(nil), k...))
	}
	if err := iter.Err(); err != nil {
		return nil, err
	}
	return keys, nil
}

// prefixEnd is the first key after every key under prefix, nil when there is
// none (a prefix of 0xff bytes).
func prefixEnd(prefix []byte) []byte {
	end := append([]byte(nil), prefix...)
	for i := len(end) - 1; i >= 0; i-- {
		if end[i] < 0xff {
			end[i]++
			return end[:i+1]
		}
	}
	return nil
}

func (db *BlockchainDB) LoadAll(prefix []byte) ([][]byte, error) {
	if db == nil {
		return nil, fmt.Errorf("database is nil")
	}
	if len(prefix) == 0 {
		return nil, errors.New("prefix cannot be empty")
	}
	db.mutex.RLock()
	defer db.mutex.RUnlock()

	if db.db == nil {
		return nil, fmt.Errorf("database is closed")
	}

	ro := gorocksdb.NewDefaultReadOptions()
	defer ro.Destroy()

	iter := db.db.NewIterator(ro)
	defer iter.Close()

	values := [][]byte{}
	for iter.Seek(prefix); iter.ValidForPrefix(prefix); iter.Next() {
		value := make([]byte, len(iter.Value().Data()))
		copy(value, iter.Value().Data())
		values = append(values, value)
	}

	if err := iter.Err(); err != nil {
		return nil, err
	}
	return values, nil
}

func (d *BlockchainDB) Get(key []byte) ([]byte, error) {
	if d == nil {
		return nil, fmt.Errorf("database is nil")
	}
	if injectedReadFault(key) {
		return nil, ErrInjectedReadFault
	}

	d.mutex.RLock()
	defer d.mutex.RUnlock()

	if d.db == nil {
		return nil, fmt.Errorf("database is closed")
	}

	ro := gorocksdb.NewDefaultReadOptions()
	defer ro.Destroy()

	value, err := d.db.Get(ro, key)
	if err != nil {
		return nil, err
	}
	defer value.Free()

	if !value.Exists() {
		return nil, fmt.Errorf("key not found")
	}

	// Make a copy of the data to ensure it's not modified after the Get
	data := make([]byte, len(value.Data()))
	copy(data, value.Data())
	return data, nil
}

// GetOptional reads key and tells an absent key (found false, nil error) from a
// failed read (error). A stored empty value is present: (empty, true, nil).
func (d *BlockchainDB) GetOptional(key []byte) (value []byte, found bool, err error) {
	if d == nil {
		return nil, false, fmt.Errorf("database is nil")
	}
	if injectedReadFault(key) {
		return nil, false, ErrInjectedReadFault
	}

	d.mutex.RLock()
	defer d.mutex.RUnlock()

	if d.db == nil {
		return nil, false, fmt.Errorf("database is closed")
	}

	ro := gorocksdb.NewDefaultReadOptions()
	defer ro.Destroy()

	v, err := d.db.Get(ro, key)
	if err != nil {
		return nil, false, err
	}
	defer v.Free()

	if !v.Exists() {
		return nil, false, nil
	}
	data := make([]byte, len(v.Data()))
	copy(data, v.Data())
	return data, true, nil
}

func (db *BlockchainDB) IsKey(key []byte) (bool, error) {
	if db == nil {
		return false, fmt.Errorf("database is nil")
	}
	if len(key) == 0 {
		return false, errors.New("key cannot be empty")
	}
	db.mutex.RLock()
	defer db.mutex.RUnlock()
	if db.db == nil {
		return false, fmt.Errorf("database is closed")
	}
	ro := gorocksdb.NewDefaultReadOptions()
	defer ro.Destroy()
	// GetPinned, not Get: an existence check must not copy the value into Go
	// memory. Snapshot values here run to megabytes, and this is called in a loop
	// over heights.
	value, err := db.db.GetPinned(ro, key)
	if err != nil {
		return false, err
	}
	defer value.Destroy()
	return value.Exists(), nil
}

func (db *BlockchainDB) Delete(key []byte) error {
	if db == nil {
		return fmt.Errorf("database is nil")
	}
	if len(key) == 0 {
		return errors.New("key cannot be empty")
	}
	// RLock for the same reason as Put: the mutex only protects the handle
	// against Close/Init, and RocksDB deletes are thread-safe. (The DB-H5 fix
	// this line carried was the missing closed-DB guard below, which stays.)
	db.mutex.RLock()
	defer db.mutex.RUnlock()
	if db.db == nil { // DB-H5: guard closed DB (was missing)
		return fmt.Errorf("database is closed")
	}
	wo := gorocksdb.NewDefaultWriteOptions()
	defer wo.Destroy()
	return db.db.Delete(wo, key)
}

// KeyAtOrBefore finds the last matching key at or below upper with one seek.
func (db *BlockchainDB) KeyAtOrBefore(prefix, upper []byte) ([]byte, error) {
	if db == nil {
		return nil, errors.New("database is nil")
	}
	db.mutex.RLock()
	defer db.mutex.RUnlock()
	if db.db == nil {
		return nil, errors.New("database is closed")
	}
	ro := gorocksdb.NewDefaultReadOptions()
	defer ro.Destroy()
	it := db.db.NewIterator(ro)
	defer it.Close()
	it.SeekForPrev(upper)
	if !it.ValidForPrefix(prefix) {
		return nil, it.Err()
	}
	return append([]byte(nil), it.Key().Data()...), it.Err()
}
