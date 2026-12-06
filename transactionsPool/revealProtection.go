package transactionsPool

import (
	"bytes"
	"container/heap"
	"sort"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Recovery reveals in the main pool (audit 2026-12-05 KEYS-12), pool policy:
//
//   - One reveal per identity: of two reveals of one sender a lane-eligible
//     one (transactionsDefinition.RevealLaneEligible) beats one that is not,
//     and between two of a kind the older bind stays (ties: the smaller
//     hash); the other is refused or released. Many binds of one identity
//     collapse to one pool entry.
//   - The protectCap lane-eligible reveals with the oldest binds are not
//     evicted for price; every other reveal is an ordinary priced entry. A
//     protected reveal is always one the producer's lane takes, so the
//     protected places drain as blocks include them. When a protected reveal
//     leaves, the best unprotected one takes its place; a reveal with an older
//     bind than the worst protected one displaces it. protectCap is at most
//     half the pool, so a full pool always has a priced entry to evict.
//   - Reveals that can never apply leave the pool on every node after each
//     block (PruneDeadReveals).
//
// A reveal whose bind height cannot be read at admission is an ordinary
// entry. None of this is a validity rule.

// RevealBindHeightOf reads a reveal's bind height against the current state;
// a variable so pool tests need no chain state.
var RevealBindHeightOf = func(tx transactionsDefinition.Transaction) (int64, error) {
	return transactionsDefinition.RevealBindHeight(tx, pubkeys.NoHeightLimit)
}

// revealCanNeverApplyAsOf judges a pooled reveal after block asOf; a
// variable for the same reason.
var revealCanNeverApplyAsOf = func(tx transactionsDefinition.Transaction, asOf int64) bool {
	_, err := transactionsDefinition.RevealBindHeight(tx, asOf)
	return transactionsDefinition.RevealCanNeverApply(err)
}

// revealBetter: a's bind is older, or as old with the smaller hash.
func revealBetter(a, b *Item) bool {
	if a.bindHeight != b.bindHeight {
		return a.bindHeight < b.bindHeight
	}
	return bytes.Compare(a.value[:], b.value[:]) < 0
}

// revealPreferred decides between two reveals of ONE identity: a
// lane-eligible one beats one that is not, whatever the binds; between two of
// a kind the older bind (revealBetter). An ineligible reveal would otherwise
// hold the identity's single pool entry without ever taking the lane.
func revealPreferred(a, b *Item) bool {
	if a.eligible != b.eligible {
		return a.eligible
	}
	return revealBetter(a, b)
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

// revealBestFirst holds the unprotected reveals, the oldest bind on top.
type revealBestFirst []*Item

func (q revealBestFirst) Len() int           { return len(q) }
func (q revealBestFirst) Less(i, j int) bool { return revealBetter(q[i], q[j]) }
func (q revealBestFirst) Swap(i, j int) {
	q[i], q[j] = q[j], q[i]
	q[i].rIndex, q[j].rIndex = i, j
}
func (q *revealBestFirst) Push(x interface{}) {
	it := x.(*Item)
	it.rIndex = len(*q)
	*q = append(*q, it)
}
func (q *revealBestFirst) Pop() interface{} {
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

// setProtectedLocked moves it between the eviction classes and re-sorts it in
// the min-queue if it is already there.
func (tp *TransactionPool) setProtectedLocked(it *Item, protected bool) {
	it.protected = protected
	if it.minIndex >= 0 && it.minIndex < len(tp.minQueue) && tp.minQueue[it.minIndex] == it {
		heap.Fix(&tp.minQueue, it.minIndex)
	}
}

// addRevealLocked registers a new reveal entry (before it enters the
// min-queue). The caller holds the write lock and has settled the identity's
// previous reveal.
func (tp *TransactionPool) addRevealLocked(it *Item) {
	sender := it.Transaction.GetSenderAddress().ByteValue
	tp.revealOf[sender] = it
	it.rIndex = -1
	if !it.eligible {
		return // an ordinary priced entry: never protected nor promoted
	}
	if tp.protectCap() == 0 {
		heap.Push(&tp.unprotected, it)
		return
	}
	if len(tp.protectedQ) >= tp.protectCap() {
		if !revealBetter(it, tp.protectedQ[0]) {
			heap.Push(&tp.unprotected, it)
			return
		}
		worst := heap.Pop(&tp.protectedQ).(*Item)
		tp.setProtectedLocked(worst, false)
		heap.Push(&tp.unprotected, worst)
	}
	it.protected = true
	heap.Push(&tp.protectedQ, it)
}

// removeRevealLocked unregisters a reveal entry leaving the pool; the best
// unprotected reveal takes a freed protected place.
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
		if len(tp.unprotected) > 0 {
			next := heap.Pop(&tp.unprotected).(*Item)
			heap.Push(&tp.protectedQ, next)
			tp.setProtectedLocked(next, true)
		}
		return
	}
	if it.rIndex >= 0 && it.rIndex < len(tp.unprotected) && tp.unprotected[it.rIndex] == it {
		heap.Remove(&tp.unprotected, it.rIndex)
	}
}

// RevealSuperseded reports whether the pool holds another reveal of tx's
// sender with an older bind (ties: smaller hash): tx would not be pooled.
func (tp *TransactionPool) RevealSuperseded(tx transactionsDefinition.Transaction) bool {
	if tp.typePool != 0 || !tx.IsRecoveryReveal() {
		return false
	}
	bh, err := RevealBindHeightOf(tx)
	if err != nil {
		return false
	}
	cand := &Item{bindHeight: bh, eligible: transactionsDefinition.RevealLaneEligible(tx)}
	copy(cand.value[:], tx.Hash.GetBytes())
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	cur := tp.revealOf[tx.GetSenderAddress().ByteValue]
	return cur != nil && cur.value != cand.value && !revealPreferred(cand, cur)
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

// AdmitsReveal is the full-pool guard for a recovery reveal (KEYS-12): there
// is room, it replaces its identity's pooled reveal (older bind), or it would
// be protected - each frees or takes a place from a priced entry. Otherwise
// it competes by price like any transaction.
func (tp *TransactionPool) AdmitsReveal(tx transactionsDefinition.Transaction) bool {
	bh, err := RevealBindHeightOf(tx)
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	if tp.priorityQueue.Len() < tp.maxTransactions {
		return true
	}
	if err == nil {
		cand := &Item{bindHeight: bh, eligible: transactionsDefinition.RevealLaneEligible(tx)}
		copy(cand.value[:], tx.Hash.GetBytes())
		if cur := tp.revealOf[tx.GetSenderAddress().ByteValue]; cur != nil {
			return revealPreferred(cand, cur)
		}
		if tp.wouldProtect(cand) {
			return true
		}
	}
	return tp.admitsPriorityLocked(tx.GetGasPrice())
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
// that can never apply (transactionsDefinition.RevealCanNeverApply) - at most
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
		if revealCanNeverApplyAsOf(tx, asOf) {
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
// (transactionsDefinition.KeyRegistrationDead: key bound to another identity,
// or already in force for the sender) - at most limit are judged. Every node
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
