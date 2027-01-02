package transactionsPool

import (
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// FeeClasses is how many fee classes a transaction may be in.
const FeeClasses = 3

// PendingFees is what one sender's pooled transactions pay, per fee class.
type PendingFees struct {
	Fees  [FeeClasses]int64
	Count [FeeClasses]int
}

// feeClass names the budget of an escrow or multisig account a transaction
// draws on. It depends on the transaction alone, so an entry leaves the class
// it joined. Package blocks, which owns the rule, sets it at its start.
var feeClass func(tx *transactionsDefinition.Transaction, fee int64) int

// SetFeeClass is called once, from an init function.
func SetFeeClass(f func(tx *transactionsDefinition.Transaction, fee int64) int) { feeClass = f }

// countFeeLocked adds tx to its sender's pending fees (by 1) or takes it out
// (by -1). A fee joined the pool only within its sender's balance, so the sums
// stay far from overflowing. Assumes tp.rwmutex is held.
func (tp *TransactionPool) countFeeLocked(tx transactionsDefinition.Transaction, by int) {
	if feeClass == nil || tp.typePool != 0 {
		return
	}
	fee, err := tx.CalcFee()
	if err != nil {
		return
	}
	class, k := feeClass(&tx, fee), tx.GetSenderAddress().ByteValue
	p, ok := tp.pendingFees[k]
	if !ok {
		p = &PendingFees{}
		tp.pendingFees[k] = p
	}
	p.Fees[class] += fee * int64(by)
	p.Count[class] += by
	if p.Count == ([FeeClasses]int{}) {
		delete(tp.pendingFees, k)
	}
}

// PendingFeesOf is what sender's pooled transactions pay.
func (tp *TransactionPool) PendingFeesOf(sender [common.AddressLength]byte) PendingFees {
	tp.rwmutex.RLock()
	defer tp.rwmutex.RUnlock()
	if p, ok := tp.pendingFees[sender]; ok {
		return *p
	}
	return PendingFees{}
}
