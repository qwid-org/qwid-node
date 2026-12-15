package transactionsPool

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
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

// PruneAged drops at most limit main-pool entries whose height aged says no
// block can include any more, releasing their bodies as any drop does
// (POOL-1, POOL-2: the producer filter drops them only on a producer).
// Returns how many it dropped.
// ponytail: walks the pool once per block (no reads); a height index if it shows.
func (tp *TransactionPool) PruneAged(aged func(txHeight int64) bool, limit int) int {
	var drop [][]byte
	tp.rwmutex.RLock()
	for h, tx := range tp.transactions {
		if len(drop) == limit {
			break
		}
		if aged(tx.GetHeight()) {
			drop = append(drop, append([]byte(nil), h[:]...))
		}
	}
	tp.rwmutex.RUnlock()
	for _, h := range drop {
		tp.DropTransactionByHash(h)
	}
	return len(drop)
}

// PruneUncovered drops the entries uncovered names, judging at most limit
// of them a call, and returns how many it dropped (audit 2026-12-15 S7).
// It goes round the pool: the hashes pooled when a round starts are queued
// once and judged in turn, so each is judged within ceil(n/limit) calls -
// a map walk cut at limit could keep meeting the same entries. uncovered
// runs outside the pool's lock (it reads account state).
func (tp *TransactionPool) PruneUncovered(uncovered func(tx transactionsDefinition.Transaction) bool, limit int) int {
	tp.rwmutex.Lock()
	if len(tp.coverQueue) == 0 {
		tp.coverQueue = make([][common.HashLength]byte, 0, len(tp.transactions))
		for h := range tp.transactions {
			tp.coverQueue = append(tp.coverQueue, h)
		}
	}
	var batch []transactionsDefinition.Transaction
	for len(tp.coverQueue) > 0 && len(batch) < limit {
		h := tp.coverQueue[len(tp.coverQueue)-1]
		tp.coverQueue = tp.coverQueue[:len(tp.coverQueue)-1]
		if tx, ok := tp.transactions[h]; ok {
			batch = append(batch, tx)
		}
	}
	if len(tp.coverQueue) == 0 {
		tp.coverQueue = nil // the round's backing array is released
	}
	tp.rwmutex.Unlock()
	dropped := 0
	for _, tx := range batch {
		if uncovered(tx) {
			tp.DropTransactionByHash(tx.Hash.GetBytes())
			dropped++
		}
	}
	return dropped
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
		kept, gone := tp.sweepReleased(h, now)
		if kept {
			keep = append(keep, h)
		}
		if gone {
			deleted++
		}
	}
	tp.rwmutex.Lock()
	for _, h := range keep {
		tp.released[h] = struct{}{}
	}
	// Expired holds whose bodies are not released (still pooled, included,
	// or never stored) are forgotten here; a released one stays recorded
	// until the sweep that deals with its body, so a re-sent block cannot
	// take it again in between.
	for h, rec := range tp.held {
		if _, released := tp.released[h]; !released && !now.Before(rec.until) {
			delete(tp.held, h)
		}
	}
	tp.rwmutex.Unlock()
	return deleted
}

// sweepReleased deals with one released hash for SweepReleasedBodies:
// kept - it stays released for a later sweep; gone - its D0 record was
// deleted. It holds the hash's body stripe throughout (before tp.rwmutex), so
// a provisional body and its mark leave together and a verifying copy
// written meanwhile is never deleted as the provisional body (AUD5-3A-7).
func (tp *TransactionPool) sweepReleased(h [common.HashLength]byte, now time.Time) (kept, gone bool) {
	hb := h[:]
	mu := bodyStripe(hb)
	mu.Lock()
	defer mu.Unlock()
	defer func() {
		if !kept {
			tp.rwmutex.Lock()
			tp.releaseFallbackLocked(h)
			tp.rwmutex.Unlock()
		}
	}()
	// A solicited body inside its window stays released for a later
	// sweep (AUD-FINAL I2): its block may still be applied.
	tp.rwmutex.Lock()
	if sb, ok := tp.solicited[h]; ok {
		if now.Before(sb.until) {
			tp.rwmutex.Unlock()
			return true, false
		}
		delete(tp.solicited, h)
		// A provisional body leaves with its record (AUD5-3A-7), mark and
		// body together under the stripe: it is never pooled or included,
		// and nothing may read it as an ordinary body in between.
		if _, provisional := tp.provisional[h]; provisional {
			tp.rwmutex.Unlock()
			exists, err := database.MainDB.IsKey(append(common.TransactionPoolHashesDBPrefix[:], hb...))
			if err == nil && exists {
				err = transactionsDefinition.RemoveTransactionFromDBbyHash(common.TransactionPoolHashesDBPrefix[:], hb)
			}
			if err != nil {
				logger.GetLogger().Println("sweep provisional body:", err)
				tp.rwmutex.Lock()
				tp.solicited[h] = sb
				tp.rwmutex.Unlock()
				return true, false
			}
			gone = exists
			tp.rwmutex.Lock()
			tp.unmarkLocked(h)
			tp.rwmutex.Unlock()
			return false, gone
		}
	}
	// So is the body of a live block held until its second.
	if rec, ok := tp.held[h]; ok {
		if now.Before(rec.until) {
			tp.rwmutex.Unlock()
			return true, false
		}
		delete(tp.held, h)
	}
	tp.rwmutex.Unlock()
	if _, included := IncludedTxHeight(hb); included ||
		transactionsDefinition.CheckFromDBPoolTx(common.TransactionDBPrefix[:], hb) ||
		PoolTxEscrow.HasTransaction(hb) || PoolTxMultiSign.HasTransaction(hb) {
		return false, false
	}
	tp.rwmutex.Lock()
	defer tp.rwmutex.Unlock()
	if _, pooled := tp.transactions[h]; pooled {
		return false, false
	}
	exists, err := database.MainDB.IsKey(append(common.TransactionPoolHashesDBPrefix[:], hb...))
	if err != nil {
		return true, false
	}
	if exists {
		if err := transactionsDefinition.RemoveTransactionFromDBbyHash(common.TransactionPoolHashesDBPrefix[:], hb); err != nil {
			logger.GetLogger().Println("sweep released pool body:", err)
			return true, false
		} else {
			gone = true
		}
	}
	return false, gone
}

// maxHeldBodies bounds the held-block bookkeeping: a few blocks' hashes. A
// hold is recorded before the block's signature is checked (only its hash
// list is validated), so anyone can ask for one; beyond the bound a new hold
// is not recorded, which leaves its bodies to the sweep as before (the block
// then recovers them through st).
func maxHeldBodies() int { return 4 * int(common.MaxTransactionsPerBlock) }

// heldBodyMaxLifetime bounds how long holds keep one body from the sweep,
// counted from its FIRST hold, however many blocks list it.
const heldBodyMaxLifetime = 2 * time.Minute

// heldBody is a hold record: when the hash was first held, and until when
// the sweep keeps its body.
type heldBody struct {
	first, until time.Time
}

// HoldBodies keeps the D0 bodies of hashes - those of a live block held
// until its second (nonceService's liveAdoption) - from the sweep until
// until, even if the pool releases them meanwhile (stage 2C final, item 9:
// an eviction and a periodic sweep during the hold left the block unable to
// apply at its second). The caller validates the block's hash list first
// (blocks.ValidateBlockTxHashes); a list longer than MaxTransactionsPerBlock
// is refused here too. A record keeps the time of its FIRST hold (now, when
// it is created); a later hold of the same hash - the next honest block
// lists a transaction a held block that never applied listed - may move its
// deadline forward, never past first hold + heldBodyMaxLifetime, an expired
// record not yet swept included (carry-over, fix round 1). A record leaves
// only at a sweep, which deals with its body first, so re-sending blocks
// keeps a body at most heldBodyMaxLifetime plus one sweep interval. A hash
// already recorded does not count against the bound. It reports whether
// every listed hash is protected until until.
func (tp *TransactionPool) HoldBodies(hashes []common.Hash, now, until time.Time) bool {
	if tp.typePool != 0 || len(hashes) > int(common.MaxTransactionsPerBlock) {
		return false
	}
	tp.rwmutex.Lock()
	defer tp.rwmutex.Unlock()
	fresh := make(map[[common.HashLength]byte]struct{}, len(hashes))
	for _, h := range hashes {
		k := [common.HashLength]byte(h)
		if _, held := tp.held[k]; !held {
			fresh[k] = struct{}{}
		}
	}
	if len(tp.held)+len(fresh) > maxHeldBodies() {
		return false
	}
	protected := true
	for _, h := range hashes {
		k := [common.HashLength]byte(h)
		rec, held := tp.held[k]
		if !held {
			rec.first = now
		}
		u := minTime(until, rec.first.Add(heldBodyMaxLifetime))
		if u.After(rec.until) {
			rec.until = u
		}
		tp.held[k] = rec
		if rec.until.Before(until) {
			protected = false
		}
	}
	return protected
}

// HeldCount is how many held bodies are recorded.
func (tp *TransactionPool) HeldCount() int {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	return len(tp.held)
}

// IsFull reports whether the pool holds as many entries as it may: one more
// evicts (main pool) or is refused (escrow, multisig). NP-H9: the admission
// guard used to test "more than the capacity", which the pool never reaches.
func (tp *TransactionPool) IsFull() bool {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	return tp.priorityQueue.Len() >= tp.maxTransactions
}

// KeepBody withdraws a release: the body under hash is not the pool's to
// delete (D0 held it before this admission). A solicited body keeps its
// release (stage 2C task 9): what makes it permanent is inclusion or a pool
// that holds it, which the sweep checks - an admission the pool evicted at
// once is neither, and withdrawing the release left the body for good.
func (tp *TransactionPool) KeepBody(hash []byte) {
	h := [common.HashLength]byte{}
	copy(h[:], hash)
	tp.rwmutex.Lock()
	if _, solicited := tp.solicited[h]; !solicited {
		delete(tp.released, h)
	}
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

// solicitedBody is the sweep's window for a solicited body: kept until
// until, which renewals move forward but never past deadline - when the body
// was first STORED plus common.MaxSolicitedBodyLifetime. fromSlot records
// that it was stored as the answer to a fallback slot's header (slot is
// that slot's source IP) and nothing else has claimed it since: only such a
// body has its window ended when that slot is replaced (EndSolicitedWindows).
type solicitedBody struct {
	until, deadline time.Time
	slot            [4]byte
	fromSlot        bool
}

// Fallback bodies are charged to the delegated account that produced the
// header listing them (R4-NETWORK-01): at most one maximal block's bodies
// each (FallbackPayerBytes), at most MaxActiveStakingNodes accounts' worth.
//
// fallbackTxOverheadBytes bounds a transaction's encoding without its
// signature body and without the bytes MinGasUsage prices (OptData, the
// key): TxParam with an approval hash, every optional TxData field, 255
// multisig signers, the fixed fields, the contract address and the length
// headers (TestFallbackCeilingCoversMaximalTransaction).
const fallbackTxOverheadBytes = 6414

// FallbackPayerBytes is one maximal block's bodies at the schemes in force:
// MaxTransactionsPerBlock transactions of the overhead, the flag and the
// longer signature, plus the bytes the block gas left after their 30,000
// gas floor can price at 100 gas a byte (0 at the compiled constants).
func FallbackPayerBytes() int {
	n := int(common.MaxTransactionsPerBlock)
	priced := max(0, int(common.MaxGasUsagePerBlock)-n*30_000) / 100
	return n*(fallbackTxOverheadBytes+1+max(common.SignatureLength(), common.SignatureLength2())) + priced
}

func fallbackTotalBytes() int { return account.MaxActiveStakingNodes * FallbackPayerBytes() }

// The verified run's bx bodies are charged the same way (NETWORK-02), to
// the delegated account whose verified run header lists them, on a tally of
// their own: at most RunPayerBytes() each - one sync batch of maximal blocks,
// since a lone validator produces every block of a batch. A hash holds one
// charge, of one kind: a body is never charged twice.
//
// RunPayerBytes is (NumberOfHashesInBucket+1) x FallbackPayerBytes() =
// 21 x 35,405,000 = 743,505,000 at the default schemes. A variable for tests.
var RunPayerBytes = func() int { return int(common.NumberOfHashesInBucket+1) * FallbackPayerBytes() }

// The run's tally holds at most runSharedBatches x RunPayerBytes() in all
// (it held MaxActiveStakingNodes times that, 95.2 GB, before), plus one
// batch more - the floor - for bodies a configured server's batch lists
// (the batch server is tcpip.IsConfiguredSource: WHITELIST_IP, a CLI peer,
// our own address): runTotalBytes(), 2,974,020,000 at the default schemes.
// Any 3 eligible producers' runs can fill the shared part; one batch from
// our tip served by a configured peer still fits beside them. The
// provisional marks of the run follow the same pattern (ProvisionalRunShare).
const runSharedBatches = 3

func runTotalBytes() int { return (runSharedBatches + 1) * RunPayerBytes() }

// runTotalCap is the run tally's bound for a charge: the shared part, or
// with floor (a configured server's batch) the whole.
func runTotalCap(floor bool) int {
	if floor {
		return runTotalBytes()
	}
	return runSharedBatches * RunPayerBytes()
}

// RunRoomShort reports whether the run's tally has room for no more than
// one maximal block's bodies (RunPayerBytes / its blocks) - for a configured
// server's batch (floor) in the whole bound, else in the shared part. The
// sync handler then fetches the header above our tip through its server's
// fallback slot instead (NETWORK-02), so runs that fill the run's room
// cannot hold our height.
func (tp *TransactionPool) RunRoomShort(floor bool) bool {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	return runTotalCap(floor)-tp.runTotal <= RunPayerBytes()/int(common.NumberOfHashesInBucket+1)
}

// blockBodyBytes is the body bytes of one maximal block, the amount
// RunRoomShort compares with the run's remaining room. A run allowance
// smaller than a batch (a test) still counts as one byte, so a payer
// already at its cap is short.
func blockBodyBytes() int {
	n := RunPayerBytes() / int(common.NumberOfHashesInBucket+1)
	if n < 1 {
		return 1
	}
	return n
}

// PayerRoomShort reports whether payer cannot take the bodies of one
// maximal block on the tally storeChargedBody would charge: the verified
// run when run is set, otherwise the fallback slots. For the run the block
// is blockBodyBytes, and a free provisional mark is required too, because a
// provisional body is passed over without one. For a slot the block is
// FallbackPayerBytes, that payer's whole allowance. floor is a configured
// server's batch (the run's mark bound).
func (tp *TransactionPool) PayerRoomShort(payer int, run, floor bool) bool {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	by, _, payerCap, _ := tp.tallyLocked(run, floor)
	need := blockBodyBytes()
	if !run {
		need = FallbackPayerBytes()
	}
	if by[payer]+need > payerCap {
		return true
	}
	return run && !tp.runMarkRoomLocked(payer, floor)
}

// ClearBodyChargesForTest drops run and fallback byte charges and run
// provisional marks. Tests share one pool, and a charge left by an earlier
// test is room a later one does not have.
func (tp *TransactionPool) ClearBodyChargesForTest() {
	tp.rwmutex.Lock()
	defer tp.rwmutex.Unlock()
	tp.fallbackCharges = make(map[[common.HashLength]byte]fallbackCharge)
	tp.fallbackByPayer = make(map[int]int)
	tp.runByPayer = make(map[int]int)
	tp.fallbackTotal, tp.runTotal = 0, 0
	tp.provisionalRunByPayer = make(map[int]int)
	for h, m := range tp.provisional {
		if !m.FromSlot {
			delete(tp.provisional, h)
		}
	}
}

type fallbackCharge struct {
	payer int
	bytes int
	run   bool // charged to the verified run's tally
}

// tallyLocked is the per-payer tally and total of a charge kind with their
// bounds; floor: a configured server's batch lists the body (run only).
func (tp *TransactionPool) tallyLocked(run, floor bool) (byPayer map[int]int, total *int, payerCap, totalCap int) {
	if run {
		return tp.runByPayer, &tp.runTotal, RunPayerBytes(), runTotalCap(floor)
	}
	return tp.fallbackByPayer, &tp.fallbackTotal, FallbackPayerBytes(), fallbackTotalBytes()
}

// FallbackPayer is a standing fallback slot listing a body: the delegated
// account its header's producer operates and the slot's source IP.
type FallbackPayer struct {
	Payer int
	Slot  [4]byte
}

func (tp *TransactionPool) releaseFallbackLocked(h [common.HashLength]byte) {
	c, ok := tp.fallbackCharges[h]
	if !ok {
		return
	}
	byPayer, total, _, _ := tp.tallyLocked(c.run, false)
	*total -= c.bytes
	byPayer[c.payer] -= c.bytes
	if byPayer[c.payer] == 0 {
		delete(byPayer, c.payer)
	}
	delete(tp.fallbackCharges, h)
}

// setFallbackSizeLocked adjusts the reservation for a body, including a
// verified replacement whose signature has a different encoded length; a
// charged body keeps its payer and its kind (run: the verified run's tally).
// force charges past the bounds (a verified copy, which is never refused);
// floor lets a run charge into the floor (runTotalCap).
func (tp *TransactionPool) setFallbackSizeLocked(h [common.HashLength]byte, payer int, size int, force, run, floor bool) bool {
	old, charged := tp.fallbackCharges[h]
	if charged {
		payer, run = old.payer, old.run
	}
	byPayer, total, payerCap, totalCap := tp.tallyLocked(run, floor)
	delta := size - old.bytes
	if !force && (*total+delta > totalCap || byPayer[payer]+delta > payerCap) {
		return false
	}
	tp.fallbackCharges[h] = fallbackCharge{payer, size, run}
	*total += delta
	byPayer[payer] += delta
	return true
}

// StoreFallbackBody reserves before I/O, under the same body stripe used by the
// sweeper, on the first of listing (the slots listing the body) whose payer
// has room; full when none has. A failed or duplicate write returns its
// reservation.
func (tp *TransactionPool) StoreFallbackBody(t transactionsDefinition.Transaction, listing []FallbackPayer, origin ProvisionalOrigin, verified bool, slotLimit int, now time.Time) (bool, bool, error) {
	return tp.storeChargedBody(t, listing, false, false, origin, verified, slotLimit, now)
}

// StoreRunBody is StoreFallbackBody for a body the verified run expects
// (NETWORK-02): charged on the run's tally to the first of payers - the
// delegated accounts whose run headers list it, ascending - with room, and
// recorded as solicited (KeepSolicitedBody). Verified or provisional alike;
// a provisional body's mark is that payer's. floor: a configured server's
// batch listed it, so it may use the floor of the tally and of the marks.
func (tp *TransactionPool) StoreRunBody(t transactionsDefinition.Transaction, payers []int, floor bool, origin ProvisionalOrigin, verified bool, now time.Time) (bool, bool, error) {
	listing := make([]FallbackPayer, len(payers))
	for i, p := range payers {
		listing[i].Payer = p
	}
	return tp.storeChargedBody(t, listing, true, floor, origin, verified, 0, now)
}

func (tp *TransactionPool) storeChargedBody(t transactionsDefinition.Transaction, listing []FallbackPayer, run, floor bool, origin ProvisionalOrigin, verified bool, slotLimit int, now time.Time) (bool, bool, error) {
	h := [common.HashLength]byte(t.Hash)
	mu := bodyStripe(h[:])
	mu.Lock()
	defer mu.Unlock()
	for _, prefix := range [][2]byte{common.TransactionDBPrefix, common.TransactionPoolHashesDBPrefix} {
		exists, err := database.MainDB.IsKey(append(prefix[:], h[:]...))
		if err != nil {
			return false, false, err
		}
		// A verified copy replaces a provisional D0 body (on its charge).
		if exists && !(verified && prefix == common.TransactionPoolHashesDBPrefix && tp.IsProvisional(h[:])) {
			return false, false, nil
		}
	}
	size := len(t.GetBytes())
	var source [4]byte
	charged := false
	tp.rwmutex.Lock()
	// A verified copy of a body already charged (one block application
	// dropped for its signature) replaces it on that charge, past the bound.
	_, already := tp.fallbackCharges[h]
	_, marked := tp.provisional[h]
	for _, l := range listing {
		// A provisional run body takes a mark of its payer too: a payer
		// whose marks are full is passed over, as one whose bytes are.
		if run && !verified && !marked && !tp.runMarkRoomLocked(l.Payer, floor) {
			continue
		}
		if charged = tp.setFallbackSizeLocked(h, l.Payer, size, verified && already, run, floor); charged {
			source = l.Slot
			if run {
				origin.payer, origin.floor = tp.fallbackCharges[h].payer, floor
			}
			break
		}
	}
	tp.rwmutex.Unlock()
	if !charged {
		return false, true, nil
	}
	var stored, full bool
	var err error
	if verified {
		err = tp.storeVerifiedBodyLocked(t)
		stored = err == nil
	} else {
		stored, full, err = tp.storeProvisionalBodyLocked(t, origin, slotLimit)
	}
	if !stored {
		tp.rwmutex.Lock()
		tp.releaseFallbackLocked(h)
		tp.rwmutex.Unlock()
		return false, full, err
	}
	if run {
		tp.KeepSolicitedBody(h[:], now)
	} else {
		tp.KeepSlotSolicitedBody(h[:], now, source)
	}
	return true, false, nil
}

// RunCharged is what the run's bodies charge payer (tests and logs).
func (tp *TransactionPool) RunCharged(payer int) int {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	return tp.runByPayer[payer]
}

// KeepSolicitedBody records a body this node stored because a block it is
// applying or fetching lacked it - the verified run's bx answer or a live
// block's st answer (AUD-FINAL I2) - at now: the sweep leaves it alone for
// common.SolicitedBodyWindow even when the pool releases its hash - gossip
// may admit the same transaction and evict it before the block applies. The
// hash is also released, so a body whose block never applies is swept once
// the window has passed (an included one carries IX and is kept). A body
// still recorded keeps its first lifetime, and is no longer a slot's: a
// replaced slot does not end its window.
func (tp *TransactionPool) KeepSolicitedBody(hash []byte, now time.Time) {
	tp.keepSolicited(hash, now, [4]byte{}, false)
}

// KeepSlotSolicitedBody is KeepSolicitedBody for a bx answer to the fallback
// header of the slot of source IP slot. A body already recorded keeps its
// owner.
func (tp *TransactionPool) KeepSlotSolicitedBody(hash []byte, now time.Time, slot [4]byte) {
	tp.keepSolicited(hash, now, slot, true)
}

func (tp *TransactionPool) keepSolicited(hash []byte, now time.Time, slot [4]byte, fromSlot bool) {
	if tp.typePool != 0 {
		return
	}
	h := [common.HashLength]byte{}
	copy(h[:], hash)
	tp.rwmutex.Lock()
	defer tp.rwmutex.Unlock()
	sb, ok := tp.solicited[h]
	if !ok {
		sb.deadline = now.Add(common.MaxSolicitedBodyLifetime)
		sb.slot, sb.fromSlot = slot, fromSlot
	} else if !fromSlot {
		sb.fromSlot = false
	}
	if !fromSlot {
		// The run (or a live request) takes the body over: its mark, if
		// provisional, moves to the run share when it has room.
		tp.takeOverByChargeLocked(h)
	}
	if !ok || !fromSlot {
		sb.until = minTime(now.Add(common.SolicitedBodyWindow), sb.deadline)
	}
	tp.solicited[h] = sb
	tp.released[h] = struct{}{} // past the cap too: bounded as said above
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// RenewSolicitedBodies gives every listed hash that is a solicited body a new
// window from now, never past its lifetime (stage 2C task 9): its header is
// being acted on again as a header this node expects bodies for, so the
// block may still apply. byRun: that header belongs to the verified run,
// which takes the body over - a replaced slot no longer ends its window.
// Hashes that are not solicited bodies are left alone - renewal never adds
// an entry.
func (tp *TransactionPool) RenewSolicitedBodies(hashes []common.Hash, now time.Time, byRun bool) {
	if tp.typePool != 0 || len(hashes) == 0 {
		return
	}
	tp.rwmutex.Lock()
	defer tp.rwmutex.Unlock()
	if len(tp.solicited) == 0 {
		return
	}
	until := now.Add(common.SolicitedBodyWindow)
	for _, hs := range hashes {
		h := [common.HashLength]byte(hs)
		sb, ok := tp.solicited[h]
		if !ok || (sb.fromSlot && !byRun) {
			continue
		}
		if u := minTime(until, sb.deadline); sb.until.Before(u) {
			sb.until = u
		}
		if byRun {
			sb.fromSlot = false
			tp.takeOverByChargeLocked(h)
		}
		tp.solicited[h] = sb
	}
}

// EndSolicitedWindows ends, at now, the window of every listed hash whose
// body was stored for the slot of source IP slot and claimed by nothing
// since (no run header, no live request): that slot's header was replaced,
// so the next sweep deletes it unless it is included or pooled. Every other
// hash is left alone.
func (tp *TransactionPool) EndSolicitedWindows(hashes []common.Hash, now time.Time, slot [4]byte) {
	if tp.typePool != 0 || len(hashes) == 0 {
		return
	}
	tp.rwmutex.Lock()
	defer tp.rwmutex.Unlock()
	for _, hs := range hashes {
		h := [common.HashLength]byte(hs)
		if sb, ok := tp.solicited[h]; ok && sb.fromSlot && sb.slot == slot && sb.until.After(now) {
			sb.until = now
			tp.solicited[h] = sb
		}
	}
}

// ForgetSolicitedBodies drops the solicited records of transactions a block
// just included: their bodies are confirmed (TT), so nothing is left to
// sweep. Their releases, if any, are dropped by the next sweep. Their
// provisional marks go too (AUD5-3A-7): an included body verified as of its
// block's parent.
func (tp *TransactionPool) ForgetSolicitedBodies(hashes []common.Hash) {
	if tp.typePool != 0 || len(hashes) == 0 {
		return
	}
	tp.rwmutex.Lock()
	defer tp.rwmutex.Unlock()
	for _, hs := range hashes {
		tp.releaseFallbackLocked([common.HashLength]byte(hs))
		delete(tp.solicited, [common.HashLength]byte(hs))
		tp.unmarkLocked([common.HashLength]byte(hs))
	}
}

// Provisional sync bodies (AUD5-3A-7, design section 6, CRYPTOIMPL-03).
//
// A requested bx body that fails Verify on the node's current state is
// stored all the same - its sender's key may register in an earlier block of
// the batch it belongs to - but as PROVISIONAL: its hash is marked here.
// A provisional body is never served to other nodes (st, bt), never enters a
// pool, and when block application fails on its signature it is deleted
// from D0 without the move to the bad-transaction DB and without a ban count
// (DropProvisionalBody): a peer answering first with a bad signature under a
// genuine hash used to get the genuine transaction ban-counted and the block
// stalled. A later copy that verifies replaces it (StoreVerifiedBody); a
// later copy that does not verify never replaces it - the first stored copy
// stands (StoreProvisionalBody stores only into an empty D0 record).
//
// Bound, in two shares (fix round 1): a mark records which expectation it was
// stored against. The verified run's share is ProvisionalRunShare() =
// common.MaxBatchBodies() per listing account (the run's own expectation
// bound), runSharedBatches of them in all plus one for a configured
// server's batch (NETWORK-02), RESERVED for it: fallback traffic can never
// refuse a run body. The fallback slots' share is
// the caller's slotLimit (transactionServices: maxFallbackClocks() x
// MaxTransactionsPerBlock). A body that finds its share full is not stored.
// Both shares are bounded in bytes too, per listing account, verified bodies
// included (StoreFallbackBody, StoreRunBody; R4-NETWORK-01, NETWORK-02).
// A slot's body the run takes over (KeepSolicitedBody, RenewSolicitedBodies
// byRun) moves to the run share when it has room, otherwise stays where it
// is: a move never refuses or drops anything. A mark leaves with the body's
// solicited record - inclusion (ForgetSolicitedBodies), the sweep of an
// expired record (SweepReleasedBodies, which deletes the body with it) - or
// when a verifying copy replaces the body (StoreVerifiedBody), or when its
// own store fails. The bx handler records the body as solicited when it
// stores it, so every mark has a record whose lifetime
// (common.MaxSolicitedBodyLifetime) bounds it. Marks are in memory: the
// start-up sweep (SweepOrphanBodies) deletes every D0 body no pool holds and
// no block includes, so a provisional body does not survive a restart as an
// ordinary one.
//
// Locking (fix round 1): no RocksDB access runs under tp.rwmutex here. The
// D0 record of a hash and its mark change together under the hash's body
// stripe (bodyStripe), taken BEFORE tp.rwmutex and held across the I/O;
// tp.rwmutex is held only for the map. LoadBody reads under the stripe too,
// so the provisional answer is the loaded bytes' own.

// ProvisionalOrigin is where a provisional mark came from.
type ProvisionalOrigin struct {
	// FromSlot: only a fallback slot expected the body - the slot share.
	FromSlot bool
	// Supplier is the source address of the bx frame that carried the body
	// (ruling R17): a re-request after its signature failed avoids it.
	Supplier [4]byte
	// SourceIP is the bx frame's transport IP (tcpip.RealIPForHandle of its
	// source, the zero address for a handle with no known IP;
	// AUD5-3B-9). Once block application dropped a body of the hash
	// for its signature, a further copy that does not verify is not stored
	// from that IP again. The zero address is an unknown source: never
	// listed, never refused.
	SourceIP [4]byte
	// payer is the delegated account a run mark counts against and floor
	// whether it may use the floor (set by StoreRunBody from its charge;
	// 0 and false for any other run mark).
	payer int
	floor bool
}

// MaxBadProvisionalSources is how many source IPs a provisional mark
// remembers as having supplied a body of its hash that block application
// dropped for its signature (AUD5-3B-9, design section 5 item 10); a further
// one replaces the oldest.
const MaxBadProvisionalSources = 4

// ErrRepeatedBadSupplier: StoreProvisionalBody refused a copy from a source
// IP whose earlier body of the hash block application dropped for its
// signature. Nothing was stored and the mark is unchanged; the caller puts
// the expectation back, so another source's copy is still taken.
var ErrRepeatedBadSupplier = errors.New("a body of this hash from this source failed its block's signature check before")

// provisionalMark is a provisional mark: the origin of the body D0 holds
// under it and the sources whose body of the hash was dropped, oldest first
// (at most MaxBadProvisionalSources; it leaves with the mark).
type provisionalMark struct {
	ProvisionalOrigin
	badSources [MaxBadProvisionalSources][4]byte
	badCount   int
}

// isBadSource reports whether ip is listed as a dropped body's source.
func (m *provisionalMark) isBadSource(ip [4]byte) bool {
	if ip == ([4]byte{}) {
		return false
	}
	for i := 0; i < m.badCount; i++ {
		if m.badSources[i] == ip {
			return true
		}
	}
	return false
}

// addBadSource lists ip (not the zero address, not twice); a full list drops
// its oldest entry.
func (m *provisionalMark) addBadSource(ip [4]byte) {
	if ip == ([4]byte{}) || m.isBadSource(ip) {
		return
	}
	if m.badCount == MaxBadProvisionalSources {
		copy(m.badSources[:], m.badSources[1:])
		m.badCount--
	}
	m.badSources[m.badCount] = ip
	m.badCount++
}

// ProvisionalRunShare is each delegated account's share of the verified
// run's provisional marks: one batch of full blocks, as the run's
// expectations are bounded (it was one share for all accounts, which one
// account's provisional bodies could fill - NETWORK-02). The run's marks
// hold at most runSharedBatches shares in all, and one share more - the
// floor - for a configured server's batch, as the run's bytes do. A
// variable for tests.
var ProvisionalRunShare = common.MaxBatchBodies

// runMarkRoomLocked reports whether payer may take one more run mark, with
// floor: a configured server's batch. The caller holds tp.rwmutex.
func (tp *TransactionPool) runMarkRoomLocked(payer int, floor bool) bool {
	share := ProvisionalRunShare()
	total := runSharedBatches * share
	if floor {
		total += share
	}
	return tp.provisionalRunByPayer[payer] < share && len(tp.provisional)-tp.provisionalSlots < total
}

// bodyStripes serialise, per hash, the D0 writes and reads that must agree
// with the hash's provisional mark (see Locking above).
var bodyStripes [64]sync.Mutex

func bodyStripe(h []byte) *sync.Mutex {
	if len(h) == 0 {
		return &bodyStripes[0]
	}
	return &bodyStripes[int(h[0])%len(bodyStripes)]
}

// WithBodyStripe runs f holding the body stripe of hash (AUD5-3B-9): a D0
// write f makes and the hash's provisional mark then change together with
// respect to StoreProvisionalBody, StoreVerifiedBody, DropProvisionalBody,
// LoadBody and the sweeps, which take the same stripe. Lock order: the
// caller may hold common.BlockMutex; f may take tp.rwmutex (IsProvisional,
// the pools' getters, EndProvisionalLocked) but must not call LoadBody,
// StoreProvisionalBody, StoreVerifiedBody, DropProvisionalBody or a sweep -
// the stripe is not reentrant. The stripe is released however f ends, a
// panic included.
func (tp *TransactionPool) WithBodyStripe(hash []byte, f func() error) error {
	mu := bodyStripe(hash)
	mu.Lock()
	defer mu.Unlock()
	return f()
}

// EndProvisionalLocked ends the provisional state of hash, as
// StoreVerifiedBody does after its write: the caller holds the hash's body
// stripe (WithBodyStripe) and has just stored a validated copy in D0.
func (tp *TransactionPool) EndProvisionalLocked(hash []byte) {
	if len(hash) != common.HashLength {
		return
	}
	tp.rwmutex.Lock()
	tp.unmarkLocked([common.HashLength]byte(hash))
	tp.rwmutex.Unlock()
}

// BodyStripeHeldForTest reports whether someone holds the body stripe of
// hash (a TryLock probe). For tests only.
func BodyStripeHeldForTest(hash []byte) bool {
	mu := bodyStripe(hash)
	if mu.TryLock() {
		mu.Unlock()
		return false
	}
	return true
}

// markLocked takes a mark for h from origin within its share; fresh says the
// mark is new. A hash already marked keeps its mark and its share, records
// the newer supplier, and is taken over by the run if origin is the run's.
// The caller holds tp.rwmutex.
func (tp *TransactionPool) markLocked(h [common.HashLength]byte, origin ProvisionalOrigin, slotLimit int) (fresh, ok bool) {
	if m, marked := tp.provisional[h]; marked {
		m.Supplier = origin.Supplier
		m.SourceIP = origin.SourceIP
		tp.provisional[h] = m
		if !origin.FromSlot {
			tp.takeOverLocked(h, origin.payer, origin.floor)
		}
		return false, true
	}
	if origin.FromSlot {
		if tp.provisionalSlots >= slotLimit {
			return false, false
		}
		tp.provisionalSlots++
	} else if !tp.runMarkRoomLocked(origin.payer, origin.floor) {
		return false, false
	} else {
		tp.provisionalRunByPayer[origin.payer]++
	}
	tp.provisional[h] = provisionalMark{ProvisionalOrigin: origin}
	return true, true
}

// unmarkLocked removes the mark of h, if any. The caller holds tp.rwmutex.
func (tp *TransactionPool) unmarkLocked(h [common.HashLength]byte) {
	m, ok := tp.provisional[h]
	if !ok {
		return
	}
	delete(tp.provisional, h)
	if m.FromSlot {
		tp.provisionalSlots--
	} else if tp.provisionalRunByPayer[m.payer]--; tp.provisionalRunByPayer[m.payer] <= 0 {
		delete(tp.provisionalRunByPayer, m.payer)
	}
}

// takeOverLocked moves a slot share's mark of h to the run share of payer
// when it has room; otherwise it stays where it is. The caller holds
// tp.rwmutex.
func (tp *TransactionPool) takeOverLocked(h [common.HashLength]byte, payer int, floor bool) {
	m, ok := tp.provisional[h]
	if !ok || !m.FromSlot || !tp.runMarkRoomLocked(payer, floor) {
		return
	}
	m.FromSlot, m.payer, m.floor = false, payer, floor
	tp.provisional[h] = m
	tp.provisionalSlots--
	tp.provisionalRunByPayer[payer]++
}

// takeOverByChargeLocked is takeOverLocked for a run that names no payer
// (a renewal by a run header): the mark goes to the account its body's
// byte charge is on.
func (tp *TransactionPool) takeOverByChargeLocked(h [common.HashLength]byte) {
	tp.takeOverLocked(h, tp.fallbackCharges[h].payer, false)
}

// MarkProvisional marks hash as provisional from origin within its share
// (slotLimit for the slot share, the run's per account) without
// touching D0. false: the share is full. Only the main pool keeps marks.
func (tp *TransactionPool) MarkProvisional(hash []byte, origin ProvisionalOrigin, slotLimit int) bool {
	if tp.typePool != 0 || len(hash) != common.HashLength {
		return false
	}
	tp.rwmutex.Lock()
	defer tp.rwmutex.Unlock()
	_, ok := tp.markLocked([common.HashLength]byte(hash), origin, slotLimit)
	return ok
}

// StoreProvisionalBody stores t - a requested sync body that did not verify
// - in D0 as provisional, marked from origin within its share. Only into an
// empty D0 record of a transaction not confirmed (TT): a body D0 holds - a copy that verified, or an earlier
// provisional copy (the first stored copy stands) - is kept, stored and full
// false. full: the share is full, nothing was stored. A mark left by a body
// block application dropped (DropProvisionalBody) is reused, with this
// supplier - unless origin's SourceIP supplied a dropped body of the hash
// before: ErrRepeatedBadSupplier, nothing stored, the mark unchanged
// (AUD5-3B-9).
func (tp *TransactionPool) StoreProvisionalBody(t transactionsDefinition.Transaction, origin ProvisionalOrigin, slotLimit int) (stored, full bool, err error) {
	hash := t.Hash.GetBytes()
	if tp.typePool != 0 || len(hash) != common.HashLength {
		return false, true, nil
	}
	mu := bodyStripe(hash)
	mu.Lock()
	defer mu.Unlock()
	return tp.storeProvisionalBodyLocked(t, origin, slotLimit)
}
func (tp *TransactionPool) storeProvisionalBodyLocked(t transactionsDefinition.Transaction, origin ProvisionalOrigin, slotLimit int) (bool, bool, error) {
	hash := t.Hash.GetBytes()
	h := [common.HashLength]byte(hash)
	// Nor for a confirmed transaction: block commit moves the body D0 -> TT
	// and only then forgets the mark (ForgetSolicitedBodies), so a copy
	// stored in between would stay in D0, unmarked and unverified.
	if transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], hash) ||
		transactionsDefinition.CheckFromDBPoolTx(common.TransactionDBPrefix[:], hash) {
		return false, false, nil
	}
	tp.rwmutex.Lock()
	if m, marked := tp.provisional[h]; marked && m.isBadSource(origin.SourceIP) {
		tp.rwmutex.Unlock()
		return false, false, ErrRepeatedBadSupplier
	}
	fresh, ok := tp.markLocked(h, origin, slotLimit)
	tp.rwmutex.Unlock()
	if !ok {
		return false, true, nil
	}
	if err := t.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]); err != nil {
		if fresh {
			tp.rwmutex.Lock()
			tp.unmarkLocked(h)
			tp.rwmutex.Unlock()
		}
		return false, false, err
	}
	return true, false, nil
}

// IsProvisional reports whether hash is marked provisional.
func (tp *TransactionPool) IsProvisional(hash []byte) bool {
	if len(hash) != common.HashLength {
		return false
	}
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	_, ok := tp.provisional[[common.HashLength]byte(hash)]
	return ok
}

// ProvisionalSupplier is the source address of the frame whose body holds
// the mark of hash (ruling R17).
func (tp *TransactionPool) ProvisionalSupplier(hash []byte) ([4]byte, bool) {
	if len(hash) != common.HashLength {
		return [4]byte{}, false
	}
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	m, ok := tp.provisional[[common.HashLength]byte(hash)]
	return m.Supplier, ok
}

// ProvisionalCount is how many hashes are marked provisional.
func (tp *TransactionPool) ProvisionalCount() int {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	return len(tp.provisional)
}

// ProvisionalShares is how many marks each share holds.
func (tp *TransactionPool) ProvisionalShares() (run, slot int) {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	return len(tp.provisional) - tp.provisionalSlots, tp.provisionalSlots
}

// LoadBody loads the D0 body of hash and says whether it is provisional,
// under the hash's body stripe, which every write of a provisional or
// verified body takes: the answer is the loaded bytes' own. No RocksDB read
// runs under tp.rwmutex.
func (tp *TransactionPool) LoadBody(hash []byte) (transactionsDefinition.Transaction, bool, error) {
	mu := bodyStripe(hash)
	mu.Lock()
	defer mu.Unlock()
	t, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], hash)
	if err != nil {
		return t, false, err
	}
	return t, tp.IsProvisional(hash), nil
}

// StoreVerifiedBody writes t - a copy that verified - to D0 and then ends
// the provisional state of its hash, both under the hash's body stripe, so a
// verifying copy stored is never deleted as the provisional body it replaced
// (DropProvisionalBody takes the stripe) and never overwritten by a
// provisional copy (StoreProvisionalBody finds it). The write runs outside
// tp.rwmutex.
func (tp *TransactionPool) StoreVerifiedBody(t transactionsDefinition.Transaction) error {
	hash := t.Hash.GetBytes()
	mu := bodyStripe(hash)
	mu.Lock()
	defer mu.Unlock()
	h := [common.HashLength]byte(t.Hash)
	// A charged body's verified copy is stored whatever its payer's room
	// (R4-NETWORK-01): its charge becomes its own size, and the payer's
	// later stores wait for the sweep. One hash is one signed body with a
	// scheme-exact signature, so the overshoot is at most 1 + s bytes a body.
	tp.rwmutex.Lock()
	charge, charged := tp.fallbackCharges[h]
	if charged {
		tp.setFallbackSizeLocked(h, charge.payer, max(charge.bytes, len(t.GetBytes())), true, charge.run, false)
	}
	tp.rwmutex.Unlock()
	err := tp.storeVerifiedBodyLocked(t)
	if charged {
		size := charge.bytes
		if err == nil {
			size = len(t.GetBytes())
		}
		tp.rwmutex.Lock()
		if _, ok := tp.fallbackCharges[h]; ok {
			tp.setFallbackSizeLocked(h, charge.payer, size, true, charge.run, false)
		}
		tp.rwmutex.Unlock()
	}
	return err
}
func (tp *TransactionPool) storeVerifiedBodyLocked(t transactionsDefinition.Transaction) error {
	hash := t.Hash.GetBytes()
	if err := t.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]); err != nil {
		return err
	}
	if len(hash) == common.HashLength {
		tp.rwmutex.Lock()
		tp.unmarkLocked([common.HashLength]byte(hash))
		tp.rwmutex.Unlock()
	}
	return nil
}

// DropProvisionalBody deletes the D0 body of hash after block application
// failed on its signature - only while the hash is still provisional (a
// verifying copy may have replaced it meanwhile), and nothing else: no copy
// to the bad-transaction DB (the bad-DB fallback would hand the same bytes
// back), no ban count (the hash is a genuine transaction's; only its
// supplier's signature was bad), no pool removal (a provisional body is in
// no pool). The mark stays until its solicited record goes or a verifying
// copy arrives, so the sync handler can ask for the hash again and block
// application skips the bad-transaction DB for it. The mark lists the dropped
// body's source IP (AUD5-3B-9): a further copy from it that does not verify
// is not stored.
func DropProvisionalBody(hash []byte) { PoolsTx.dropProvisionalBody(hash) }

func (tp *TransactionPool) dropProvisionalBody(hash []byte) {
	if len(hash) != common.HashLength {
		return
	}
	mu := bodyStripe(hash)
	mu.Lock()
	defer mu.Unlock()
	h := [common.HashLength]byte(hash)
	tp.rwmutex.Lock()
	m, marked := tp.provisional[h]
	if marked {
		m.addBadSource(m.SourceIP)
		tp.provisional[h] = m
	}
	tp.rwmutex.Unlock()
	if !marked {
		return
	}
	if err := transactionsDefinition.RemoveTransactionFromDBbyHash(common.TransactionPoolHashesDBPrefix[:], hash); err != nil {
		logger.GetLogger().Println("dropping a provisional body:", err)
	}
}

// badSourceCountForTest is how many dropped bodies' sources the mark of hash
// lists.
func (tp *TransactionPool) badSourceCountForTest(hash []byte) int {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	return tp.provisional[[common.HashLength]byte(hash)].badCount
}

// SolicitedCount is how many solicited bodies are recorded.
func (tp *TransactionPool) SolicitedCount() int {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	return len(tp.solicited)
}

// PeriodicSweepInterval is how often the sync loop sweeps released bodies on
// its own (PeriodicSweep), so they leave on a node where no block applies.
const PeriodicSweepInterval = time.Minute

var (
	periodicSweepMu   sync.Mutex
	lastPeriodicSweep time.Time
	// sweepWaiting is set while a due periodic sweep could not take
	// common.BlockMutex; RPC views yield to it (R2-KEYSEVM-04).
	sweepWaiting atomic.Bool
)

// SweepWaiting says a due periodic sweep is waiting for common.BlockMutex:
// RPC views answer busy until it gets it.
func SweepWaiting() bool { return sweepWaiting.Load() }

// PeriodicSweep sweeps the main pool's released bodies if the last periodic
// sweep is at least PeriodicSweepInterval old, the sweep can take
// common.BlockMutex at once (a block being applied sweeps after it anyway),
// and no block batch is open (a later block of the batch may need a released
// body). It reports how many bodies it deleted and whether it ran.
func PeriodicSweep(now time.Time) (int, bool) {
	periodicSweepMu.Lock()
	defer periodicSweepMu.Unlock()
	if !lastPeriodicSweep.IsZero() && now.Sub(lastPeriodicSweep) < PeriodicSweepInterval {
		return 0, false
	}
	if !common.BlockMutex.TryLock() {
		sweepWaiting.Store(true)
		return 0, false
	}
	defer common.BlockMutex.Unlock()
	sweepWaiting.Store(false)
	if blockBatchDepth.Load() > 0 {
		return 0, false
	}
	lastPeriodicSweep = now
	return sweepAndLog(), true
}

// ResetPeriodicSweepForTest forgets when the periodic sweep last ran.
func ResetPeriodicSweepForTest() {
	periodicSweepMu.Lock()
	lastPeriodicSweep = time.Time{}
	sweepWaiting.Store(false)
	periodicSweepMu.Unlock()
}

func resetPeriodicSweepForTest() { ResetPeriodicSweepForTest() }

// orphanSweepPage is how many D0 keys SweepOrphanBodies holds at a time.
const orphanSweepPage = 1000

// SweepOrphanBodies deletes, once at start-up, every D0 body nothing needs
// (stage 2C task 9): not confirmed (TT - the kept fork suffix's blocks were
// applied, so their bodies are there, and a rewind does not delete TT), not
// marked included (IX), and in none of the three pools. The release and
// solicited sets are in memory, so the bodies they would have swept - and
// those of a sync batch that never applied - are otherwise kept for good.
// Run it after the escrow and multisig pools are reloaded and before any
// service starts; never on a database opened read-only. It walks D0 in
// pages, holding one page in memory, and only deletes, so an interrupted run
// is completed by the next. Returns how many bodies it deleted.
func SweepOrphanBodies() int {
	if database.MainDB == nil {
		return 0
	}
	prefix := common.TransactionPoolHashesDBPrefix[:]
	deleted := 0
	var after []byte
	for {
		keys, err := database.MainDB.KeysAfter(prefix, after, orphanSweepPage)
		if err != nil {
			logger.GetLogger().Println("start-up D0 sweep:", err)
			return deleted
		}
		for _, k := range keys {
			hb := k[len(prefix):]
			if len(hb) != common.HashLength || bodyNeeded(hb) {
				continue
			}
			if err := database.MainDB.Delete(k); err != nil {
				logger.GetLogger().Println("start-up D0 sweep:", err)
				continue
			}
			deleted++
		}
		if len(keys) < orphanSweepPage {
			return deleted
		}
		after = keys[len(keys)-1]
	}
}

// bodyNeeded reports whether a D0 body under hb must stay: confirmed,
// included, or pooled.
func bodyNeeded(hb []byte) bool {
	if _, included := IncludedTxHeight(hb); included {
		return true
	}
	return transactionsDefinition.CheckFromDBPoolTx(common.TransactionDBPrefix[:], hb) ||
		PoolsTx.HasTransaction(hb) || PoolTxEscrow.HasTransaction(hb) || PoolTxMultiSign.HasTransaction(hb)
}

// ReleaseForTest releases hash as a pool exit would.
func (tp *TransactionPool) ReleaseForTest(hash []byte) {
	h := [common.HashLength]byte{}
	copy(h[:], hash)
	tp.rwmutex.Lock()
	tp.releaseLocked(h)
	tp.rwmutex.Unlock()
}
