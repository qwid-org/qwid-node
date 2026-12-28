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
	// policyScanLimit bounds the history entries one sum reads.
	policyScanLimit = 2*policyDailyCount + 1000
	// policyMemoSize bounds the remembered sums.
	policyMemoSize = 4096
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
// shape, and the budgets with what the account's blocks of the last day took.
// A failed read is raised as the storage fault: call it under GuardLocalFault.
func PolicyFeeRefusal(tx transactionsDefinition.Transaction, height int64) error {
	acc := account.GetAccount(tx.TxParam.Sender.ByteValue, height-1)
	if err := policyShapeRefusal(&tx, acc); err != nil {
		return err
	}
	if !(policyBudgets{}).fits(&tx, acc, height) {
		return fmt.Errorf("%w: its fees of the last %d blocks reach the daily limit %d", ErrPolicyFee, policyFeeWindow, policyDailyFees)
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

// policyBudgets is, per sender, the fees so far plus those of the block being
// judged or built: the account's own sums from policyFeeActivation on, this
// node's history below it.
type policyBudgets map[[common.AddressLength]byte]*feeTally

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
	sender := tx.TxParam.Sender.ByteValue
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
// blocks below height, newest first, from this node's history index. The
// inclusion mark dates each, never the height its sender stamped. A history
// longer than policyScanLimit in the window spends the ordinary budget.
func feesOfDay(sender [common.AddressLength]byte, height int64) feeTally {
	sent, _, _ := account.HistoryCounters(sender)
	newest, _, err := account.SentHashAt(sender, sent-1)
	if err != nil {
		panic(common.StorageError{Err: err})
	}
	key := policyMemoKey{sent: sent, newest: newest, height: height}
	policyMemo.Lock()
	if m, ok := policyMemo.m[sender]; ok && m.key == key {
		policyMemo.Unlock()
		return m.tally
	}
	policyMemo.Unlock()

	var t feeTally
	complete := true
	for seq := sent - 1; seq >= 0; seq-- {
		if sent-seq > policyScanLimit {
			t.count[feeOrdinary] = policyDailyCount
			break
		}
		h, found, err := account.SentHashAt(sender, seq)
		if err != nil {
			panic(common.StorageError{Err: err})
		}
		if !found {
			continue
		}
		included, marked, err := transactionsPool.LookupIncludedTxHeight(h.GetBytes())
		if err != nil {
			panic(common.StorageError{Err: err})
		}
		if marked && included < height-policyFeeWindow {
			break
		}
		if !marked {
			// Its block is being stored, or it is a genesis transaction.
			complete = false
			continue
		}
		tx, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionDBPrefix[:], h.GetBytes())
		if err != nil {
			complete = false
			continue
		}
		if fee, err := tx.CalcFee(); err == nil {
			t.add(policyFeeClass(&tx, fee), fee)
		}
	}
	if complete {
		policyMemo.Lock()
		if len(policyMemo.m) >= policyMemoSize {
			clear(policyMemo.m)
		}
		policyMemo.m[sender] = policyMemoEntry{key: key, tally: t}
		policyMemo.Unlock()
	}
	return t
}

type policyMemoKey struct {
	sent   int64
	newest common.Hash
	height int64
}

type policyMemoEntry struct {
	key   policyMemoKey
	tally feeTally
}

// policyMemo remembers the last sum per sender: every admission of the
// sender between two blocks asks for the same one.
var policyMemo = struct {
	sync.Mutex
	m map[[common.AddressLength]byte]policyMemoEntry
}{m: map[[common.AddressLength]byte]policyMemoEntry{}}
