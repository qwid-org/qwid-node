package blocks

import (
	"bytes"
	"sort"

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
// identity, the oldest bind of each identity winning - and fill the rest by
// price.
//
// Producer POLICY only: no validity rule changes, so a block ordering or
// omitting reveals otherwise stays valid, and the head start holds only while
// honest producers make the blocks. A consensus "oldest bind wins" rule would
// not help: bind tags are public in the mempool, so an attacker could pre-bind
// a copied tag and hold the older bind.

// MaxRevealsPerBlock bounds the reveals a producer places ahead of the
// priced transactions.
const MaxRevealsPerBlock = 100

// chooseReveals picks, per identity, the reveal a block at height may carry:
// the one whose bind is oldest, ties broken by the smaller transaction hash
// so every producer chooses alike. It returns the chosen hashes with their
// bind heights. A reveal that cannot apply yet (its bind has not matured)
// stays pooled; one that never can on this chain - its commitment consumed
// or changed, its bind gone or expired, its account opened, its key
// registered - is dropped from the pool, so dead reveals do not sit in it,
// shielded from eviction by price, until they age out.
func chooseReveals(txs []transactionsDefinition.Transaction, height int64) map[common.Hash]int64 {
	type pick struct {
		hash   common.Hash
		height int64
	}
	best := map[[common.AddressLength]byte]pick{}
	for _, tx := range txs {
		if !tx.IsRecoveryReveal() {
			continue
		}
		s := tx.GetSenderAddress().ByteValue
		bh, err := transactionsDefinition.RevealBindHeight(tx, height-1)
		if err != nil {
			// Left out either way; dropped only when it can never apply.
			if transactionsDefinition.RevealCanNeverApply(err) {
				logger.GetLogger().Printf("dropping recovery reveal %s from pool: %v", tx.Hash.GetHex(), err)
				transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
			}
			continue
		}
		cur, ok := best[s]
		if !ok || bh < cur.height || (bh == cur.height && bytes.Compare(tx.Hash.GetBytes(), cur.hash.GetBytes()) < 0) {
			best[s] = pick{tx.Hash, bh}
		}
	}
	chosen := make(map[common.Hash]int64, len(best))
	for _, p := range best {
		chosen[p.hash] = p.height
	}
	return chosen
}

// revealsFirst moves the reveals named in bindHeight to the front, oldest bind
// first (ties by hash): at most MaxRevealsPerBlock of them, declaring
// together at most common.RevealLaneGasShare, each lane-eligible
// (transactionsDefinition.RevealLaneEligible, the predicate the pool's
// protection uses too). Everything else -
// reveals past the lane included - keeps its order and competes by price.
func revealsFirst(txs []transactionsDefinition.Transaction, bindHeight map[common.Hash]int64) []transactionsDefinition.Transaction {
	var lane []transactionsDefinition.Transaction
	for _, tx := range txs {
		if _, ok := bindHeight[tx.Hash]; ok && transactionsDefinition.RevealLaneEligible(tx) {
			lane = append(lane, tx)
		}
	}
	if len(lane) == 0 {
		return txs
	}
	sort.SliceStable(lane, func(i, j int) bool {
		hi, hj := bindHeight[lane[i].Hash], bindHeight[lane[j].Hash]
		if hi != hj {
			return hi < hj
		}
		return bytes.Compare(lane[i].Hash.GetBytes(), lane[j].Hash.GetBytes()) < 0
	})
	taken := lane[:0]
	var laneGas int64
	for _, tx := range lane {
		if len(taken) >= MaxRevealsPerBlock {
			break
		}
		if laneGas+tx.GasUsage > common.RevealLaneGasShare {
			continue
		}
		laneGas += tx.GasUsage
		taken = append(taken, tx)
	}
	lane = taken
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
	txs = filterUnbuildable(txs, height, chosen)
	txs = revealsFirst(txs, chosen)
	budgeted := make([]transactionsDefinition.Transaction, 0, len(txs))
	var gas int64
	for _, tx := range txs {
		if len(budgeted) >= int(common.MaxTransactionsPerBlock) {
			break
		}
		g := tx.GasUsage
		if g < 0 {
			g = 0
		}
		if gas+g > common.MaxGasUsagePerBlock {
			continue // also a single transaction over the whole block budget
		}
		gas += g
		budgeted = append(budgeted, tx)
	}
	return budgeted
}

// afterBlockPoolCleanup is the pool maintenance every node runs after
// applying block height: pooled recovery reveals that can no longer apply
// leave (KEYS-12, at most MaxProtectedReveals checked per block), so do key
// registrations that can never verify again (final review I1, as many), then
// the released D0 bodies are swept. The caller holds common.BlockMutex.
func afterBlockPoolCleanup(height int64) {
	transactionsPool.PoolsTx.PruneDeadReveals(height, common.MaxProtectedReveals)
	transactionsPool.PoolsTx.PruneDeadKeyRegistrations(height, common.MaxProtectedReveals)
	transactionsPool.SweepAfterBlock()
}
