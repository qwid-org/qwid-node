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

// Recovery reveals in the main pool (audit 2026-12-05 KEYS-12; fix plan 02,
// R4-KEYS-01), pool policy. Two decisions, kept apart:
//
//   - Which reveal an identity keeps: one per identity, the preferred one
//     (transactionsDefinition.RevealPreferred: the older bind, then the
//     lane-eligible one, the higher gas price, the later height, the smaller
//     hash). A better reveal always replaces the identity's pooled one - a
//     replacement keeps the pool count, so no capacity rule applies - and a
//     worse one is refused as superseded. An equal or older bind of an
//     identity is always the owner's, so a copier's reveal never displaces
//     the owner's, whatever the protected places hold.
//   - Which reveals are protected from eviction by price: the protectCap
//     best lane-eligible reveals across identities (bind, then hash). One
//     displaced from its place is demoted to a priced entry, not dropped,
//     and promoted back when a place frees. An eligible reveal without a
//     place is a priced entry; at an equal price the pool evicts any other
//     transaction first (minQueue).

// RevealBindHeightOf reads a reveal's bind height as of asOf (block asOf
// applied, the reveal judged for the next one); a variable so pool tests need
// no chain state. Admission passes pubkeys.NoHeightLimit, the current state.
var RevealBindHeightOf = transactionsDefinition.RevealBindHeight

// revealBalanceOf is the sender's balance after block asOf; a variable so
// pool tests need no chain state.
var revealBalanceOf = func(sender [common.AddressLength]byte, asOf int64) int64 {
	return account.GetAccount(sender, asOf).Balance
}

// revealLeavesPool: tx can no longer apply after block asOf - aged out, its
// bind gone or dead, or its fee (and amount) more than its sender holds
// (R4-KEYS-03: the producer filter evicts such a reveal from its candidate
// only, and protected, it would hold its place for good). Judged on every
// node after every block and rewind.
func revealLeavesPool(tx transactionsDefinition.Transaction, asOf int64) bool {
	if asOf+1-tx.Height > common.MaxTransactionAgeBlocks || tx.Height > asOf+1 {
		return true
	}
	if _, err := RevealBindHeightOf(tx, asOf); err != nil {
		return true
	}
	spend, ok := TxSpend(tx)
	return !ok || spend > revealBalanceOf(tx.GetSenderAddress().ByteValue, asOf)
}

// revealBetter ranks reveals across identities for a protected place: a's
// bind is older, or as old with the smaller hash.
func revealBetter(a, b *Item) bool {
	if a.bindHeight != b.bindHeight {
		return a.bindHeight < b.bindHeight
	}
	return bytes.Compare(a.value[:], b.value[:]) < 0
}

// revealPreferred decides between two reveals of ONE identity
// (transactionsDefinition.RevealPreferred, as the producer does).
func revealPreferred(a, b *Item) bool {
	return transactionsDefinition.RevealPreferred(a.rank(), b.rank())
}

func (it *Item) rank() transactionsDefinition.RevealRank {
	return transactionsDefinition.RevealRank{BindHeight: it.bindHeight, GasPrice: it.GasPrice, Height: it.Transaction.Height, Eligible: it.eligible, Hash: it.value}
}

// revealWorstFirst holds the protected reveals, the youngest bind on top;
// revealBestFirst the eligible reveals without a place (promotable), the
// oldest bind on top. An eligible reveal is in exactly one of them, rIndex
// its position there.
type revealWorstFirst []*Item
type revealBestFirst struct{ revealWorstFirst }

func (q revealBestFirst) Less(i, j int) bool {
	return revealBetter(q.revealWorstFirst[i], q.revealWorstFirst[j])
}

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
// min-queue), protected when told to. The caller holds the write lock, has
// settled the identity's previous reveal and made room for a protected one.
func (tp *TransactionPool) addRevealLocked(it *Item, protect bool) {
	sender := it.Transaction.GetSenderAddress().ByteValue
	tp.revealOf[sender] = it
	it.rIndex = -1
	if !it.eligible {
		return // an ordinary priced entry: never protected nor promoted
	}
	if protect {
		it.protected = true
		heap.Push(&tp.protectedQ, it)
		return
	}
	heap.Push(&tp.promotable, it)
}

// removeRevealLocked unregisters a reveal entry leaving the pool; a place it
// frees goes to the best promotable reveal.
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
		tp.promoteLocked()
	} else if it.rIndex >= 0 && it.rIndex < len(tp.promotable.revealWorstFirst) && tp.promotable.revealWorstFirst[it.rIndex] == it {
		heap.Remove(&tp.promotable, it.rIndex)
	}
}

// demoteLocked turns the worst protected reveal into a priced entry.
func (tp *TransactionPool) demoteLocked() {
	it := heap.Pop(&tp.protectedQ).(*Item)
	it.protected = false
	heap.Push(&tp.promotable, it)
	tp.fixMinLocked(it)
}

// promoteLocked fills free protected places with the best promotable
// reveals (review F5: a demoted reveal is not stranded).
func (tp *TransactionPool) promoteLocked() {
	for len(tp.protectedQ) < tp.protectCap() && tp.promotable.Len() > 0 {
		it := heap.Pop(&tp.promotable).(*Item)
		it.protected = true
		heap.Push(&tp.protectedQ, it)
		tp.fixMinLocked(it)
	}
}

func (tp *TransactionPool) fixMinLocked(it *Item) {
	if it.minIndex >= 0 && it.minIndex < len(tp.minQueue) && tp.minQueue[it.minIndex] == it {
		heap.Fix(&tp.minQueue, it.minIndex)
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

// revealItem is tx's pool entry on a bind of the given height.
func revealItem(tx transactionsDefinition.Transaction, bindHeight int64) *Item {
	it := NewItem(tx, tx.GetGasPrice())
	it.reveal, it.bindHeight, it.eligible = true, bindHeight, transactionsDefinition.RevealLaneEligible(tx)
	return it
}

// revealRoomLocked is the one admission decision for a reveal entry cand
// (RevealAdmission and the add path): against the identity's pooled reveal
// cur, superseded or a replacement - the count does not change, so neither
// protection nor the price guard applies; without one, a protected place or
// the price guard.
func (tp *TransactionPool) revealRoomLocked(cand *Item) error {
	if cur := tp.revealOf[cand.GetSenderAddress().ByteValue]; cur != nil {
		if cur.value == cand.value || revealPreferred(cand, cur) {
			return nil
		}
		return ErrRevealSuperseded
	}
	if tp.wouldProtect(cand) || tp.admitsPriorityLocked(cand.priority) {
		return nil
	}
	return errPricedPoolFull
}

// RevealAdmission checks the identity slot and the available capacity with a
// single registry lookup. A different signature/body still goes through Verify.
func (tp *TransactionPool) RevealAdmission(tx transactionsDefinition.Transaction) error {
	bh, err := RevealBindHeightOf(tx, pubkeys.NoHeightLimit)
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	if errors.Is(err, transactionsDefinition.ErrRevealKeyLimit) {
		return err
	}
	if err == nil {
		return tp.revealRoomLocked(revealItem(tx, bh))
	}
	if tp.admitsPriorityLocked(tx.GetGasPrice()) {
		return nil
	}
	return errPricedPoolFull
}

// PendingSpendReplacingReveal is PendingSpend(sender of t) less the spend of
// the identity's pooled reveal t would replace (R4-KEYS-01: a copier's reveal
// priced to the victim's balance made the owner's unpayable). It is read
// before the add path takes the lock (review F9): if the pooled reveal is
// replaced in between by one that spends less, the pool over-commits the
// sender by the difference - no block risk, the block check refuses an
// unpayable transaction and PruneDeadReveals drops it (R4-KEYS-03).
func (tp *TransactionPool) PendingSpendReplacingReveal(t transactionsDefinition.Transaction) int64 {
	sender := t.GetSenderAddress().ByteValue
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	pending := tp.pendingBySender[sender]
	if cur := tp.revealOf[sender]; cur != nil && cur.value != t.Hash {
		pending -= txSpend(cur.Transaction)
	}
	return pending
}

func (tp *TransactionPool) AdmitsReveal(tx transactionsDefinition.Transaction) bool {
	return tp.RevealAdmission(tx) == nil
}

func (tp *TransactionPool) RevealSuperseded(tx transactionsDefinition.Transaction) bool {
	return tp.typePool == 0 && tx.IsRecoveryReveal() && errors.Is(tp.RevealAdmission(tx), ErrRevealSuperseded)
}

// PeekRecoveryReveals returns the pooled reveals - one per identity - however
// little they pay: the producer places usable ones ahead of the priced
// transactions (blocks.AssembleCandidate) and the relay sends them first, so
// they must reach both even when the best-paying MaxTransactionsPerBlock
// entries leave them out. Ordered as the lane takes them: the oldest bind
// first, ties by hash.
func (tp *TransactionPool) PeekRecoveryReveals() []transactionsDefinition.Transaction {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	items := make([]*Item, 0, len(tp.revealOf))
	for _, it := range tp.revealOf {
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool { return revealBetter(items[i], items[j]) })
	out := make([]transactionsDefinition.Transaction, 0, len(items))
	for _, it := range items {
		if tx, ok := tp.transactions[it.value]; ok {
			out = append(out, tx)
		}
	}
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
// that can no longer apply at this tip (revealLeavesPool). At most limit
// protected and limit unprotected ones are judged - the unprotected highest
// price first - so the prune reaches them while every protected place is
// held (review F1). Every node runs it per block (blocks.afterBlockPoolCleanup)
// and after a rewind, so dead reveals do not wait for this node to produce,
// or for age-out, to leave. Returns how many it dropped.
func (tp *TransactionPool) PruneDeadReveals(asOf int64, limit int) int {
	tp.rwmutex.RLock()
	var check []transactionsDefinition.Transaction
	for _, it := range tp.protectedQ {
		if len(check) == limit {
			break
		}
		check = append(check, it.Transaction)
	}
	var priced []*Item
	for _, it := range tp.revealOf {
		if !it.protected {
			priced = append(priced, it)
		}
	}
	tp.rwmutex.RUnlock()
	// ponytail: sorts every unprotected reveal per block (n log n, n < the
	// pool size); a price-ordered index if that ever shows.
	sort.Slice(priced, func(i, j int) bool { return priced[i].priority > priced[j].priority })
	for _, it := range priced[:min(limit, len(priced))] {
		check = append(check, it.Transaction)
	}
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
