package services

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Kept suffix (audit 2026-12-04 H2, step 4).
//
// A fork rewind deletes our blocks above the fork point before the branch it
// makes room for has been downloaded, let alone applied. The pre-rewind gate
// (syncService.verifyCompetingBlock) admits only an authentic, eligible fork
// block on a branch that is longer than ours (or better at equal height), but
// "longer" is shown by headers alone: the peer may still fail to deliver the
// transactions, or the branch may fail full validation further up. So the
// removed blocks are kept under common.KeptSuffixDBPrefix, and if the adopted
// branch stops advancing - our height does not grow along it for
// ForkAdoptionWindow - before it passes the old height, they are re-applied on
// top of the fork point with full validation: the old chain comes back. The
// clock is progress, not wall time since the rewind, so a deep branch whose
// transactions take long to fetch is never cut off while it keeps arriving,
// and the window is re-armed when the node starts (a node that was down
// cannot judge whether the branch stalled).
//
// The record is node-local and written before anything is deleted, in one
// batch with the blocks it names; a fork rewind whose record cannot be
// written is refused (FORKCHOICE-01). Every rewind below the record's fork point
// first extends the record downwards (the blocks between are still the old
// chain's), so a deeper rewind - another fork, the startup consistency check -
// never strands it, unless that record's old tip is already behind our chain
// (it is dropped) or the fork's common ancestor lies more than
// common.MaxForkRewindDepth below the old tip (the rewind is refused). The
// restore is idempotent: it rewinds to the fork point and re-applies, and
// clears the record last, so a crash mid-restore restarts it on the next round.

// ForkAdoptionWindow is how long an adopted branch may go without advancing
// before the kept blocks are re-applied.
var ForkAdoptionWindow = 5 * time.Minute

// ForkAdoption describes the branch a fork rewind makes room for.
type ForkAdoption struct {
	// Required is the height the adopted branch must reach: one above our
	// old tip for a longer branch, our old tip for a better one at equal
	// height.
	Required int64
	// ForkBlock is the hash of the adopted branch's first block, at
	// ForkHeight. Progress counts only while our chain holds it there; after
	// a restore of a branch that never advanced the node refuses it
	// (IsAbandonedFork).
	ForkBlock  []byte
	ForkHeight int64
}

type keptSuffixMeta struct {
	ForkParent int64
	ParentHash []byte
	OldTip     int64
	Required   int64
	ForkBlock  []byte
	ForkHeight int64
	// Progress is the highest height reached along the adopted branch,
	// ProgressAt (unix seconds) when it was reached or the window re-armed.
	Progress   int64
	ProgressAt int64
	// Advanced records that at least one block of the adopted branch was
	// applied: a branch that was being delivered is not refused after a
	// restore.
	Advanced bool
	// LocalFault records that a re-application stopped on this node's own
	// storage fault: the retry waits a window and does not judge the branch
	// again (fix round 2, A).
	LocalFault bool
}

const keptMetaLen = 8 + common.HashLength + 8 + 8 + common.HashLength + 8 + 8 + 8 + 1

func keptMetaKey() []byte {
	return append(common.KeptSuffixDBPrefix[:], []byte("META")...)
}

func keptBlockKey(h int64) []byte {
	return append(common.KeptSuffixDBPrefix[:], common.GetByteInt64(h)...)
}

func (m keptSuffixMeta) marshal() []byte {
	b := make([]byte, 0, keptMetaLen)
	b = append(b, common.GetByteInt64(m.ForkParent)...)
	b = append(b, fixedHash(m.ParentHash)...)
	b = append(b, common.GetByteInt64(m.OldTip)...)
	b = append(b, common.GetByteInt64(m.Required)...)
	b = append(b, fixedHash(m.ForkBlock)...)
	b = append(b, common.GetByteInt64(m.ForkHeight)...)
	b = append(b, common.GetByteInt64(m.Progress)...)
	b = append(b, common.GetByteInt64(m.ProgressAt)...)
	flags := byte(0) // bit 0 Advanced, bit 1 LocalFault
	if m.Advanced {
		flags |= 1
	}
	if m.LocalFault {
		flags |= 2
	}
	return append(b, flags)
}

func fixedHash(h []byte) []byte {
	out := make([]byte, common.HashLength)
	copy(out, h)
	return out
}

func unmarshalKeptMeta(b []byte) (keptSuffixMeta, error) {
	if len(b) != keptMetaLen {
		return keptSuffixMeta{}, fmt.Errorf("kept-suffix record has %d bytes, want %d", len(b), keptMetaLen)
	}
	i64 := func(o int) int64 { return common.GetInt64FromByte(b[o : o+8]) }
	m := keptSuffixMeta{ForkParent: i64(0)}
	o := 8
	m.ParentHash = append([]byte{}, b[o:o+common.HashLength]...)
	o += common.HashLength
	m.OldTip, m.Required = i64(o), i64(o+8)
	o += 16
	m.ForkBlock = append([]byte{}, b[o:o+common.HashLength]...)
	o += common.HashLength
	m.ForkHeight, m.Progress, m.ProgressAt = i64(o), i64(o+8), i64(o+16)
	m.Advanced, m.LocalFault = b[o+24]&1 != 0, b[o+24]&2 != 0
	return m, nil
}

// loadKeptMeta reads the kept-suffix record. A failed read is an error
// (DEVNET-02), never "no record": a fork rewind that took it for none wrote a
// new record over the one naming our original chain. A record that does not
// decode is dropped.
func loadKeptMeta() (keptSuffixMeta, bool, error) {
	b, found, err := database.MainDB.GetOptional(keptMetaKey())
	if err != nil {
		return keptSuffixMeta{}, false, fmt.Errorf("cannot read the kept-suffix record: %w", err)
	}
	if !found || len(b) == 0 {
		return keptSuffixMeta{}, false, nil
	}
	m, err := unmarshalKeptMeta(b)
	if err != nil {
		logger.GetLogger().Println(err, "- dropping it")
		clearKeptSuffix()
		return keptSuffixMeta{}, false, nil
	}
	return m, true, nil
}

// loadKeptMetaOrLog is loadKeptMeta for the callers that only act on a
// record they could read: a failed read is logged and acts on nothing.
func loadKeptMetaOrLog() (keptSuffixMeta, bool) {
	m, ok, err := loadKeptMeta()
	if err != nil {
		logger.GetLogger().Println("LOCAL STORAGE FAULT:", err)
	}
	return m, ok
}

// HasKeptSuffix reports whether a fork rewind's removed blocks are being kept.
func HasKeptSuffix() bool {
	_, ok := loadKeptMetaOrLog()
	return ok
}

// KeptSuffixOldTip returns the old tip of the live kept-suffix record.
// The bool is false when there is no record, or the record cannot be read.
func KeptSuffixOldTip() (int64, bool) {
	m, ok, err := loadKeptMeta()
	if err != nil || !ok {
		return 0, false
	}
	return m.OldTip, true
}

// errForkBelowKeptTip refuses a fork rewind whose common ancestor lies more
// than MaxForkRewindDepth below the live kept record's old tip. Nothing has
// been touched. It is not a storage fault.
var errForkBelowKeptTip = errors.New("fork rewind refused")

// keptSuffixBatchTag labels storeKept's batch for the test fault hook.
const keptSuffixBatchTag = "kept-suffix"

// storeKept writes the blocks (from, to] of our chain and the record in one
// batch: a record never names blocks that are not stored.
func storeKept(from, to int64, m keptSuffixMeta) error {
	b := database.NewBatch()
	b.SetTag(keptSuffixBatchTag)
	for h := from + 1; h <= to; h++ {
		bl, err := blocks.LoadBlock(h)
		if err != nil {
			return fmt.Errorf("cannot keep block %d: %w", h, err)
		}
		b.Put(keptBlockKey(h), bl.GetBytes())
	}
	b.Put(keptMetaKey(), m.marshal())
	return database.MainDB.CommitBatch(b)
}

// clearKeptSuffix drops the kept suffix (restored or no longer needed) and
// with it the production hold of the fork rewind that made it (AUD5-3A-4).
func clearKeptSuffix() {
	clearProductionHold()
	keys, err := database.MainDB.LoadAllKeys(common.KeptSuffixDBPrefix[:])
	if err != nil {
		logger.GetLogger().Println("cannot list the kept suffix:", err)
		return
	}
	b := database.NewBatch()
	for _, k := range keys {
		b.Delete(k)
	}
	if err := database.MainDB.CommitBatch(b); err != nil {
		logger.GetLogger().Println("cannot clear the kept suffix:", err)
	}
}

// keepSuffixBeforeRewind runs inside a rewind to target, before anything is
// deleted. With a record present it extends the record down to target when
// the rewind goes below its fork point, and a fork rewind (adopt != nil)
// re-targets it at the newly adopted branch: the old tip, and so the height to
// pass, stay those of our original chain. A record whose old tip our chain
// has already passed is cleared first, and this rewind then continues as if
// there were none. A fork rewind whose common ancestor, adopt.ForkHeight-1,
// lies more than common.MaxForkRewindDepth below the record's old tip is
// refused. Without a record, a fork rewind starts one keeping every block
// above target.
//
// A fork rewind whose record cannot be written is refused (the error; H2,
// FORKCHOICE-01): the old branch would be gone at the next fault or restart.
// The record stays as it was. So is one whose record cannot be read
// (DEVNET-02): it would write a new record over the one naming our original
// chain. A rewind that adopts nothing drops the record and goes on - refusing
// it could strand the node; one that cannot read the record goes on without
// extending it, for the same reason: it is the reset after a failed block,
// which stops the node when refused, or start-up's, which would not start.
func keepSuffixBeforeRewind(target int64, adopt *ForkAdoption) error {
	parentHash, err := blocks.LoadHashOfBlock(target)
	if err != nil {
		if adopt != nil {
			return fmt.Errorf("cannot read block %d's hash: %w", target, err)
		}
		logger.GetLogger().Printf("WARNING: cannot read the hash of block %d: %v - rewinding without extending a kept suffix", target, err)
		return nil
	}
	now := time.Now().Unix()
	m, ok, err := loadKeptMeta()
	if err != nil {
		if adopt != nil {
			return err
		}
		logger.GetLogger().Println("WARNING:", err, "- rewinding to", target, "without extending it")
		return nil
	}
	if ok {
		// A chain that has passed the record's old tip will not bring those
		// blocks back. Drop the record and go on as if it had never been there.
		tip, terr := blocks.LastHeightStoredInBlocks()
		if terr != nil {
			if adopt != nil {
				return fmt.Errorf("cannot find our tip: %w", terr)
			}
			logger.GetLogger().Printf("WARNING: cannot read our tip: %v - rewinding without clearing a kept suffix", terr)
		} else if tip > m.OldTip {
			logger.GetLogger().Printf("kept suffix from old tip %d is behind our tip %d - dropping it", m.OldTip, tip)
			clearKeptSuffix()
			ok = false
		}
	}
	if ok {
		if adopt != nil {
			ancestor := adopt.ForkHeight - 1
			if m.OldTip-ancestor > common.MaxForkRewindDepth {
				logger.GetLogger().Printf("fork rewind refused: the common ancestor %d lies more than %d blocks below the kept suffix's old tip %d",
					ancestor, common.MaxForkRewindDepth, m.OldTip)
				return fmt.Errorf("%w: the common ancestor %d lies more than %d blocks below the kept suffix's old tip %d",
					errForkBelowKeptTip, ancestor, common.MaxForkRewindDepth, m.OldTip)
			}
		}
		from := m.ForkParent
		if target < from {
			m.ForkParent, m.ParentHash = target, parentHash
		}
		if adopt != nil {
			m.Required = max(m.Required, adopt.Required)
			m.ForkBlock, m.ForkHeight = adopt.ForkBlock, adopt.ForkHeight
			m.Progress, m.ProgressAt, m.Advanced, m.LocalFault = target, now, false, false
		} else if target >= from {
			return nil
		}
		if err := storeKept(target, from, m); err != nil {
			if adopt != nil {
				return fmt.Errorf("cannot re-target the kept suffix at %d: %w", target, err)
			}
			logger.GetLogger().Println("cannot extend the kept suffix down to", target, ":", err, "- dropping it")
			clearKeptSuffix()
		}
		return nil
	}
	if adopt == nil {
		return nil
	}
	tip, err := blocks.LastHeightStoredInBlocks()
	if err != nil {
		return fmt.Errorf("cannot find our tip: %w", err)
	}
	if tip <= target {
		return nil
	}
	m = keptSuffixMeta{
		ForkParent: target,
		ParentHash: parentHash,
		OldTip:     tip,
		Required:   adopt.Required,
		ForkBlock:  adopt.ForkBlock,
		ForkHeight: adopt.ForkHeight,
		Progress:   target,
		ProgressAt: now,
	}
	if err := storeKept(target, tip, m); err != nil {
		// A commit that failed after writing could have left a record of
		// a rewind that does not happen: drop whatever landed.
		clearKeptSuffix()
		return fmt.Errorf("cannot keep blocks %d..%d: %w", target+1, tip, err)
	}
	keptArmed.Store(true)
	logger.GetLogger().Printf("kept blocks %d..%d: re-applied if the adopted branch stops advancing for %s before it reaches %d",
		target+1, tip, ForkAdoptionWindow, adopt.Required)
	return nil
}

// RewindForFork rewinds to forkParent to adopt a branch that passed the
// pre-rewind gate, keeping the removed blocks (see above). It reports
// whether the node now stands at the fork point. A refused rewind touched
// nothing (the state is intact, nothing stops - AUD5-3A-4): the caller
// abandons the fork. A rewind that went through holds own production until
// the adopted branch reaches the height it must pass (productionHold.go).
func RewindForFork(forkParent int64, adopt ForkAdoption) bool {
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()
	if resetAccountsAndBlocksSyncLocked(forkParent, &adopt) != resetDone {
		logger.GetLogger().Printf("the fork rewind to %d was not done - not adopting the branch", forkParent)
		return false
	}
	required := adopt.Required
	if m, ok := loadKeptMetaOrLog(); ok {
		required = m.Required
	}
	startProductionHold(required, time.Now())
	return true
}

var (
	abandonedForksMutex sync.Mutex
	abandonedForks      = map[[common.HashLength]byte]time.Time{}
)

const (
	maxAbandonedForks = 64
	// abandonedForkMemory is how long a branch given up on stays refused: long
	// enough that one shown but never delivered cannot rewind the node over
	// and over, short enough that a genuine branch that was merely slow to
	// arrive is taken once the network has moved on along it.
	abandonedForkMemory = time.Hour
)

func markAbandonedFork(hash []byte) {
	var k [common.HashLength]byte
	copy(k[:], hash)
	abandonedForksMutex.Lock()
	defer abandonedForksMutex.Unlock()
	now := time.Now()
	for h, at := range abandonedForks {
		if now.Sub(at) > abandonedForkMemory {
			delete(abandonedForks, h)
		}
	}
	if _, known := abandonedForks[k]; !known && len(abandonedForks) >= maxAbandonedForks {
		var oldest [common.HashLength]byte
		var earliest time.Time
		for h, at := range abandonedForks {
			if earliest.IsZero() || at.Before(earliest) {
				oldest, earliest = h, at
			}
		}
		delete(abandonedForks, oldest)
	}
	abandonedForks[k] = now
}

// IsAbandonedFork reports whether hash is the first block of a branch this
// node adopted and then gave up on within the last abandonedForkMemory,
// because it did not pass the old height in time. The gate refuses it, so a
// branch shown but never delivered cannot rewind the node again and again.
func IsAbandonedFork(hash []byte) bool {
	var k [common.HashLength]byte
	copy(k[:], hash)
	abandonedForksMutex.Lock()
	defer abandonedForksMutex.Unlock()
	at, ok := abandonedForks[k]
	return ok && time.Since(at) <= abandonedForkMemory
}

// RestoreKeptSuffixIfDue settles the kept suffix: dropped once the node has
// reached the height the adopted branch had to pass along that branch, or
// passed our old tip on any, re-applied once the window has run out without
// that. Returns true when it re-applied blocks. Takes common.BlockMutex; the
// caller must not hold it.
//
// The branch is checked (DEVNET-02): after a rewind to the fork point
// another block at the adopted branch's height - neither ours nor the
// adopted one, never compared with ours - used to drop the record at an
// equal height. A chain longer than our old tip beats it whatever the branch.
func RestoreKeptSuffixIfDue(now time.Time) bool {
	if _, ok := loadKeptMetaOrLog(); !ok {
		return false
	}
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()
	m, ok := loadKeptMetaOrLog()
	if !ok {
		return false
	}
	h := common.GetHeight()
	if h > m.OldTip || (h >= m.Required && onAdoptedBranch(m)) {
		logger.GetLogger().Println("the adopted branch reached height", m.Required, "- dropping the kept blocks")
		clearKeptSuffix()
		return false
	}
	// A node that was down cannot tell whether the branch stalled: the
	// window starts again with this process.
	if !keptArmed.Load() {
		keptArmed.Store(true)
		m.Progress, m.ProgressAt = h, now.Unix()
		saveKeptMeta(m)
		return false
	}
	if h > m.Progress && onAdoptedBranch(m) {
		m.Progress, m.ProgressAt, m.Advanced = h, now.Unix(), true
		saveKeptMeta(m)
		return false
	}
	if now.Unix()-m.ProgressAt < int64(ForkAdoptionWindow/time.Second) {
		return false
	}
	return restoreKeptSuffixLocked(m, now)
}

// IsLeftBranchBlock reports whether hash is the block a live fork rewind
// removed at height - the first block of the branch the node left - while the
// rewind's adoption is pending (the kept record stands). A sync batch offering
// it back is refused (SYNC-LB1): on 2026-12-15 every node but one held branch
// B and one node a longer branch A; each fork rewind toward A left the node at
// the fork point, and the next batch of a B peer - which had rewound the same
// way and fetched B back from us - re-applied B before A's blocks arrived, so
// the network turned in a loop at the fork point for hours. The left branch
// comes back only through the record itself: when the adopted branch stops
// advancing for ForkAdoptionWindow (RestoreKeptSuffixIfDue). A record or
// block that cannot be read refuses nothing.
func IsLeftBranchBlock(height int64, hash []byte) bool {
	m, ok, err := loadKeptMeta()
	if err != nil || !ok || height != m.ForkHeight || height <= m.ForkParent {
		return false
	}
	raw, found, err := database.MainDB.GetOptional(keptBlockKey(height))
	if err != nil || !found || len(raw) == 0 {
		return false
	}
	bl, err := (&blocks.Block{}).GetFromBytes(raw)
	if err != nil {
		return false
	}
	return bytes.Equal(bl.BlockHash.GetBytes(), hash) && !bytes.Equal(fixedHash(m.ForkBlock), fixedHash(hash))
}

// keptArmed: this process has started the record's progress window (a fork
// rewind it made, or the first look after a start).
var keptArmed atomic.Bool

// onAdoptedBranch: our chain holds the adopted branch's first block.
func onAdoptedBranch(m keptSuffixMeta) bool {
	got, err := blocks.LoadHashOfBlock(m.ForkHeight)
	return err == nil && bytes.Equal(got, fixedHash(m.ForkBlock))
}

func saveKeptMeta(m keptSuffixMeta) {
	if err := database.MainDB.Put(keptMetaKey(), m.marshal()); err != nil {
		logger.GetLogger().Println("cannot update the kept-suffix record:", err)
	}
}

func restoreKeptSuffixLocked(m keptSuffixMeta, now time.Time) bool {
	ourParent, found, err := database.MainDB.GetOptional(append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(m.ForkParent)...))
	if err != nil {
		// This node's storage failed, not the blocks: the record is the only
		// local copy of them, so it stays, and the retry waits one window,
		// as a refused rewind does below.
		if r, ok := loadKeptMetaOrLog(); ok {
			r.ProgressAt, r.LocalFault = now.Unix(), true
			saveKeptMeta(r)
		}
		logger.GetLogger().Printf("WARNING: cannot read the kept blocks' parent %d: %v - keeping them, retrying in %v; check this node's disk and database",
			m.ForkParent, err, ForkAdoptionWindow)
		return false
	}
	if !found || !bytes.Equal(ourParent, m.ParentHash) {
		logger.GetLogger().Println("our chain no longer holds the kept blocks' parent", m.ForkParent, "- dropping them")
		clearKeptSuffix()
		return false
	}
	logger.GetLogger().Printf("the adopted branch stopped below height %d - re-applying our blocks %d..%d",
		m.Required, m.ForkParent+1, m.OldTip)
	// A branch that never delivered a block is refused for a while; one
	// that was being delivered may be the network's, merely slow, and stays
	// adoptable.
	// A retry after a local fault says nothing new about the branch: it was
	// judged by the first attempt.
	if !m.Advanced && !m.LocalFault {
		markAbandonedFork(m.ForkBlock)
	}
	// Back to the fork point; a rewind that lands lower extends the record.
	if resetAccountsAndBlocksSyncLocked(m.ForkParent, nil) != resetDone {
		// Refused before anything was touched (a failed read while choosing
		// the target, no restorable snapshot): this node's fault, not the
		// blocks'. The record is the only local copy of them, so it stays
		// and the retry waits one window (final re-review, Minor 1).
		if r, ok := loadKeptMetaOrLog(); ok {
			r.ProgressAt, r.LocalFault = now.Unix(), true
			saveKeptMeta(r)
		}
		logger.GetLogger().Printf("WARNING: the rewind to the kept blocks' parent %d was refused - keeping them, retrying in %v; check this node's disk and database",
			m.ForkParent, ForkAdoptionWindow)
		return false
	}
	m, ok := loadKeptMetaOrLog()
	if !ok {
		return false
	}
	base := common.GetHeight()
	if base > m.ForkParent || base < 0 {
		logger.GetLogger().Println("cannot rewind to the kept blocks' parent", m.ForkParent, "- dropping them")
		clearKeptSuffix()
		return false
	}
	// One D0 sweep for the whole re-application, at its end (audit
	// 2026-12-04, D0 leak): a later kept block may need a released body.
	var localFault bool
	applied := func() int {
		defer transactionsPool.BeginBlockBatch()()
		n, lf := reapplyKept(base, m.OldTip)
		localFault = lf
		return n
	}()
	if localFault {
		// This node's storage failed, not the blocks: the record is the only
		// local copy of them, so it stays, and the retry waits one
		// ForkAdoptionWindow instead of rewinding and re-applying on every
		// sync loop (fix round 2, A).
		if r, ok := loadKeptMetaOrLog(); ok {
			r.ProgressAt, r.LocalFault = now.Unix(), true
			saveKeptMeta(r)
		}
		logger.GetLogger().Printf("WARNING: re-applying the kept blocks stopped on a local storage fault after %d block(s), height %d - keeping them, retrying in %v; check this node's disk and database",
			applied, common.GetHeight(), ForkAdoptionWindow)
		return applied > 0
	}
	clearKeptSuffix()
	logger.GetLogger().Printf("re-applied %d kept block(s); height %d", applied, common.GetHeight())
	return applied > 0
}

// applyKeptBlock applies one kept block on parent with the sync path's full
// validation and stores it. A variable only so tests can apply blocks of a
// synthetic chain.
var applyKeptBlock = func(bl *blocks.Block, parent blocks.Block) error {
	trie, err := blocks.CheckBaseBlock(*bl, parent, false)
	defer trie.Destroy()
	if err != nil {
		// The base check changes no state (AUD5-3A-4).
		return fmt.Errorf("verification fails: %w: %w", err, blocks.ErrNothingApplied)
	}
	if err := blocks.CheckBlockAndTransferFunds(bl, parent, trie, false); err != nil {
		return err
	}
	return bl.StoreBlock()
}

// reapplyKept applies the kept blocks (base, top] in order, storing the state
// snapshots every NumberOfHashesInBucket blocks and at the end, like sync. A block that fails stops it: the
// state goes back to the last stored one and sync takes over from there.
func reapplyKept(base, top int64) (applied int, localFault bool) {
	parent, found, err := blocks.LoadBlockOptional(base)
	if err != nil || !found {
		logger.GetLogger().Println("cannot load block", base, "to re-apply the kept blocks:", err)
		// A read fault wraps ErrLocalStorage. A confirmed absence, or a
		// block that does not decode, stops the re-application as before.
		return 0, errors.Is(err, blocks.ErrLocalStorage)
	}
	stored := int64(-1) // a height is a persist point at most once
	for h := base + 1; h <= top; h++ {
		raw, ok, err := database.MainDB.GetOptional(keptBlockKey(h))
		if err != nil {
			logger.GetLogger().Println("cannot read kept block", h, ":", err)
			return applied, true
		}
		if !ok || len(raw) == 0 {
			logger.GetLogger().Println("kept block", h, "is missing")
			break
		}
		bl, err := (&blocks.Block{}).GetFromBytes(raw)
		if err != nil || bl.GetHeader().Height != h || !bytes.Equal(bl.GetHeader().PreviousHash.GetBytes(), parent.BlockHash.GetBytes()) {
			logger.GetLogger().Println("kept block", h, "does not decode or does not link:", err)
			break
		}
		if err := applyKeptBlock(&bl, parent); err != nil {
			logger.GetLogger().Println("cannot re-apply kept block", h, ":", err)
			// The failed application may have changed the state: back to
			// the last stored one; a refused reset after a state change
			// stops the node (AUD5-3A-4). A local storage fault is not the
			// block's: the record stays (the caller keeps it).
			if errors.Is(err, blocks.ErrLocalStorage) {
				ResetAfterFailedBlockLocked(parent.GetHeader().Height, err)
				return applied, true
			}
			clearKeptSuffix()
			ResetAfterFailedBlockLocked(parent.GetHeader().Height, err)
			return applied, false
		}
		common.SetHeight(h)
		parent = bl
		applied++
		// Snapshots per bucket, as sync stores them per batch: a failure
		// further up then falls back only this far.
		if int64(applied)%common.NumberOfHashesInBucket == 0 {
			storeStateSnapshots(h)
			stored = h
		}
	}
	if applied > 0 && common.GetHeight() != stored {
		storeStateSnapshots(common.GetHeight())
	}
	return applied, false
}

// storeStateSnapshots makes h a persist point: blocks.StorePersistPoint,
// the native snapshots, then the EVM persist batch carrying the state
// commit marker, LAST; its failure stops the node (stage 2D, R1/R5).
func storeStateSnapshots(h int64) {
	blocks.StorePersistPoint(h)
}
