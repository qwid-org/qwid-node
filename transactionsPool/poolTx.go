package transactionsPool

import (
	"bytes"
	"container/heap"
	"errors"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"sort"
	"sync"
)

var (
	PoolsTx         *TransactionPool
	PoolTxEscrow    *TransactionPool
	PoolTxMultiSign *TransactionPool
)

func init() {
	PoolsTx = NewTransactionPool(common.MaxTransactionInPool, 0)
	PoolTxEscrow = NewTransactionPool(common.MaxTransactionInPool, 1)
	PoolTxMultiSign = NewTransactionPool(common.MaxTransactionInPool, 2)
}

type Item struct {
	transactionsDefinition.Transaction
	value    [common.HashLength]byte
	priority int64
	index    int
	minIndex int // position in TransactionPool.minQueue
	// reveal marks a recovery reveal of the main pool whose bind height was
	// read at admission (bindHeight); protected marks one of the protectCap
	// oldest-bind lane-eligible reveals, which eviction by price passes over (audit
	// 2026-12-05 KEYS-12). rIndex is its position in the protected heap, or
	// in the promotable heap for an eligible reveal without a place.
	reveal     bool
	protected  bool
	bindHeight int64
	rIndex     int
	// eligible: transactionsDefinition.RevealLaneEligible - only such a
	// reveal is ranked for, and may hold, a protected place.
	eligible bool
}

func NewItem(tx transactionsDefinition.Transaction, priority int64) *Item {
	hash := [common.HashLength]byte{}
	calcHash := tx.GetHash()
	copy(hash[:], calcHash.GetBytes())
	return &Item{
		Transaction: tx,
		value:       hash,
		priority:    priority,
	}
}

type approvalSlot struct {
	main   common.Hash
	signer [common.AddressLength]byte
}

// positionSlot is one staking position of a sender: an own stake, unstake
// or lock in delegated account n (1..255), or a reward withdrawal from
// reward account n (256..511) - Transaction.StakePosition.
type positionSlot struct {
	sender [common.AddressLength]byte
	n      int
}

// positionHold is the transaction holding a position and our tip height
// when it entered the pool (review F8: the producer filter evicts a paced
// operation only when an operation of its position landed above that tip).
type positionHold struct {
	hash [common.HashLength]byte
	tip  int64
}

type TransactionPool struct {
	// Number of entries per approval. Only main-pool admission enforces uniqueness.
	approvals map[approvalSlot]int
	// positions: the hash of the main pool's one transaction per staking
	// position (fix plan 01 C2). A block carries one own operation per
	// position and the next is paced, so a second one pooled could only wait
	// - a release costs no pending spend, so an empty entry pooled them
	// without bound (R4-POOL-01). Main pool only; kept in step by
	// addPendingLocked/subPendingLocked and Clear.
	positions    map[positionSlot]positionHold
	transactions map[[common.HashLength]byte]transactionsDefinition.Transaction
	// items maps a transaction hash to its live heap entry. The heap keeps
	// every Item's index field current through PriorityQueue.Swap/Push/Pop
	// (that is what container/heap uses to move entries), so hash->position
	// lookup is O(1) with NO extra maintenance.
	//
	// The previous design kept a separate hash->index map rebuilt by a full
	// O(pool) scan after EVERY add/remove, under the write lock. With a full
	// pool (50k entries) each single-transaction operation cost tens of
	// milliseconds and the lock was held almost continuously: applying a block
	// removes its 5000 transactions one by one, while transaction gossip keeps
	// adding — block application slowed from seconds to minutes, and recovered
	// the moment Ctrl+C stopped the gossip loops.
	items              map[[common.HashLength]byte]*Item
	bannedTransactions map[[common.HashLength]byte]int
	priorityQueue      PriorityQueue
	minQueue           minQueue
	// Multisig pool only (REV5-11): byKey lists the entries under each
	// pool key, so an approval reads its group, not the pool.
	byKey           map[int64][]*Item
	maxTransactions int
	typePool        uint8 // 0 - standard Tx, 1 - Escrow/delayed, 2 - MultiSign
	// pendingBySender is the sum of (fee+amount) of every pooled transaction per
	// sender. Admission uses it for the CUMULATIVE affordability check: a sender
	// with 11 QWD must not be able to pool thousands of individually-affordable
	// transactions that together need far more than its balance — that flood
	// filled the pool with junk that could never all be included and stalled
	// block production (incident 2026-09-08). Maintained under rwmutex on every
	// add / evict / remove.
	pendingBySender map[[common.AddressLength]byte]int64
	// pendingFees is, per sender of the main pool, the fees and the number of
	// its transactions in each fee class (SetFeeClass), kept with
	// pendingBySender.
	pendingFees map[[common.AddressLength]byte]*PendingFees
	// Recovery reveals (KEYS-12, revealProtection.go): one per identity
	// (revealOf), the oldest binds protected from eviction by price, the
	// other eligible ones waiting for a place (promotable).
	revealOf   map[[common.AddressLength]byte]*Item
	protectedQ revealWorstFirst
	promotable revealBestFirst
	// released holds the hashes of main-pool entries that left the pool
	// without being included (evicted, dropped, flushed). Their D0 bodies are
	// deleted by SweepReleasedBodies (audit 2026-12-04, D0 leak).
	released map[[common.HashLength]byte]struct{}
	// coverQueue: the hashes still to judge in the current round of the
	// post-block cover sweep (PruneUncovered); empty between rounds.
	coverQueue [][common.HashLength]byte
	// solicited holds, per body stored for a block being applied (an st
	// answer), the time until which the sweep keeps it (KeepSolicitedBody).
	solicited map[[common.HashLength]byte]solicitedBody
	// fallbackCharges holds the byte charge of every body bx stored for a
	// fallback slot or the verified run, one per hash (R4-NETWORK-01,
	// NETWORK-02); the per-payer tallies and totals of the two kinds are
	// apart.
	fallbackCharges map[[common.HashLength]byte]fallbackCharge
	fallbackByPayer map[int]int
	fallbackTotal   int
	runByPayer      map[int]int
	runTotal        int

	// held holds, per body a live block held until its second lists, its
	// hold record (HoldBodies).
	held map[[common.HashLength]byte]heldBody
	// provisional holds the hashes whose D0 body is a sync body that did
	// not verify when it arrived, with the origin of the mark (AUD5-3A-7,
	// StoreProvisionalBody); provisionalSlots counts the marks of the slot
	// share (FromSlot), the rest are the run's. A mark also lists the
	// sources whose body of the hash block application dropped (AUD5-3B-9).
	provisional      map[[common.HashLength]byte]provisionalMark
	provisionalSlots int
	// provisionalRunByPayer counts the run's marks per delegated account
	// (ProvisionalRunShare each, NETWORK-02).
	provisionalRunByPayer map[int]int
	rwmutex               sync.RWMutex
}

// txSpend is TxSpend for the pending-spend accounting (0 when it fails).
func txSpend(tx transactionsDefinition.Transaction) int64 {
	s, _ := TxSpend(tx)
	return s
}

// TxSpend is the balance a pooled transaction commits from its sender:
// fee + amount, CheckBlockTransfers' per-transaction debit, but never below
// 0 (stage 2C, spec section 2). A release - an unstake or a reward
// withdrawal, negative amount - may never apply (pacing, rewards spent
// meanwhile), so it is no credit for the sender's other pooled transactions;
// when it applies it pays its fee out of what it releases, in one step, so
// it commits only the part of its fee it does not cover. ok is false when
// the fee cannot be computed or the sum overflows.
func TxSpend(tx transactionsDefinition.Transaction) (int64, bool) {
	fee, err := tx.CalcFee()
	if err != nil {
		return 0, false
	}
	s, ok := common.AddInt64Checked(fee, tx.TxData.Amount)
	if !ok {
		return 0, false
	}
	return max(s, 0), true
}

// addPendingLocked / subPendingLocked keep pendingBySender in step with the
// pool contents. Both assume tp.rwmutex is already held.
func (tp *TransactionPool) addPendingLocked(tx transactionsDefinition.Transaction) {
	sk := tx.GetSenderAddress()
	tp.countFeeLocked(tx, 1)
	tp.pendingBySender[sk.ByteValue] += txSpend(tx)
	if tx.IsApproval() {
		tp.approvals[approvalSlot{tx.TxParam.MultiSignTx, sk.ByteValue}]++
	}
	if n, ok := tx.StakePosition(); ok && tp.typePool == 0 {
		tp.positions[positionSlot{sk.ByteValue, n}] = positionHold{[common.HashLength]byte(tx.GetHash().GetBytes()), common.GetHeight()}
	}
}

func (tp *TransactionPool) subPendingLocked(tx transactionsDefinition.Transaction) {
	sk := tx.GetSenderAddress()
	tp.countFeeLocked(tx, -1)
	k := sk.ByteValue
	if tx.IsApproval() {
		slot := approvalSlot{tx.TxParam.MultiSignTx, k}
		if tp.approvals[slot] <= 1 {
			delete(tp.approvals, slot)
		} else {
			tp.approvals[slot]--
		}
	}
	if n, ok := tx.StakePosition(); ok && tp.typePool == 0 {
		slot := positionSlot{k, n}
		if tp.positions[slot].hash == [common.HashLength]byte(tx.GetHash().GetBytes()) {
			delete(tp.positions, slot)
		}
	}
	tp.pendingBySender[k] -= txSpend(tx)
	if tp.pendingBySender[k] <= 0 {
		delete(tp.pendingBySender, k)
	}
}

// HasApproval reports whether a signer already has an approval of main in this pool.
func (tp *TransactionPool) HasApproval(main common.Hash, signer common.Address) bool {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	return tp.approvals[approvalSlot{main, signer.ByteValue}] > 0
}

// HasStakePosition reports whether the main pool holds a transaction on
// sender's staking position n (Transaction.StakePosition).
func (tp *TransactionPool) HasStakePosition(sender common.Address, n int) bool {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	_, ok := tp.positions[positionSlot{sender.ByteValue, n}]
	return ok
}

// StakePositionTip is our tip height when tx entered the main pool on its
// staking position; false when the position does not hold tx.
func (tp *TransactionPool) StakePositionTip(tx transactionsDefinition.Transaction) (int64, bool) {
	n, ok := tx.StakePosition()
	if !ok {
		return 0, false
	}
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	h, held := tp.positions[positionSlot{tx.GetSenderAddress().ByteValue, n}]
	if !held || h.hash != [common.HashLength]byte(tx.GetHash().GetBytes()) {
		return 0, false
	}
	return h.tip, true
}

// PendingSpend returns the total (fee+amount) of a sender's pooled transactions.
// Admission adds the candidate's cost to this and rejects if the sum exceeds the
// sender's confirmed balance, so no sender can pool more than it can pay for.
func (tp *TransactionPool) PendingSpend(sender []byte) int64 {
	var k [common.AddressLength]byte
	copy(k[:], sender)
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	return tp.pendingBySender[k]
}

func NewTransactionPool(maxTransactions int, typePool uint8) *TransactionPool {
	return &TransactionPool{
		approvals:             make(map[approvalSlot]int),
		positions:             make(map[positionSlot]positionHold),
		transactions:          make(map[[common.HashLength]byte]transactionsDefinition.Transaction),
		bannedTransactions:    make(map[[common.HashLength]byte]int),
		priorityQueue:         make(PriorityQueue, 0),
		minQueue:              make(minQueue, 0),
		byKey:                 map[int64][]*Item{},
		items:                 map[[common.HashLength]byte]*Item{},
		pendingBySender:       make(map[[common.AddressLength]byte]int64),
		pendingFees:           make(map[[common.AddressLength]byte]*PendingFees),
		revealOf:              make(map[[common.AddressLength]byte]*Item),
		released:              make(map[[common.HashLength]byte]struct{}),
		fallbackCharges:       make(map[[common.HashLength]byte]fallbackCharge),
		fallbackByPayer:       make(map[int]int),
		runByPayer:            make(map[int]int),
		solicited:             make(map[[common.HashLength]byte]solicitedBody),
		held:                  make(map[[common.HashLength]byte]heldBody),
		provisional:           make(map[[common.HashLength]byte]provisionalMark),
		provisionalRunByPayer: make(map[int]int),
		typePool:              typePool,
		maxTransactions:       maxTransactions,
	}
}
func (tp *TransactionPool) AddTransaction(tx transactionsDefinition.Transaction, hash2check common.Hash) bool {
	ok, _ := tp.AddTransactionEvicting(tx, hash2check)
	return ok
}

// Why AdmitTransaction pooled nothing (besides transactionsDefinition.
// ErrRevealKeyLimit).
var (
	// ErrAlreadyPooled: a transaction of this hash is pooled.
	ErrAlreadyPooled = errors.New("transaction already pooled")
	// ErrTxBanned: this node banned the hash (BanTransactionByHash).
	ErrTxBanned = errors.New("transaction banned by this node")
	// ErrApprovalPooled: the signer's approval of this main transaction is pooled.
	ErrApprovalPooled = errors.New("the signer's approval of this transaction is already pooled")
	// ErrPositionHeld: another operation on this staking position is pooled.
	ErrPositionHeld = errors.New("another operation on this staking position is pooled")
	// ErrUnaffordable: the sender's pooled spend and this transaction's
	// exceed its balance.
	ErrUnaffordable = errors.New("the sender's pooled transactions and this one exceed its balance")
	errHeldPoolFull = errors.New("escrow/multisig pool full")
	errUnknownPool  = errors.New("unknown pool type")
)

// AddTransactionEvicting is AddTransaction that also reports the hash of the
// entry a full main pool evicted to make room, or nil. The evicted entry can
// be tx itself, when it pays least: then tx is NOT in the pool although ok is
// true, and the caller must not store its body (audit 2026-12-04, D0 leak).
// An evicted entry's D0 body is released for SweepReleasedBodies. A hash
// already pooled is ok.
func (tp *TransactionPool) AddTransactionEvicting(tx transactionsDefinition.Transaction, hash2check common.Hash) (bool, []byte) {
	evicted, err := tp.add(tx, hash2check, nil)
	return err == nil || errors.Is(err, ErrAlreadyPooled), evicted
}

// AdmitTransaction is main-pool admission's insertion: AddTransactionEvicting
// that also refuses tx when its sender's pooled spend plus TxSpend(tx) would
// exceed balance - judged under the pool lock together with the insertion, so
// two admissions of one sender cannot both pass on the same pooled spend. A
// recovery reveal replacing its identity's pooled reveal does not count that
// one's spend (R4-KEYS-01). A non-nil error says why nothing was pooled; a nil
// error with evicted equal to tx's hash means tx paid least or was superseded.
func (tp *TransactionPool) AdmitTransaction(tx transactionsDefinition.Transaction, balance int64) (evicted []byte, err error) {
	return tp.add(tx, tx.Hash, &balance)
}

// add is AddTransactionEvicting, with the balance check when balance is set.
func (tp *TransactionPool) add(tx transactionsDefinition.Transaction, hash2check common.Hash, balance *int64) ([]byte, error) {
	var hash [common.HashLength]byte
	var evicted []byte
	copy(hash[:], tx.GetHash().GetBytes())
	// A reveal's bind height, read before the lock: it reads account state.
	var reveal *Item
	if tp.typePool == 0 && tx.IsRecoveryReveal() {
		bh, err := RevealBindHeightOf(tx, pubkeys.NoHeightLimit)
		if errors.Is(err, transactionsDefinition.ErrRevealKeyLimit) {
			return nil, err
		}
		if err == nil {
			reveal = revealItem(tx, bh)
		}
	}
	tp.rwmutex.Lock()
	// Bans gate ADMISSION to the main pool only. The escrow and multisig pools
	// hold transfers a block has already put on the chain; a node's own bans
	// (in memory, raised on its own failed block attempts, gone after a
	// restart) must not decide whether it settles them (audit 2026-11-12
	// F-POOL-02).
	if numBans, exists := tp.bannedTransactions[hash]; exists && tp.typePool == 0 {
		// Refuse once the ban count passes MaxNumberOfTxBans. Previously this
		// compared against NumberWhenWillBan (100) while BanTransactionByHash
		// deleted the counter at MaxNumberOfTxBans (50), so the count could
		// never reach 100 and every ban — bad tx, confirmed duplicate, owner
		// cancellation — was a no-op (QWID-2026-22).
		if numBans > common.MaxNumberOfTxBans {
			tp.rwmutex.Unlock()
			logger.GetLogger().Println("transaction not added. banned")
			tp.BanTransactionByHash(hash[:])
			return nil, ErrTxBanned
		}
	}
	if _, exists := tp.transactions[hash]; exists {
		tp.rwmutex.Unlock()
		return nil, ErrAlreadyPooled
	}
	if tp.typePool == 0 && tx.IsApproval() {
		if _, occupied := tp.approvals[approvalSlot{tx.TxParam.MultiSignTx, tx.TxParam.Sender.ByteValue}]; occupied {
			tp.rwmutex.Unlock()
			return nil, ErrApprovalPooled
		}
	}
	// One transaction per staking position (fix plan 01 C2): the next
	// one is admitted once this one is included or leaves the pool.
	if n, ok := tx.StakePosition(); ok && tp.typePool == 0 {
		if _, occupied := tp.positions[positionSlot{tx.GetSenderAddress().ByteValue, n}]; occupied {
			tp.rwmutex.Unlock()
			return nil, ErrPositionHeld
		}
	}
	if reveal != nil && errors.Is(tp.revealRoomLocked(reveal), ErrRevealSuperseded) {
		tp.rwmutex.Unlock()
		return hash[:], nil // superseded: not pooled
	}
	// The sender's affordability, before anything is dropped below: the
	// reveal this one replaces does not count.
	if balance != nil {
		sender := tx.GetSenderAddress().ByteValue
		pending := tp.pendingBySender[sender]
		if cur := tp.revealOf[sender]; reveal != nil && cur != nil {
			pending -= txSpend(cur.Transaction)
		}
		if total, ok := common.AddInt64Checked(pending, txSpend(tx)); !ok || total > *balance {
			tp.rwmutex.Unlock()
			return nil, ErrUnaffordable
		}
	}
	protect := false
	if reveal != nil {
		// One reveal per identity, the preferred one (KEYS-12, fix plan
		// 02): a replacement drops the identity's pooled reveal first.
		if cur := tp.revealOf[tx.GetSenderAddress().ByteValue]; cur != nil {
			evicted = append([]byte(nil), cur.value[:]...)
			tp.dropItemLocked(cur)
		}
		// A protected place, demoting the worst holder to a priced entry.
		if protect = tp.wouldProtect(reveal); protect && len(tp.protectedQ) == tp.protectCap() {
			tp.demoteLocked()
		}
	}
	tp.transactions[hash] = tx
	tp.addPendingLocked(tx)
	item := &Item{}
	if tp.typePool == uint8(0) {
		item = NewItem(tx, tx.GetGasPrice())
		if reveal != nil {
			item = reveal
			tp.addRevealLocked(item, protect)
		}
	} else if tp.typePool == uint8(1) {
		item = NewItem(tx, tx.GetHeight()+tx.TxData.EscrowTransactionsDelay)
	} else if tp.typePool == uint8(2) {
		item = NewItem(tx, common.GetInt64FromByte(hash2check.GetBytes()))
	} else {
		// Unlock before returning: this branch used to return while still
		// holding the write lock, which left the pool permanently locked
		// and froze every later pool operation — including the block
		// producer's PeekTransactions.
		tp.rwmutex.Unlock()
		logger.GetLogger().Println("not implemented, AddTransaction")
		return nil, errUnknownPool
	}

	heap.Push(&tp.priorityQueue, item)
	heap.Push(&tp.minQueue, item)
	tp.items[hash] = item
	if tp.typePool == 2 {
		tp.byKey[item.priority] = append(tp.byKey[item.priority], item)
	}
	if tp.priorityQueue.Len() > tp.maxTransactions {
		// The queue is a MAX-heap (basePool.Less), so heap.Pop removes the
		// HIGHEST-priority item — exactly the one PeekTransactions would
		// serve first for block inclusion. Evicting it handed an attacker
		// free censorship of all paying traffic and, for the escrow/multisig
		// pools, silently dropped consensus-critical pending settlements
		// (QWID-2026-20). Fix: evict the LOWEST-priority entry instead; and
		// for the escrow/multisig pools never evict at all — refuse the new
		// entry so no pending settlement is ever lost.
		if tp.typePool != 0 {
			tp.subPendingLocked(tx) // undo the add above; this entry is refused
			tp.removeItemLocked(item)
			delete(tp.transactions, hash)
			delete(tp.items, hash)
			tp.rwmutex.Unlock()
			logger.GetLogger().Println("escrow/multisign pool full: refusing new entry rather than evicting a pending settlement")
			return nil, errHeldPoolFull
		}
		// The cheapest entry not protected: protectCap leaves at least
		// half the capacity to priced competition.
		removed := tp.minQueue[0]
		tp.dropItemLocked(removed)
		evicted = append([]byte(nil), removed.value[:]...)
	}
	tp.rwmutex.Unlock()
	return evicted, nil
}

// Clear drops every pending transaction and the per-sender spend accounting,
// keeping the ban list. It is used when the active signature scheme changes:
// every pooled transaction was verified at admission under the PREVIOUS scheme
// and is invalid under the new one, so including any of them would build blocks
// that every up-to-date node rejects as a scheme mismatch (incident 2026-09-08).
// New transactions, signed under the new scheme, re-enter via gossip. Only the
// main unconfirmed pool is cleared this way — the escrow/multisig pools hold
// already-included transactions awaiting settlement and must NOT be dropped.
// FreeSlots reports how many more entries the pool takes.
func (tp *TransactionPool) FreeSlots() int {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	return max(tp.maxTransactions-tp.priorityQueue.Len(), 0)
}

func (tp *TransactionPool) Clear() int {
	tp.rwmutex.Lock()
	defer tp.rwmutex.Unlock()
	n := len(tp.transactions)
	for h := range tp.transactions {
		tp.releaseLocked(h)
	}
	tp.transactions = make(map[[common.HashLength]byte]transactionsDefinition.Transaction)
	clear(tp.approvals)
	clear(tp.positions) // review F3: Clear bypasses subPendingLocked
	tp.items = map[[common.HashLength]byte]*Item{}
	tp.priorityQueue = make(PriorityQueue, 0)
	tp.minQueue = make(minQueue, 0)
	tp.byKey = map[int64][]*Item{}
	tp.pendingBySender = make(map[[common.AddressLength]byte]int64)
	tp.pendingFees = make(map[[common.AddressLength]byte]*PendingFees)
	tp.revealOf = make(map[[common.AddressLength]byte]*Item)
	tp.protectedQ = nil
	tp.promotable = revealBestFirst{}
	return n
}

func (tp *TransactionPool) HasTransaction(hash []byte) bool {
	var h [common.HashLength]byte
	copy(h[:], hash)
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	_, exists := tp.transactions[h]
	return exists
}

// removeItemLocked takes an item out of both heaps. The caller holds the
// write lock.
func (tp *TransactionPool) removeItemLocked(item *Item) {
	if item.index >= 0 && item.index < len(tp.priorityQueue) && tp.priorityQueue[item.index] == item {
		heap.Remove(&tp.priorityQueue, item.index)
	}
	if item.minIndex >= 0 && item.minIndex < len(tp.minQueue) && tp.minQueue[item.minIndex] == item {
		heap.Remove(&tp.minQueue, item.minIndex)
	}
	if group, ok := tp.byKey[item.priority]; ok && tp.typePool == 2 {
		for i, it := range group {
			if it == item {
				group[i] = group[len(group)-1]
				group[len(group)-1] = nil
				group = group[:len(group)-1]
				break
			}
		}
		if len(group) == 0 {
			delete(tp.byKey, item.priority)
		} else {
			tp.byKey[item.priority] = group
		}
	}
	tp.removeRevealLocked(item)
}

// CopyMatching walks the first n queue entries by pointer, under the read
// lock, and copies a transaction only when keep accepts it. keep sees the
// queued transaction and the priority the pool sorts it by, in queue order,
// and must not re-enter the pool. What it refuses is not copied.
func (tp *TransactionPool) CopyMatching(n int, keep func(tx *transactionsDefinition.Transaction, priority int64) bool) []transactionsDefinition.Transaction {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	if n > len(tp.priorityQueue) {
		n = len(tp.priorityQueue)
	}
	var out []transactionsDefinition.Transaction
	for i := 0; i < n; i++ {
		item := tp.priorityQueue[i]
		if !keep(&item.Transaction, item.priority) {
			continue
		}
		tx, ok := tp.transactions[item.value]
		if !ok {
			continue
		}
		out = append(out, tx)
	}
	return out
}

// PoolMain is a main transaction's hash and sender. An expiry walk copies
// only this, never the transaction.
type PoolMain struct {
	Hash   common.Hash
	Sender [common.AddressLength]byte
}

// MainRefs walks the queue by pointer, under the read lock, and copies the
// hash and sender of each main transaction keep accepts. An approval is not
// a main transaction. keep must not re-enter the pool.
func (tp *TransactionPool) MainRefs(keep func(tx *transactionsDefinition.Transaction) bool) []PoolMain {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	accepts := func(tx *transactionsDefinition.Transaction) bool {
		if tx.TxParam.MultiSignTx != (common.Hash{}) {
			return false
		}
		return keep == nil || keep(tx)
	}
	n := 0
	for _, item := range tp.priorityQueue {
		if accepts(&item.Transaction) {
			n++
		}
	}
	if n == 0 {
		return nil
	}
	out := make([]PoolMain, 0, n)
	for _, item := range tp.priorityQueue {
		tx := &item.Transaction
		if !accepts(tx) {
			continue
		}
		out = append(out, PoolMain{Hash: tx.Hash, Sender: tx.TxParam.Sender.ByteValue})
	}
	return out
}

// transactionsInQueueOrder returns the transactions of items whose place in
// priorityQueue is below n, in that order. The caller holds the lock.
func (tp *TransactionPool) transactionsInQueueOrder(items []*Item, n int) []transactionsDefinition.Transaction {
	sort.Slice(items, func(i, j int) bool { return items[i].index < items[j].index })
	txs := make([]transactionsDefinition.Transaction, 0, len(items))
	for _, it := range items {
		if it.index < n {
			txs = append(txs, tp.transactions[it.value])
		}
	}
	return txs
}

// dropItemLocked takes a pooled entry out without inclusion and releases its
// D0 body (eviction, a superseded reveal). The caller holds the write lock.
func (tp *TransactionPool) dropItemLocked(item *Item) {
	tp.removeItemLocked(item)
	if tx, ok := tp.transactions[item.value]; ok {
		tp.subPendingLocked(tx)
	}
	delete(tp.transactions, item.value)
	delete(tp.items, item.value)
	tp.releaseLocked(item.value)
}

func (tp *TransactionPool) PeekTransactions(n int, heightOrHash int64) []transactionsDefinition.Transaction {

	hash := [common.HashLength]byte{}
	topTransactions := []transactionsDefinition.Transaction{}
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	if n > len(tp.transactions) {
		n = len(tp.transactions)
	}

	if tp.typePool == 0 {
		// S4-08: best-paying first (ties by hash, so the order is canonical),
		// not the heap array's arbitrary prefix. The escrow and multisig
		// pools keep their filter below unchanged: settlement depends on it.
		sorted := append([]*Item(nil), tp.priorityQueue...)
		sort.Slice(sorted, func(i, j int) bool {
			if sorted[i].priority != sorted[j].priority {
				return sorted[i].priority > sorted[j].priority
			}
			return bytes.Compare(sorted[i].value[:], sorted[j].value[:]) < 0
		})
		for i := 0; i < n && i < len(sorted); i++ {
			if tx, ok := tp.transactions[sorted[i].value]; ok {
				topTransactions = append(topTransactions, tx)
			}
		}
		return topTransactions
	}

	if tp.typePool == 2 {
		// The entries under the key, as the scan below found them in the
		// first n places of the queue (REV5-11).
		return tp.transactionsInQueueOrder(append([]*Item(nil), tp.byKey[heightOrHash]...), n)
	}

	for i := 0; i < n; i++ {
		if len(tp.priorityQueue) > i {
			transaction := *tp.priorityQueue[i]
			if tp.typePool == 0 {
				copy(hash[:], transaction.GetHash().GetBytes())
				topTransactions = append(topTransactions, tp.transactions[hash])
			} else if tp.typePool == 1 {
				if heightOrHash >= transaction.priority {
					copy(hash[:], transaction.GetHash().GetBytes())
					topTransactions = append(topTransactions, tp.transactions[hash])
				}
			} else if tp.typePool == 2 {
				if heightOrHash == transaction.priority {
					copy(hash[:], transaction.GetHash().GetBytes())
					topTransactions = append(topTransactions, tp.transactions[hash])
				}
			} else {
				logger.GetLogger().Println("not implemented, PeekTransactions")
			}

		}
	}

	return topTransactions
}

// PoolEntry is a pooled transaction together with the priority the pool sorts
// it by. What the priority means depends on the pool: gas price for the main
// pool, tx.Height+tx.TxData.EscrowTransactionsDelay for escrow, and a key
// derived from the multi-signature hash for multisig.
//
// The escrow priority is an ordering key, NOT a settlement height. That field
// is only set on a ModifyEscrow configuration transaction, so on an ordinary
// transfer it is zero and the key is just the transaction's own height.
// Settlement gates on the sender account's TransactionDelay instead — see
// blocks.EscrowMaturityHeight.
type PoolEntry struct {
	Transaction transactionsDefinition.Transaction
	Priority    int64
}

// PeekEntries returns up to n pooled entries without applying the
// priority filter that PeekTransactions uses.
//
// It exists for read-only callers such as the PEND RPC, which need to list
// what is waiting regardless of maturity. PeekTransactions cannot serve them:
// for the escrow pool it would hide transactions that have not matured, and
// for the multisig pool it matches priority by equality against a hash-derived
// key, so no height argument can ever match and pending multi-signature
// transactions came back as an empty list.
//
// Deliberately a separate method rather than a change to PeekTransactions:
// escrow settlement in blocks/processTransaction.go depends on that filter to
// decide which transactions are due, so its behaviour is consensus-critical
// and must not move.
func (tp *TransactionPool) PeekEntries(n int) []PoolEntry {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()

	if n > len(tp.priorityQueue) {
		n = len(tp.priorityQueue)
	}
	entries := make([]PoolEntry, 0, n)
	hash := [common.HashLength]byte{}
	for i := 0; i < n; i++ {
		item := *tp.priorityQueue[i]
		copy(hash[:], item.GetHash().GetBytes())
		tx, ok := tp.transactions[hash]
		if !ok {
			// The queue and the map are written together under the same lock,
			// so this cannot normally happen; skip rather than serve a zero
			// transaction to the wallet.
			continue
		}
		entries = append(entries, PoolEntry{Transaction: tx, Priority: item.priority})
	}
	return entries
}

func (tp *TransactionPool) RemoveTransactionByHash(hash []byte) {
	h := [common.HashLength]byte{}
	copy(h[:], hash)
	tp.rwmutex.Lock()
	if item, exists := tp.items[h]; exists {
		tp.removeItemLocked(item)
		if tx, ok := tp.transactions[h]; ok {
			tp.subPendingLocked(tx)
		}
		delete(tp.transactions, h)
		delete(tp.items, h)
	}
	tp.rwmutex.Unlock()
}

func (tp *TransactionPool) BanTransactionByHash(hash []byte) {
	h := [common.HashLength]byte{}
	copy(h[:], hash)
	tp.rwmutex.Lock()
	defer tp.rwmutex.Unlock()
	tp.bannedTransactions[h]++
	// Cap the counter instead of deleting it. Deleting recycled the count back
	// to zero before the refusal threshold could ever be reached, which is what
	// made bans ineffective (QWID-2026-22); the cap keeps a banned transaction
	// banned while still bounding the per-entry value.
	if tp.bannedTransactions[h] > common.NumberWhenWillBan {
		tp.bannedTransactions[h] = common.NumberWhenWillBan
	}
}

// BlockTransactionByHash bans hash outright: AddTransaction refuses it from
// now on. BanTransactionByHash counts encounters and refuses only past
// MaxNumberOfTxBans, which suits a transaction that may become valid later
// (an unpayable one, say); one that made its block invalid never will.
func (tp *TransactionPool) BlockTransactionByHash(hash []byte) {
	h := [common.HashLength]byte{}
	copy(h[:], hash)
	tp.rwmutex.Lock()
	defer tp.rwmutex.Unlock()
	tp.bannedTransactions[h] = common.NumberWhenWillBan
}

// BanCount is how many times hash was ban-counted (BanTransactionByHash;
// NumberWhenWillBan once blocked), 0 for a hash never banned.
func (tp *TransactionPool) BanCount(hash []byte) int {
	h := [common.HashLength]byte{}
	copy(h[:], hash)
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	return tp.bannedTransactions[h]
}

func (tp *TransactionPool) TransactionExists(hash []byte) bool {
	h := [common.HashLength]byte{}
	copy(h[:], hash)
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	_, exists := tp.transactions[h]
	return exists
}

func (tp *TransactionPool) GetTransactionByHash(hash []byte) (transactionsDefinition.Transaction, bool) {
	h := [common.HashLength]byte{}
	copy(h[:], hash)
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	tx, exists := tp.transactions[h]
	return tx, exists
}

func (tp *TransactionPool) NumberOfTransactions() int {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	return len(tp.transactions)
}
