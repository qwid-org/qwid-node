package services

import (
	"bytes"
	"fmt"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
)

// Kept suffix (audit 2026-12-04 H2, step 4).
//
// A fork rewind deletes our blocks above the fork point before the branch it
// makes room for has been downloaded, let alone applied. The pre-rewind gate
// (syncService.verifyCompetingBlock) admits only an authentic, eligible fork
// block on a branch that is longer than ours (or better at equal height), but
// "longer" is shown by headers alone: the peer may still fail to deliver the
// transactions, or the branch may fail full validation further up. So the
// removed blocks are kept under common.KeptSuffixDBPrefix, and if the node has
// not passed the old height within ForkAdoptionWindow they are re-applied on
// top of the fork point with full validation - the old chain comes back.
//
// The record is node-local and written before anything is deleted, in one
// batch with the blocks it names. Every rewind below the record's fork point
// first extends the record downwards (the blocks between are still the old
// chain's), so a deeper rewind - another fork, the startup consistency check -
// never strands it. The restore is idempotent: it rewinds to the fork point
// and re-applies, and clears the record last, so a crash mid-restore restarts
// it on the next round.

// ForkAdoptionWindow is how long an adopted branch has to pass the height the
// node had before the fork rewind.
var ForkAdoptionWindow = 5 * time.Minute

// ForkAdoption describes the branch a fork rewind makes room for.
type ForkAdoption struct {
	// Required is the height the adopted branch must reach: one above our
	// old tip for a longer branch, our old tip for a better one at equal
	// height.
	Required int64
	// ForkBlock is the hash of the adopted branch's first block. After a
	// restore the node refuses that branch (IsAbandonedFork).
	ForkBlock []byte
}

type keptSuffixMeta struct {
	ForkParent int64
	ParentHash []byte
	OldTip     int64
	Required   int64
	Deadline   int64
	ForkBlock  []byte
}

const keptMetaLen = 8 + common.HashLength + 8 + 8 + 8 + common.HashLength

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
	b = append(b, common.GetByteInt64(m.Deadline)...)
	b = append(b, fixedHash(m.ForkBlock)...)
	return b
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
	m.OldTip, m.Required, m.Deadline = i64(o), i64(o+8), i64(o+16)
	o += 24
	m.ForkBlock = append([]byte{}, b[o:o+common.HashLength]...)
	return m, nil
}

func loadKeptMeta() (keptSuffixMeta, bool) {
	b, err := database.MainDB.Get(keptMetaKey())
	if err != nil || len(b) == 0 {
		return keptSuffixMeta{}, false
	}
	m, err := unmarshalKeptMeta(b)
	if err != nil {
		logger.GetLogger().Println(err, "- dropping it")
		clearKeptSuffix()
		return keptSuffixMeta{}, false
	}
	return m, true
}

// HasKeptSuffix reports whether a fork rewind's removed blocks are being kept.
func HasKeptSuffix() bool {
	_, ok := loadKeptMeta()
	return ok
}

// storeKept writes the blocks (from, to] of our chain and the record in one
// batch: a record never names blocks that are not stored.
func storeKept(from, to int64, m keptSuffixMeta) error {
	b := database.NewBatch()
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

func clearKeptSuffix() {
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
// deleted. With a record present it only extends the record down to target;
// otherwise, for a fork rewind (adopt != nil), it starts one keeping every
// block above target.
func keepSuffixBeforeRewind(target int64, adopt *ForkAdoption) {
	parentHash, err := blocks.LoadHashOfBlock(target)
	if err != nil {
		return
	}
	if m, ok := loadKeptMeta(); ok {
		if target >= m.ForkParent {
			return
		}
		from := m.ForkParent
		m.ForkParent, m.ParentHash = target, parentHash
		if err := storeKept(target, from, m); err != nil {
			logger.GetLogger().Println("cannot extend the kept suffix down to", target, ":", err, "- dropping it")
			clearKeptSuffix()
		}
		return
	}
	if adopt == nil {
		return
	}
	tip, err := blocks.LastHeightStoredInBlocks()
	if err != nil || tip <= target {
		return
	}
	m := keptSuffixMeta{
		ForkParent: target,
		ParentHash: parentHash,
		OldTip:     tip,
		Required:   adopt.Required,
		Deadline:   time.Now().Add(ForkAdoptionWindow).Unix(),
		ForkBlock:  adopt.ForkBlock,
	}
	if err := storeKept(target, tip, m); err != nil {
		// Degrade to the old behaviour rather than abort a rewind whose
		// target state may already be loaded.
		logger.GetLogger().Println("cannot keep blocks", target+1, "..", tip, "before the fork rewind:", err)
		clearKeptSuffix()
		return
	}
	logger.GetLogger().Printf("kept blocks %d..%d: re-applied unless the adopted branch reaches %d within %s",
		target+1, tip, adopt.Required, ForkAdoptionWindow)
}

// RewindForFork rewinds to forkParent to adopt a branch that passed the
// pre-rewind gate, keeping the removed blocks (see above).
func RewindForFork(forkParent int64, adopt ForkAdoption) {
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()
	resetAccountsAndBlocksSyncLocked(forkParent, &adopt)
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
	if len(abandonedForks) >= maxAbandonedForks {
		abandonedForks = map[[common.HashLength]byte]time.Time{}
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
// reached the height the adopted branch had to pass, re-applied once the
// window has run out without that. Returns true when it re-applied blocks.
// Takes common.BlockMutex; the caller must not hold it.
func RestoreKeptSuffixIfDue(now time.Time) bool {
	if _, ok := loadKeptMeta(); !ok {
		return false
	}
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()
	m, ok := loadKeptMeta()
	if !ok {
		return false
	}
	if common.GetHeight() >= m.Required {
		logger.GetLogger().Println("the adopted branch reached height", m.Required, "- dropping the kept blocks")
		clearKeptSuffix()
		return false
	}
	if now.Unix() < m.Deadline {
		return false
	}
	return restoreKeptSuffixLocked(m)
}

func restoreKeptSuffixLocked(m keptSuffixMeta) bool {
	ourParent, err := blocks.LoadHashOfBlock(m.ForkParent)
	if err != nil || !bytes.Equal(ourParent, m.ParentHash) {
		logger.GetLogger().Println("our chain no longer holds the kept blocks' parent", m.ForkParent, "- dropping them")
		clearKeptSuffix()
		return false
	}
	logger.GetLogger().Printf("the adopted branch did not pass height %d in time - re-applying our blocks %d..%d",
		m.OldTip, m.ForkParent+1, m.OldTip)
	markAbandonedFork(m.ForkBlock)
	// Back to the fork point; a rewind that lands lower extends the record.
	resetAccountsAndBlocksSyncLocked(m.ForkParent, nil)
	m, ok := loadKeptMeta()
	if !ok {
		return false
	}
	base := common.GetHeight()
	if base > m.ForkParent || base < 0 {
		logger.GetLogger().Println("cannot rewind to the kept blocks' parent", m.ForkParent, "- dropping them")
		clearKeptSuffix()
		return false
	}
	applied := reapplyKept(base, m.OldTip)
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
		return fmt.Errorf("verification fails: %w", err)
	}
	if err := blocks.CheckBlockAndTransferFunds(bl, parent, trie, false); err != nil {
		return err
	}
	return bl.StoreBlock()
}

// reapplyKept applies the kept blocks (base, top] in order, then stores the
// state snapshots once, like a sync batch. A block that fails stops it: the
// state goes back to the last stored one and sync takes over from there.
func reapplyKept(base, top int64) int {
	parent, err := blocks.LoadBlock(base)
	if err != nil {
		logger.GetLogger().Println("cannot load block", base, "to re-apply the kept blocks:", err)
		return 0
	}
	applied := 0
	for h := base + 1; h <= top; h++ {
		raw, err := database.MainDB.Get(keptBlockKey(h))
		if err != nil || len(raw) == 0 {
			logger.GetLogger().Println("kept block", h, "is missing:", err)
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
			// the last stored one.
			clearKeptSuffix()
			resetAccountsAndBlocksSyncLocked(parent.GetHeader().Height, nil)
			return applied
		}
		common.SetHeight(h)
		parent = bl
		applied++
	}
	if applied > 0 {
		storeStateSnapshots(common.GetHeight())
	}
	return applied
}

// storeStateSnapshots stores the state at h in the order a sync batch does,
// the state commit marker last.
func storeStateSnapshots(h int64) {
	if err := account.StoreAccounts(h); err != nil {
		logger.GetLogger().Println(err)
	}
	if err := blocks.CommitEVMStateIfChanged(h); err != nil {
		logger.GetLogger().Println("cannot store EVM state", err)
	}
	if err := account.StoreStakingAccounts(h); err != nil {
		logger.GetLogger().Println(err)
	}
	if err := account.StoreDexAccounts(h); err != nil {
		logger.GetLogger().Println(err)
	}
	if err := blocks.StoreStateCommit(h); err != nil {
		logger.GetLogger().Println("cannot store state commit marker", err)
	}
}
