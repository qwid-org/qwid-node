package blocks

import (
	"bytes"
	"sort"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// The reveal lane (audit 2026-12-05 KEYS-12, a mitigation). A recovery reveal
// publishes its secret; whoever copies it from the mempool can bind it and
// wait RecoveryBindDelayBlocks. The owner's head start is those blocks, and
// ordering the candidate by price alone let ~1,000 QWD of better-paying
// transfers keep a gas-price-1 reveal out for all of them, after which the
// copier's reveal took the identity. Producers therefore place usable reveals
// first - at most MaxRevealsPerBlock and RevealLaneGasShare, one per
// identity, chosen as the pool keeps it (transactionsDefinition.RevealPreferred,
// the oldest bind first) - and fill the rest by price.
//
// The lane is producer POLICY: a block ordering or omitting reveals otherwise
// stays valid. Since the bind epoch (KEYS-12, consensus) it no longer decides
// the copier's race for a commitment reveal: a bind made after S could be
// public lies outside its epoch's window (common.RecoveryBindWindowBlocks),
// so the copier's reveal is invalid on every node, never-apply here and in
// the pool (transactionsDefinition.ErrRevealBindOutsideEpoch). That narrows
// the class, it does not close it: address reveals, a minority-branch reveal,
// a lockout renewed at each epoch end and the other cases CLAUDE.md lists
// still rest on this policy. A consensus "oldest bind wins" rule would not
// help: bind tags are public in the mempool, so an attacker could pre-bind a
// copied tag and hold the older bind - the window instead admits only binds
// made before S could be public.

// MaxRevealsPerBlock bounds the reveals a producer places ahead of the
// priced transactions.
const MaxRevealsPerBlock = 100

// chooseReveals picks, per identity, the reveal a block at height may carry:
// the preferred one (transactionsDefinition.RevealPreferred, the pool's
// rule: the oldest bind, then lane-eligible, the higher price, the later
// height, the smaller hash; fix plan 02), so every producer and pool choose
// alike. It returns the chosen hashes with their bind heights. A reveal that cannot apply yet (its bind has not matured)
// stays pooled; one that never can on this chain - its commitment consumed
// or changed, its bind gone or expired, its account opened, its key
// registered - is dropped from the pool, so dead reveals do not sit in it,
// shielded from eviction by price, until they age out.
func chooseReveals(txs []transactionsDefinition.Transaction, height int64) map[common.Hash]int64 {
	best := map[[common.AddressLength]byte]transactionsDefinition.RevealRank{}
	heldBack := 0
	var fault error
	for _, tx := range txs {
		if !tx.IsRecoveryReveal() {
			continue
		}
		s := tx.GetSenderAddress().ByteValue
		var bh int64
		var err error
		// A failed read of the key registry is a local fault (AUD5-3A-2):
		// the reveal is not chosen - held back, pooled - and not dropped.
		if ferr := GuardLocalFault(func() { bh, err = transactionsDefinition.RevealBindHeight(tx, height-1) }); ferr != nil {
			heldBack++
			fault = ferr
			continue
		}
		if err != nil {
			// Left out either way; dropped only when it can never apply.
			if transactionsDefinition.RevealCanNeverApply(err) {
				logger.GetLogger().Printf("dropping recovery reveal %s from pool: %v", tx.Hash.GetHex(), err)
				transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
			}
			continue
		}
		r := transactionsDefinition.RankOfReveal(tx, bh)
		if cur, ok := best[s]; !ok || transactionsDefinition.RevealPreferred(r, cur) {
			best[s] = r
		}
	}
	noteProducerFilterFault(heldBack, "recovery reveal(s)", fault)
	chosen := make(map[common.Hash]int64, len(best))
	for _, r := range best {
		chosen[r.Hash] = r.BindHeight
	}
	return chosen
}

// laneOrder is the indices in txs of the lane-eligible reveals named in
// bindHeight, in the lane's order: oldest bind first, ties by hash. An address
// reveal whose sender also sends a commitment registration is not among them:
// the filter leaves it out of the block (withoutRevealsOfRegistrants), so it
// takes no room in the lane.
func laneOrder(txs []transactionsDefinition.Transaction, bindHeight map[common.Hash]int64) []int {
	registrants := map[[common.AddressLength]byte]bool{}
	for _, tx := range txs {
		if tx.IsCommitmentRegistration() {
			registrants[tx.GetSenderAddress().ByteValue] = true
		}
	}
	var lane []int
	for i, tx := range txs {
		if _, ok := bindHeight[tx.Hash]; ok && transactionsDefinition.RevealLaneEligible(tx) &&
			!(tx.IsAddressReveal() && registrants[tx.GetSenderAddress().ByteValue]) {
			lane = append(lane, i)
		}
	}
	sort.SliceStable(lane, func(a, b int) bool {
		x, y := txs[lane[a]].Hash, txs[lane[b]].Hash
		if bindHeight[x] != bindHeight[y] {
			return bindHeight[x] < bindHeight[y]
		}
		return bytes.Compare(x[:], y[:]) < 0
	})
	return lane
}

// revealsFirst moves the reveals named in bindHeight to the front, oldest bind
// first (ties by hash): at most MaxRevealsPerBlock of them, declaring
// together at most common.RevealLaneGasShare, each lane-eligible
// (transactionsDefinition.RevealLaneEligible, the predicate the pool's
// protection uses too). Everything else -
// reveals past the lane included - keeps its order and competes by price.
func revealsFirst(txs []transactionsDefinition.Transaction, bindHeight map[common.Hash]int64) []transactionsDefinition.Transaction {
	var lane []transactionsDefinition.Transaction
	var laneGas int64
	for _, i := range laneOrder(txs, bindHeight) {
		if len(lane) >= MaxRevealsPerBlock {
			break
		}
		if laneGas+txs[i].GasUsage > common.RevealLaneGasShare {
			continue
		}
		laneGas += txs[i].GasUsage
		lane = append(lane, txs[i])
	}
	if len(lane) == 0 {
		return txs
	}
	inLane := make(map[common.Hash]bool, len(lane))
	for _, tx := range lane {
		inLane[tx.Hash] = true
	}
	out := make([]transactionsDefinition.Transaction, 0, len(txs))
	out = append(out, lane...)
	for _, tx := range txs {
		if !inLane[tx.Hash] {
			out = append(out, tx)
		}
	}
	return out
}

// AssembleCandidate turns the pool's candidates for a block at height - best
// paying first, the pooled reveals among them - into the block's
// transactions: FilterUnbuildableTransactions, then the reveal lane, then the
// block's count and gas budgets.
//
// Gas-aware selection: validation caps a block's total gas at
// MaxGasUsagePerBlock (QWID-2026-11); selecting purely by COUNT produced
// candidates over that cap, which every node then rejected - and because
// nothing was evicted, the same over-budget set was re-selected every round
// and no node could produce a block (QWID-2026-38(a)). A transaction that
// does not fit is skipped, not the end of the block (KEYS-12): stopping there
// let one large transaction keep everything after it out.
func AssembleCandidate(txs []transactionsDefinition.Transaction, height int64) []transactionsDefinition.Transaction {
	// One bind-height read per pooled reveal (the pool holds one per
	// identity), shared by the filter and the lane.
	chosen := chooseReveals(txs, height)
	txs, lane := filterUnbuildable(txs, height, chosen)
	return fitCandidate(revealsFirst(txs, lane), common.MaxGasUsagePerBlock)
}

func fitCandidate(txs []transactionsDefinition.Transaction, gasLimit int64) []transactionsDefinition.Transaction {
	budgeted := make([]transactionsDefinition.Transaction, 0, len(txs))
	var gas int64
	// A same-block main may be left out by the gas budget. Its approvals
	// then wait with it unless the main already exists on the chain.
	included := make(map[common.Hash]bool)
	for _, tx := range txs {
		if len(budgeted) >= int(common.MaxTransactionsPerBlock) {
			break
		}
		g := tx.GasUsage
		if g < 0 {
			g = 0
		}
		if g > gasLimit-gas {
			continue // also a single transaction over the whole block budget
		}
		if tx.IsApproval() && !included[tx.TxParam.MultiSignTx] && !transactionsPool.PoolTxMultiSign.HasTransaction(tx.TxParam.MultiSignTx.GetBytes()) {
			continue
		}
		included[tx.Hash] = true
		gas += g
		budgeted = append(budgeted, tx)
	}
	return budgeted
}

// afterBlockPoolCleanup is the pool maintenance every node runs after
// applying block height: pooled recovery reveals that can no longer apply,
// or whose identity no longer holds their fee and amount, leave (KEYS-12,
// R4-KEYS-03; at most MaxProtectedReveals protected and as many unprotected
// ones checked per block), so do key
// registrations that can never verify again (final review I1, as many), and
// entries no block above height can include for their age - the producer
// filter's own rule, so a non-producer's pool ages out too (POOL-1, POOL-2;
// as many) - then the released D0 bodies are swept. The caller holds
// common.BlockMutex.
//
// A failed read of the key registry while judging (AUD5-3A-2) ends that
// prune with nothing more evicted - a transaction it could not judge stays
// pooled - and the rest of the cleanup still runs: the block is applied.
func afterBlockPoolCleanup(height int64) {
	if err := GuardLocalFault(func() {
		transactionsPool.PoolsTx.PruneDeadReveals(height, common.MaxProtectedReveals)
	}); err != nil {
		noteFilterFaultLine("LOCAL STORAGE FAULT in the post-block pool cleanup - pruning of dead recovery reveals stopped, nothing more evicted: %v", err)
	}
	if err := GuardLocalFault(func() {
		transactionsPool.PoolsTx.PruneDeadKeyRegistrations(height, common.MaxProtectedReveals)
	}); err != nil {
		noteFilterFaultLine("LOCAL STORAGE FAULT in the post-block pool cleanup - pruning of dead key registrations stopped, nothing more evicted: %v", err)
	}
	next := height + 1
	transactionsPool.PoolsTx.PruneAged(func(h int64) bool {
		return h < next && !TransactionHeightInWindow(h, next)
	}, common.MaxProtectedReveals)
	// A transaction its sender's balance no longer covers on its own - the
	// rule the producer filter evicts by - leaves on every node (audit
	// 2026-12-15 S7): a non-producer never runs that filter, so such entries
	// kept their places until they aged out, about a day. So does one an
	// escrow or multisig account may not send, or whose fee the account's
	// spent day leaves no room for (GHSA-73j6-pm88-3gwm): no block takes it
	// before the day is over. So does a registration replacing a key of such
	// an account (policyKeys.go). One block's worth is judged per block, round
	// the pool.
	if err := GuardLocalFault(func() {
		day := policyBudgets{} // of the chain alone; nothing is noted in it
		transactionsPool.PoolsTx.PruneUncovered(func(tx transactionsDefinition.Transaction) bool {
			sender := tx.GetSenderAddress().ByteValue
			if !account.SenderKnown(sender, tx.StakeReleaseID()) {
				return false
			}
			spend, ok := transactionsPool.TxSpend(tx)
			acc := account.GetAccount(sender, height)
			return !ok || spend > acc.Balance ||
				policyKeyRefusal(&tx, acc, height) != nil ||
				policyShapeRefusal(&tx, acc) != nil || !day.fits(&tx, acc, next)
		}, int(common.MaxTransactionsPerBlock))
	}); err != nil {
		noteFilterFaultLine("LOCAL STORAGE FAULT in the post-block pool cleanup - pruning of uncovered transactions stopped, nothing more evicted: %v", err)
	}
	transactionsPool.SweepAfterBlock()
}
