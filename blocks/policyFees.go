package blocks

import (
	"errors"
	"fmt"
	"sync"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// The fees of an account with an escrow or multisig policy in force
// (GHSA-9mf4-xj55-c58m). The policy holds back a transaction's amount, never
// its fee: the fee is paid when a block includes the transaction, whatever
// becomes of it. One key could so destroy the coins the policy guards, up to
// MaxGasPrice x MaxGasUsage a transaction, with no approval and nothing left
// to cancel.
//
// From block policyFeeActivation on the rules are CONSENSUS: a block breaking
// one is invalid, and the sums are part of the account record, so of the state
// root (docs/superpowers/specs/2026-12-28-policy-fee-consensus-design.md).
// Below it they are node-local: the pool and the producer's filter apply them
// on this node's history, a block breaking them stays valid. The gas price is
// not bounded - it decides a transaction's place in a full pool - only the gas
// nothing uses, and what an account spends on fees in a day.
const (
	// policyMaxGas is the most gas a transaction of such an account declares.
	// None of them runs a contract. Exceptions: policyGasCap.
	policyMaxGas int64 = 100_000
	// policyFeeWindow is the "day" of the two budgets below, in blocks.
	policyFeeWindow = account.PolicyFeeWindow
	// policyDailyFees bounds the fees of one account in the window (500 QWD),
	// policyDailyCount its transactions - only below the activation height,
	// where it bounds what the sum reads.
	// Key registrations, recovery binds and dear cancellations have the same
	// again for themselves, so spending the first budget does not shut an
	// owner out of them.
	policyDailyFees  int64 = 500 * 100_000_000
	policyDailyCount       = 2000
	// policyFreeCancelFee: an escrow cancellation paying at most this
	// (0.1 QWD) is outside both budgets. Whoever stole the key could spend
	// them; the owner must still be able to cancel. From policyFeeActivation
	// on the ordinary budget pays for it in advance: every transfer held in
	// escrow counts as its fee plus this (policyCharge). A transfer is
	// cancelled once, so sending and cancelling in turn stays within it.
	policyFreeCancelFee int64 = 10_000_000
	// policyScanLimit and policyScanBytes bound what one sum reads: entries,
	// and the bytes of their bodies. An execution before the policy took
	// force may have left 64 KiB in each (GHSA-76p8-rpvc-vmjc); a day of the
	// account's own transactions is a few MB.
	policyScanLimit = 2*policyDailyCount + 1000
	policyScanBytes = 16 << 20
	// policyMemoSize and policyMemoItems bound the remembered sums.
	policyMemoSize  = 4096
	policyMemoItems = 1 << 20
)

// policyFeeActivation is the first block the rules bind. The live network
// changes at it without a new genesis, so it is NOT in the protocol constants
// and ProtocolVersion stays: either would give the network another ChainTag. A
// node without the rule leaves the chain at the first fee a policy account
// pays at or above it. A variable for the tests alone.
var policyFeeActivation int64 = 100_000

// policyFeesBind reports whether the rules are consensus in the block at height.
func policyFeesBind(height int64) bool { return height >= policyFeeActivation }

// PolicyFeeActivation is that block, for the operator's log.
func PolicyFeeActivation() int64 { return policyFeeActivation }

// SetPolicyFeeActivationForTest moves it and returns what restores it.
func SetPolicyFeeActivationForTest(height int64) func() {
	saved := policyFeeActivation
	policyFeeActivation = height
	return func() { policyFeeActivation = saved }
}

// policyCancelGasFactor: wallets declare this many times the minimum for an
// escrow cancellation (EVMGasEstimateHeadroom when the rule was fixed).
const policyCancelGasFactor = 10

// policyDeclaredGas is what wallets declare for a rescue transaction. It is
// part of the consensus rule and so not GasUsageEstimate, which may change.
func policyDeclaredGas(tx *transactionsDefinition.Transaction) int64 {
	gas := tx.MinGasUsage()
	if _, cancels := tx.CancellationTarget(); cancels {
		if gas > common.MaxGasUsage/policyCancelGasFactor {
			return common.MaxGasUsage
		}
		gas *= policyCancelGasFactor
	}
	return gas
}

// ErrPolicyFee: a rule of this file refuses the transaction.
var ErrPolicyFee = errors.New("escrow or multisig account")

const (
	feeFree     = iota // in no budget
	feeOrdinary        // transfers, stakes, approvals, withdrawals
	feeRescue          // key registrations, recovery binds, cancellations
)

// policyFeeClass is the budget tx of fee fee draws on. A reveal is free: it
// needs a matured bind and consumes its commitment.
func policyFeeClass(tx *transactionsDefinition.Transaction, fee int64) int {
	if tx.IsRecoveryReveal() {
		return feeFree
	}
	if _, ok := tx.CancellationTarget(); ok {
		if fee <= policyFreeCancelFee {
			return feeFree
		}
		return feeRescue
	}
	if tx.IsKeyRegistration() || tx.IsRecoveryBind() {
		return feeRescue
	}
	return feeOrdinary
}

// policyCharge is what tx of acc, paying fee in the block at height, takes
// from which budget: its fee, and for a transfer the block holds in escrow
// also the cheap cancellation it may get, which itself is counted nowhere.
func policyCharge(tx *transactionsDefinition.Transaction, acc account.Account, fee, height int64) (class int, charge int64, err error) {
	class = policyFeeClass(tx, fee)
	if class != feeFree && policyFeesBind(height) && transactionsDefinition.HeldPoolOf(*tx, acc) == transactionsDefinition.HeldEscrow {
		sum, ok := common.AddInt64Checked(fee, policyFreeCancelFee)
		if !ok {
			return class, 0, fmt.Errorf("%w: fee %d", ErrPolicyFee, fee)
		}
		fee = sum
	}
	return class, fee, nil
}

// policyGasCap is the most gas tx of acc may declare: policyMaxGas; for a
// registration, a recovery transaction or a cancellation what wallets declare
// for it (a MAYO-2 key alone needs about 500,000); and always enough to pay
// the hold fee at the highest price (ApplyHoldFee), which about a hundred
// signers push past policyMaxGas.
func policyGasCap(tx *transactionsDefinition.Transaction, acc account.Account) int64 {
	limit := policyMaxGas
	_, cancels := tx.CancellationTarget()
	if cancels || tx.IsKeyRegistration() || tx.IsRecoveryBind() || tx.IsRecoveryReveal() {
		limit = max(limit, policyDeclaredGas(tx))
	}
	if hold := transactionsDefinition.RequiredHoldFee(*tx, acc); hold > 0 {
		if need, ok := common.AddInt64Checked(tx.MinGasUsage(), hold); ok {
			limit = max(limit, (need-1)/common.MaxGasPrice+1)
		}
	}
	return limit
}

// policyShapeRefusal is what no later block changes about tx of acc: a DEX
// order, which execution skips for such an account, its fee paid for nothing;
// gas over the cap; a fee over a whole budget.
func policyShapeRefusal(tx *transactionsDefinition.Transaction, acc account.Account) error {
	if !acc.PolicyInForce() {
		return nil
	}
	if n, err := account.IntDelegatedAccountFromAddress(tx.TxData.Recipient); err == nil && n >= 512 {
		return fmt.Errorf("%w: it cannot trade on the DEX", ErrPolicyFee)
	}
	if limit := policyGasCap(tx, acc); tx.GasUsage > limit {
		return fmt.Errorf("%w: %d gas declared, at most %d (it runs no contracts)", ErrPolicyFee, tx.GasUsage, limit)
	}
	fee, err := tx.CalcFee()
	if err != nil {
		return err
	}
	if policyFeeClass(tx, fee) != feeFree && fee > policyDailyFees {
		return fmt.Errorf("%w: fee %d over the daily limit %d", ErrPolicyFee, fee, policyDailyFees)
	}
	return nil
}

// PolicyFeeRefusal is the pool's verdict on tx for a block at height: its
// shape, and the budgets with what the account's blocks of the last day took
// and what its pooled transactions will (GHSA-73j6-pm88-3gwm: uncounted, they
// filled the pool with fees no block could take that day).
// A failed read is raised as the storage fault: call it under GuardLocalFault.
func PolicyFeeRefusal(tx transactionsDefinition.Transaction, height int64) error {
	acc := account.GetAccount(tx.TxParam.Sender.ByteValue, height-1)
	if err := policyShapeRefusal(&tx, acc); err != nil {
		return err
	}
	budgets := policyBudgets{}
	if fee, err := tx.CalcFee(); acc.PolicyInForce() && err == nil && policyFeeClass(&tx, fee) != feeFree {
		budgets.of(tx.TxParam.Sender.ByteValue, acc, height).addPooled(tx.TxParam.Sender.ByteValue, acc, height)
	}
	if !budgets.fits(&tx, acc, height) {
		return fmt.Errorf("%w: its fees of the last %d blocks, with those still pooled, reach the daily limit %d", ErrPolicyFee, policyFeeWindow, policyDailyFees)
	}
	return nil
}

// ErrPolicyCall: PolicyCallRefusal refuses the transaction.
var ErrPolicyCall = errors.New("an escrow or multisig account cannot call a contract")

// PolicyCallRefusal refuses a contract call - data sent to an address holding
// code - from an account with an escrow or multisig policy in force
// (GHSA-c2h2-72j8-w5rx). EvaluateSCForBlock runs no contract for such a
// sender: the amount would be held and then moved to the contract, the call
// its owner and signers approved never made. Data sent to an address without
// code stays a payment, as from any account.
//
// Node-local, pool admission and the producer filter: a block carrying one
// stays valid. A failed read is raised as the storage fault: call it under
// GuardLocalFault.
func PolicyCallRefusal(tx transactionsDefinition.Transaction, height int64) error {
	// What the EVM would run for a sender without a policy: no cancellation,
	// registration, stake or DEX order.
	if !isContractCallTx(tx, account.Account{}, height) {
		return nil
	}
	if !account.GetAccount(tx.TxParam.Sender.ByteValue, height-1).PolicyInForce() {
		return nil
	}
	StateMutex.Lock()
	defer StateMutex.Unlock()
	code := State.GetCode(tx.TxData.Recipient)
	// A read outside block application must not grow the read cache.
	if err := State.DropCleanReads(); err != nil {
		localFault(err)
	}
	if len(code) > 0 {
		return fmt.Errorf("%w: %x", ErrPolicyCall, tx.TxData.Recipient.GetBytes())
	}
	return nil
}

// feeTally is what an account's transactions paid, per class.
type feeTally struct {
	fees  [3]int64
	count [3]int
}

func (t *feeTally) add(class int, fee int64) {
	sum, ok := common.AddInt64Checked(t.fees[class], fee)
	if !ok {
		sum = int64(^uint64(0) >> 1)
	}
	t.fees[class] = sum
	t.count[class]++
}

// addPooled counts sender's pooled transactions. For an escrow account under
// the consensus rule each ordinary one counts the cheap cancellation too
// (policyCharge), a stake with them: the pool may ask it to wait, never more.
func (t *feeTally) addPooled(sender [common.AddressLength]byte, acc account.Account, height int64) {
	p := transactionsPool.PoolsTx.PendingFeesOf(sender)
	for _, class := range []int{feeOrdinary, feeRescue} {
		fees, n := p.Fees[class], p.Count[class]
		if class == feeOrdinary && acc.TransactionDelay > 0 && policyFeesBind(height) {
			fees += int64(n) * policyFreeCancelFee
		}
		t.add(class, fees)
		t.count[class] += n - 1
	}
}

// pooledFeeClass is policyFeeClass for the pool's count. A fee over a whole
// budget, pooled before the policy took force, is in no block of the account:
// it waits for the cleanup and must not shut out what a block would take.
func pooledFeeClass(tx *transactionsDefinition.Transaction, fee int64) int {
	if fee > policyDailyFees {
		return feeFree
	}
	return policyFeeClass(tx, fee)
}

func init() { transactionsPool.SetFeeClass(pooledFeeClass) }

// policyBudgets is, per sender, the fees so far plus those of the block being
// judged or built: the account's own sums from policyFeeActivation on, this
// node's history below it.
type policyBudgets map[[common.AddressLength]byte]*feeTally

// of is sender's tally, from the chain alone when b does not hold it yet.
func (b policyBudgets) of(sender [common.AddressLength]byte, acc account.Account, height int64) *feeTally {
	t, ok := b[sender]
	if !ok {
		var day feeTally
		if policyFeesBind(height) {
			day.fees[feeOrdinary], day.fees[feeRescue] = acc.PolicyFeesAt(height)
		} else {
			day = feesOfDay(sender, height)
		}
		t = &day
		b[sender] = t
	}
	return t
}

func (b policyBudgets) fits(tx *transactionsDefinition.Transaction, acc account.Account, height int64) bool {
	if !acc.PolicyInForce() {
		return true
	}
	fee, err := tx.CalcFee()
	if err != nil {
		return false
	}
	class, charge, err := policyCharge(tx, acc, fee, height)
	if err != nil {
		return false
	}
	if class == feeFree {
		return true
	}
	t := b.of(tx.TxParam.Sender.ByteValue, acc, height)
	sum, ok := common.AddInt64Checked(t.fees[class], charge)
	return ok && sum <= policyDailyFees && (policyFeesBind(height) || t.count[class] < policyDailyCount)
}

// note counts tx, which fits accepted, into the candidate.
func (b policyBudgets) note(tx *transactionsDefinition.Transaction, acc account.Account, height int64) {
	if t, ok := b[tx.TxParam.Sender.ByteValue]; ok {
		if fee, err := tx.CalcFee(); err == nil {
			if class, charge, err := policyCharge(tx, acc, fee, height); err == nil {
				t.add(class, charge)
			}
		}
	}
}

// checkPolicyFees is the consensus rule on tx in the block at height, sender
// acc as its parent left it; b carries the block's earlier transactions. A
// policy takes force only at a block's end, so acc's stands for the whole
// block.
func (b policyBudgets) checkPolicyFees(tx *transactionsDefinition.Transaction, acc account.Account, height int64) error {
	if !policyFeesBind(height) || !acc.PolicyInForce() {
		return nil
	}
	if err := policyShapeRefusal(tx, acc); err != nil {
		return err
	}
	if !b.fits(tx, acc, height) {
		return fmt.Errorf("%w: its fees since block %d exceed %d", ErrPolicyFee, acc.PolicyFeeStart, policyDailyFees)
	}
	b.note(tx, acc, height)
	return nil
}

// chargePolicyFee counts the fee of tx, applied in the block at height, in its
// sender's record. It refuses nothing: the block check did.
func chargePolicyFee(tx *transactionsDefinition.Transaction, fee, height int64) error {
	sender := tx.TxParam.Sender.ByteValue
	if !policyFeesBind(height) || height <= 0 {
		return nil
	}
	acc := account.GetAccount(sender, height)
	if !acc.PolicyInForce() {
		return nil
	}
	class, charge, err := policyCharge(tx, acc, fee, height)
	if err != nil || class == feeFree {
		return err
	}
	return account.UpdateAccount(sender, height, func(a *account.Account) error {
		return a.AddPolicyFee(charge, class == feeRescue, height)
	})
}

// feesOfDay sums what sender's transactions paid in the policyFeeWindow
// blocks below height, from this node's history index. The inclusion mark
// dates each, never the height its sender stamped. What was read stays
// remembered, so the next height reads only the entries added since: a
// refused transaction, which costs its sender nothing, used to have the whole
// day read again at every height (GHSA-76p8-rpvc-vmjc). A day too long to
// read (policyScanLimit, policyScanBytes) spends the ordinary budget.
func feesOfDay(sender [common.AddressLength]byte, height int64) feeTally {
	unmarks := transactionsPool.InclusionsUndone()
	sent, _, _ := account.HistoryCounters(sender)
	from := height - policyFeeWindow
	hashAt := func(seq int64) (common.Hash, bool) {
		h, found, err := account.SentHashAt(sender, seq)
		if err != nil {
			panic(common.StorageError{Err: err})
		}
		return h, found
	}

	policyMemo.Lock()
	old, ok := policyMemo.m[sender]
	policyMemo.Unlock()
	if ok {
		newest, _ := hashAt(old.sent - 1)
		// Sound only on the same inclusions, history and a day it covers.
		ok = old.unmarks == unmarks && old.sent <= sent && newest == old.newest && old.from <= from
	}
	if !ok {
		old = policyDay{unmarks: unmarks}
	}

	next := policyDay{unmarks: unmarks, from: from, sent: old.sent, newest: old.newest, cut: old.cut, cutAt: old.cutAt}
	var added []paidFees // newest first
	complete, bytes := true, 0
	oldest := height
	for seq := sent - 1; seq >= old.sent; seq-- {
		if sent-seq > policyScanLimit || bytes > policyScanBytes {
			next.cut, next.cutAt = true, oldest
			old.paid = nil // older than what was not read
			break
		}
		h, found := hashAt(seq)
		if !found {
			continue
		}
		included, marked, err := transactionsPool.LookupIncludedTxHeight(h.GetBytes())
		if err != nil {
			panic(common.StorageError{Err: err})
		}
		if !marked {
			// Above every marked entry its block is still being stored: read
			// again next time (next.sent stays below it). Under one it is a
			// genesis transaction, which paid no fee.
			continue
		}
		if next.sent == old.sent {
			next.sent, next.newest = seq+1, h
		}
		if included < from {
			break
		}
		oldest = included
		tx, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionDBPrefix[:], h.GetBytes())
		if err != nil {
			complete = false
			continue
		}
		bytes += len(tx.OutputLogs) + len(tx.TxData.OptData) + 1024
		fee, err := tx.CalcFee()
		if err != nil {
			continue
		}
		class := policyFeeClass(&tx, fee)
		if n := len(added) - 1; n >= 0 && added[n].height == included && added[n].class == class {
			if sum, ok := common.AddInt64Checked(added[n].fees, fee); ok {
				added[n].fees = sum
				added[n].count++
				continue
			}
		}
		added = append(added, paidFees{height: included, class: class, fees: fee, count: 1})
	}
	for _, p := range old.paid {
		if p.height >= from {
			next.paid = append(next.paid, p)
		}
	}
	for i := len(added) - 1; i >= 0; i-- {
		next.paid = append(next.paid, added[i])
	}
	next.cut = next.cut && next.cutAt >= from

	var t feeTally
	for _, p := range next.paid {
		t.add(p.class, p.fees)
		t.count[p.class] += p.count - 1
	}
	if next.cut {
		t.count[feeOrdinary] = max(t.count[feeOrdinary], policyDailyCount)
	}
	if complete {
		policyMemo.Lock()
		policyMemo.items -= len(policyMemo.m[sender].paid)
		if len(policyMemo.m) >= policyMemoSize || policyMemo.items+len(next.paid) > policyMemoItems {
			clear(policyMemo.m)
			policyMemo.items = 0
		}
		policyMemo.m[sender] = next
		policyMemo.items += len(next.paid)
		policyMemo.Unlock()
	}
	return t
}

// paidFees is what count transactions of one class paid in one block.
type paidFees struct {
	height int64
	fees   int64
	class  int
	count  int
}

// policyDay is what feesOfDay read of one sender: entries below sent, the last
// of them newest, of the blocks from height from on. cut: entries older than
// height cutAt were not read. The paid slice is never changed once stored.
type policyDay struct {
	unmarks uint64
	sent    int64
	newest  common.Hash
	from    int64
	cut     bool
	cutAt   int64
	paid    []paidFees
}

// policyMemo remembers the days read; items counts their paid entries.
var policyMemo = struct {
	sync.Mutex
	m     map[[common.AddressLength]byte]policyDay
	items int
}{m: map[[common.AddressLength]byte]policyDay{}}
