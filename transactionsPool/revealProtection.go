package transactionsPool

import (
	"bytes"
	"container/heap"
	"errors"
	"sort"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Recovery reveals in the main pool (audit 2026-12-05 KEYS-12), pool policy:
//
// Keep the oldest verified bind of an identity ahead of younger binds. The
// oldest eligible reveals have price protection. Others compete by price.

// RevealBindHeightOf reads a reveal's bind height against the current state;
// a variable so pool tests need no chain state.
var RevealBindHeightOf = func(tx transactionsDefinition.Transaction) (int64, error) {
	return transactionsDefinition.RevealBindHeight(tx, pubkeys.NoHeightLimit)
}

// Reassess protected entries even on non-producing nodes and after a rewind.
func revealLeavesPool(tx transactionsDefinition.Transaction, asOf int64) bool {
	if asOf+1-tx.Height > common.MaxTransactionAgeBlocks || tx.Height > asOf+1 {
		return true
	}
	fee, err := tx.CalcFee()
	if err != nil || account.GetBalance(tx.TxParam.Sender.ByteValue) < fee {
		return true
	}
	_, err = transactionsDefinition.RevealBindHeight(tx, asOf)
	return err != nil
}

// revealBetter: a's bind is older, or as old with the smaller hash.
func revealBetter(a, b *Item) bool {
	if a.bindHeight != b.bindHeight {
		return a.bindHeight < b.bindHeight
	}
	return bytes.Compare(a.value[:], b.value[:]) < 0
}

// Within one identity, bind age precedes lane eligibility and price.
func revealPreferred(a, b *Item) bool {
	if a.bindHeight != b.bindHeight {
		return a.bindHeight < b.bindHeight
	}
	if a.eligible != b.eligible {
		return a.eligible
	}
	if a.priority != b.priority {
		return a.priority > b.priority
	}
	return revealBetter(a, b)
}

type seenBind struct {
	identity     [common.AddressLength]byte
	bind, height int64
}

// Keep a bounded FIFO even when all remembered reveals have left the pool.
func (tp *TransactionPool) youngerSeen(id [common.AddressLength]byte, bind, height int64) bool {
	seen, ok := tp.seenBinds[id]
	return ok && height >= seen.height && height-seen.height <= common.RecoveryBindDelayBlocks && bind > seen.bind
}

func (tp *TransactionPool) rememberBind(id [common.AddressLength]byte, bind, height int64) {
	if prev, ok := tp.seenBinds[id]; ok && height >= prev.height && height-prev.height <= common.RecoveryBindDelayBlocks && prev.bind == bind {
		return
	}
	seen := seenBind{id, bind, height}
	if len(tp.bindOrder) < max(1, tp.maxTransactions) {
		tp.bindOrder = append(tp.bindOrder, seen)
	} else {
		oldest := tp.bindOrder[tp.nextBind]
		if tp.seenBinds[oldest.identity] == oldest {
			delete(tp.seenBinds, oldest.identity)
		}
		tp.bindOrder[tp.nextBind] = seen
		tp.nextBind = (tp.nextBind + 1) % len(tp.bindOrder)
	}
	tp.seenBinds[id] = seen
}

// revealWorstFirst holds the protected reveals, the youngest bind on top.
type revealWorstFirst []*Item

func (q revealWorstFirst) Len() int           { return len(q) }
func (q revealWorstFirst) Less(i, j int) bool { return revealBetter(q[j], q[i]) }
func (q revealWorstFirst) Swap(i, j int) {
	q[i], q[j] = q[j], q[i]
	q[i].rIndex, q[j].rIndex = i, j
}
func (q *revealWorstFirst) Push(x interface{}) {
	it := x.(*Item)
	it.rIndex = len(*q)
	*q = append(*q, it)
}
func (q *revealWorstFirst) Pop() interface{} {
	old := *q
	it := old[len(old)-1]
	old[len(old)-1] = nil
	*q = old[:len(old)-1]
	it.rIndex = -1
	return it
}

// protectCap is how many reveals the pool protects from eviction by price:
// MaxProtectedReveals, at most half the capacity.
func (tp *TransactionPool) protectCap() int {
	return min(common.MaxProtectedReveals, tp.maxTransactions/2)
}

// wouldProtect reports whether a reveal of the given bind would be protected.
func (tp *TransactionPool) wouldProtect(cand *Item) bool {
	if !cand.eligible || tp.protectCap() == 0 {
		return false
	}
	return len(tp.protectedQ) < tp.protectCap() ||
		(len(tp.protectedQ) > 0 && revealBetter(cand, tp.protectedQ[0]))
}

// addRevealLocked registers a new reveal entry (before it enters the
// min-queue). The caller holds the write lock and has settled the identity's
// previous reveal.
func (tp *TransactionPool) addRevealLocked(it *Item) {
	sender := it.Transaction.GetSenderAddress().ByteValue
	tp.revealOf[sender] = it
	it.rIndex = -1
	if !tp.wouldProtect(it) {
		return // an ordinary priced entry: never protected nor promoted
	}
	if len(tp.protectedQ) == tp.protectCap() {
		displaced := heap.Pop(&tp.protectedQ).(*Item)
		displaced.protected = false
		heap.Fix(&tp.minQueue, displaced.minIndex)
	}
	it.protected = true
	heap.Push(&tp.protectedQ, it)
}

// removeRevealLocked unregisters a reveal entry leaving the pool; the
// remaining protected reveals keep their rank.
func (tp *TransactionPool) removeRevealLocked(it *Item) {
	if !it.reveal {
		return
	}
	sender := it.Transaction.GetSenderAddress().ByteValue
	if tp.revealOf[sender] == it {
		delete(tp.revealOf, sender)
	}
	if it.protected {
		if it.rIndex >= 0 && it.rIndex < len(tp.protectedQ) && tp.protectedQ[it.rIndex] == it {
			heap.Remove(&tp.protectedQ, it.rIndex)
		}
		it.protected = false
	}
}

// AdmitsPriority reports whether a candidate of the given priority would stay
// in the pool: there is room, or it strictly outbids the cheapest entry not
// protected, which it would evict. A candidate that only ties the cheapest
// one would be the entry evicted (or one of equal pay), so it is not admitted.
func (tp *TransactionPool) AdmitsPriority(priority int64) bool {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	return tp.admitsPriorityLocked(priority)
}

func (tp *TransactionPool) admitsPriorityLocked(priority int64) bool {
	if tp.priorityQueue.Len() < tp.maxTransactions {
		return true
	}
	if len(tp.minQueue) == 0 {
		return false
	}
	return !tp.minQueue[0].protected && priority > tp.minQueue[0].priority
}

var (
	ErrRevealSuperseded = errors.New("a preferred reveal of this identity is already pooled")
	errPricedPoolFull   = errors.New("full priced pool")
)

// RevealAdmission checks the identity slot and the available capacity with a
// single registry lookup. A different signature/body still goes through Verify.
func (tp *TransactionPool) RevealAdmission(tx transactionsDefinition.Transaction) error {
	bh, err := RevealBindHeightOf(tx)
	height := common.GetHeight()
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	if errors.Is(err, transactionsDefinition.ErrRevealKeyLimit) {
		return err
	}
	if err == nil {
		if tp.youngerSeen(tx.TxParam.Sender.ByteValue, bh, height) {
			return ErrRevealSuperseded
		}
		cand := &Item{value: tx.Hash, priority: tx.GetGasPrice(), bindHeight: bh, eligible: transactionsDefinition.RevealLaneEligible(tx)}
		if cur := tp.revealOf[tx.GetSenderAddress().ByteValue]; cur != nil {
			if cur.value == cand.value {
				return nil
			}
			if !revealPreferred(cand, cur) {
				return ErrRevealSuperseded
			}
			return nil // replacing the identity uses no additional pool slot
		}
		if tp.wouldProtect(cand) {
			return nil
		}
	}
	if tp.admitsPriorityLocked(tx.GetGasPrice()) {
		return nil
	}
	return errPricedPoolFull
}

func (tp *TransactionPool) AdmitsReveal(tx transactionsDefinition.Transaction) bool {
	return tp.RevealAdmission(tx) == nil
}

func (tp *TransactionPool) RevealSuperseded(tx transactionsDefinition.Transaction) bool {
	return tp.typePool == 0 && tx.IsRecoveryReveal() && errors.Is(tp.RevealAdmission(tx), ErrRevealSuperseded)
}

// PeekRecoveryReveals returns the pooled reveals - one per identity - however
// little they pay: the producer places usable ones ahead of the priced
// transactions (blocks.AssembleCandidate), so they must reach it even when the
// best-paying MaxTransactionsPerBlock entries leave them out. Ordered by hash.
func (tp *TransactionPool) PeekRecoveryReveals() []transactionsDefinition.Transaction {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	out := make([]transactionsDefinition.Transaction, 0, len(tp.revealOf))
	for _, it := range tp.revealOf {
		if tx, ok := tp.transactions[it.value]; ok {
			out = append(out, tx)
		}
	}
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i].Hash.GetBytes(), out[j].Hash.GetBytes()) < 0 })
	return out
}

// ProtectedReveals returns the reveals protected from eviction by price,
// ordered by hash.
func (tp *TransactionPool) ProtectedReveals() []transactionsDefinition.Transaction {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	out := make([]transactionsDefinition.Transaction, 0, len(tp.protectedQ))
	for _, it := range tp.protectedQ {
		if tx, ok := tp.transactions[it.value]; ok {
			out = append(out, tx)
		}
	}
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i].Hash.GetBytes(), out[j].Hash.GetBytes()) < 0 })
	return out
}

// PruneDeadReveals drops, after block asOf has been applied, pooled reveals
// outside the height window or no longer executable at this tip. At most
// limit are checked, the protected ones first. Every node runs it per block
// (blocks.afterBlockPoolCleanup), so dead reveals do not wait for this node to
// produce, or for age-out, to leave. Returns how many it dropped.
func (tp *TransactionPool) PruneDeadReveals(asOf int64, limit int) int {
	tp.rwmutex.RLock()
	var check []transactionsDefinition.Transaction
	add := func(it *Item) {
		if tx, ok := tp.transactions[it.value]; ok && len(check) < limit {
			check = append(check, tx)
		}
	}
	for _, it := range tp.protectedQ {
		add(it)
	}
	for _, it := range tp.revealOf {
		if !it.protected {
			add(it)
		}
	}
	tp.rwmutex.RUnlock()
	dropped := 0
	for _, tx := range check {
		if revealLeavesPool(tx, asOf) {
			tp.DropTransactionByHash(tx.Hash.GetBytes())
			dropped++
		}
	}
	if dropped > 0 {
		logger.GetLogger().Printf("dropped %d pooled recovery reveal(s) that can no longer apply", dropped)
	}
	return dropped
}

// PruneDeadKeyRegistrations drops, after block asOf has been applied, pooled
// key-carrying transactions that can never verify again
// (transactionsDefinition.KeyRegistrationDead, under the pause flags in
// force) - at most limit are judged. Every node
// runs it per block (blocks.afterBlockPoolCleanup), so such a registration
// does not wait for this node to produce to leave (stage 2B final review I1).
// Returns how many it dropped.
func (tp *TransactionPool) PruneDeadKeyRegistrations(asOf int64, limit int) int {
	tp.rwmutex.RLock()
	var check []transactionsDefinition.Transaction
	for _, tx := range tp.transactions {
		if len(check) >= limit {
			break
		}
		if len(tx.TxData.Pubkey.GetBytes()) > 0 && !tx.IsRecoveryReveal() {
			check = append(check, tx)
		}
	}
	tp.rwmutex.RUnlock()
	dropped := 0
	for _, tx := range check {
		if transactionsDefinition.KeyRegistrationDead(tx, asOf, common.IsPaused(), common.IsPaused2()) != nil {
			tp.DropTransactionByHash(tx.Hash.GetBytes())
			dropped++
		}
	}
	if dropped > 0 {
		logger.GetLogger().Printf("dropped %d pooled key registration(s) that can no longer verify", dropped)
	}
	return dropped
}
