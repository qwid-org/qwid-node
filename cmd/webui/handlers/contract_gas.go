package handlers

import (
	"errors"
	"fmt"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/rpc/contractreply"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// runsContract reports whether tx is a contract call or a deployment: data for
// a staking, recovery, cancellation or multisig transaction is no EVM input,
// and an escrow or multisig sender (acct, its ACCT reply) has its transfer held
// and runs none.
func runsContract(tx transactionsDefinition.Transaction, acct []byte) bool {
	var acc account.Account
	if acc.ReadReply(acct) == nil && acc.PolicyInForce() {
		return false
	}
	if n, err := account.IntDelegatedAccountFromAddress(tx.TxData.Recipient); err == nil && n > 0 {
		return false
	}
	_, cancels := tx.CancellationTarget()
	return len(tx.TxData.OptData) > 0 && tx.TxData.LockedAmount == 0 && !cancels && !common.IsRecoveryAddress(tx.TxData.Recipient) &&
		!transactionsDefinition.IsPolicyCancel(tx) && tx.TxParam.MultiSignTx == (common.Hash{})
}

// simulateRequest asks the node to try tx without sending it (RPC SIMU).
func simulateRequest(tx transactionsDefinition.Transaction) []byte {
	line := append([]byte("SIMU"), tx.TxParam.Sender.GetBytes()...)
	line = append(line, tx.TxData.Recipient.GetBytes()...)
	line = append(line, common.GetByteInt64(tx.TxData.Amount)...)
	line = append(line, common.GetByteInt64(tx.TxParam.Nonce)...)
	return append(line, tx.TxData.OptData...)
}

// trySimulate asks for the trial again a few times while the node is busy with
// a block or another contract.
func trySimulate(ask func() []byte) (reply []byte) {
	for i := 0; i < 4; i++ {
		if reply = ask(); string(reply) != common.RPCViewBusyReply {
			break
		}
		time.Sleep(simulateRetry)
	}
	return reply
}

var simulateRetry = 500 * time.Millisecond

// failingNote is what a quote says of a contract whose trial failed. The user
// may still send it: the next block has another random value, and maybe another
// state, than the trial.
func failingNote(err error) string {
	return "WARNING: " + err.Error() + " so far. If you send it anyway, it will most likely fail again and cost the whole fee."
}

// setContractGas declares the gas the node's trial run needed. A contract that
// fails is an error: sent, it would most likely only cost its fee. When the node could not
// try it (busy, or without SIMU) tx keeps its estimate and note says so.
func setContractGas(tx *transactionsDefinition.Transaction, reply []byte) (note string, err error) {
	r, perr := contractreply.Parse(contractreply.SIMU, reply)
	switch {
	case perr != nil || (r.Status == contractreply.OK && (r.Gas < tx.MinGasUsage() || r.Gas > common.MaxGasUsage)):
		return "The node could not try the contract, so the gas is a guess from its size: often much more than needed, sometimes too little.", nil
	case r.Status == contractreply.OK:
		tx.GasUsage = r.Gas
		return "", nil
	}
	why := "execution reverted"
	if r.Status == contractreply.Failed {
		why = string(r.Data)
	} else if m := blocks.RevertReason(r.Data); m != "" {
		why += fmt.Sprintf(": %q", m) // the contract wrote it
	}
	return "", fmt.Errorf("tried without sending it, the contract fails: %s. Nothing was sent", why)
}

// acceptedGas declares the gas the user accepted in a quote, so that the fee
// is the one they saw.
func acceptedGas(tx *transactionsDefinition.Transaction, gas int64) error {
	if gas < tx.MinGasUsage() || gas > common.MaxGasUsage {
		return errors.New("the gas is out of range: quote the transaction again")
	}
	tx.GasUsage = gas
	return nil
}
