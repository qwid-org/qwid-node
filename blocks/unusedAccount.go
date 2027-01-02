package blocks

import (
	"errors"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// ErrNoDexOperation: UnusedAccountRefusal refuses the transaction.
var ErrNoDexOperation = errors.New("delegated account 512 names no DEX operation: the amount would not move")

// UnusedAccountRefusal refuses a transaction to delegated account 512, DEX
// operation 0, which does not exist. Verify checks the shape of an order from
// 513 on, and application treats 512 as an order: it takes the fee, moves
// nothing, and the chain records a payment that never happened. The pool and
// the producer refuse one at every height; from policyFeeActivation a block
// carrying one is invalid (checkUnusedAccount).
func UnusedAccountRefusal(tx transactionsDefinition.Transaction) error {
	if n, err := account.IntDelegatedAccountFromAddress(tx.TxData.Recipient); err == nil && n == 512 {
		return ErrNoDexOperation
	}
	return nil
}

// checkUnusedAccount is the consensus rule on tx in the block at height.
func checkUnusedAccount(tx transactionsDefinition.Transaction, height int64) error {
	if !policyFeesBind(height) {
		return nil
	}
	return UnusedAccountRefusal(tx)
}
