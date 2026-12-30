package core

import "bytes"

// Contract transactions: a deployment (no recipient, the initcode as data) and
// a call (a contract, its calldata). The EVM runs on exactly the gas declared
// and the sender pays for all of it, so the caller names the gas: what
// POST /v1/contracts/simulate answered, or ContractGasEstimate without it.
const (
	// MaxContractGas is common.MaxGasUsage, the most one transaction declares.
	MaxContractGas = 13700000
	// MaxInitCode is params.MaxInitCodeSize, in bytes (EIP-3860).
	MaxInitCode = 49152

	initCodeWordGas  = 2      // params.InitCodeWordGas, per 32-byte word
	tokenViewReserve = 150000 // common.TokenViewsPerDeploy x common.ImplicitViewGas
	gasHeadroom      = 10     // common.EVMGasEstimateHeadroom
)

// tokenSelectors are common.Selector*: name, symbol, decimals, balanceOf,
// transfer.
var tokenSelectors = [][]byte{{0x06, 0xfd, 0xde, 0x03}, {0x95, 0xd8, 0x9b, 0x41}, {0x31, 0x3c, 0xe5, 0x67},
	{0x70, 0xa0, 0x82, 0x31}, {0x6a, 0xfd, 0x30, 0x7b}}

// dexPoolAddress is common.GetDexAccountAddress, which holds the DEX's coins.
var dexPoolAddress = [20]byte{0x01, 0x23, 0x45, 0x67, 0x89, 0x01, 0x23, 0x45, 0x67, 0x89,
	0x01, 0x23, 0x45, 0x67, 0x89, 0x01, 0x23, 0x45, 0x67, 0x89}

// cancelPrefix is transactionsDefinition.cancelTransactionPrefix: with a
// 32-byte hash behind it the node reads a cancellation, not contract input.
const cancelPrefix = "QWID_CANCEL_V1"

// viewReserve is Transaction.ImplicitViewReserve: a deployment whose code
// holds all five token selectors pays for the views that register the token.
func viewReserve(deploy bool, data []byte) int64 {
	if !deploy {
		return 0
	}
	for _, s := range tokenSelectors {
		if !bytes.Contains(data, s) {
			return 0
		}
	}
	return tokenViewReserve
}

// ContractMinGas is the least gas a deployment of data, or a call with it, may
// declare (Transaction.MinGasUsage).
func ContractMinGas(deploy bool, data []byte) int64 {
	gas := baseGas + gasPerByte*int64(len(data)) + viewReserve(deploy, data)
	if deploy {
		gas += initCodeWordGas * ((int64(len(data)) + 31) / 32)
	}
	return gas
}

// ContractGasEstimate is the node wallets' guess from the size alone
// (Transaction.GasUsageEstimate), for when no simulation is available. It can
// be too low for what the code does.
func ContractGasEstimate(deploy bool, data []byte) int64 {
	reserve := viewReserve(deploy, data)
	return min(MaxContractGas, reserve+gasHeadroom*(ContractMinGas(deploy, data)-reserve))
}

// Deploy builds and signs the deployment of initcode (the contract's creation
// code, its constructor's arguments behind it), sending it amount base units.
func (w *Wallet) Deploy(initcode []byte, amount, gas, gasPrice, height, sendingTime, nonce int64) (*Tx, error) {
	if len(initcode) > MaxInitCode {
		return nil, errf(CodeTxField, "the contract's code is %d bytes, at most %d are allowed", len(initcode), MaxInitCode)
	}
	return w.contractTx([20]byte{}, initcode, amount, gas, gasPrice, height, sendingTime, nonce)
}

// CallContract builds and signs a call of contract with calldata, sending it
// amount base units. Whether the address holds a contract only the chain knows.
func (w *Wallet) CallContract(contract [20]byte, calldata []byte, amount, gas, gasPrice, height, sendingTime, nonce int64) (*Tx, error) {
	if RecipientRefusal(contract, w.address) != "" || contract == dexPoolAddress {
		return nil, errf(CodeRecipientReserved, "this address is not a contract")
	}
	return w.contractTx(contract, calldata, amount, gas, gasPrice, height, sendingTime, nonce)
}

// contractTx is a contract transaction as the node's front ends build it; the
// zero address deploys.
func (w *Wallet) contractTx(to [20]byte, data []byte, amount, gas, gasPrice, height, sendingTime, nonce int64) (*Tx, error) {
	switch least := ContractMinGas(to == [20]byte{}, data); {
	case len(data) == 0:
		// The node would only move the coins and run no code.
		return nil, errf(CodeTxField, "no contract data")
	case len(data) == len(cancelPrefix)+32 && bytes.HasPrefix(data, []byte(cancelPrefix)):
		return nil, errf(CodeTxField, "this data is a cancellation, not contract input")
	case amount < 0 || amount >= maxStakeAmount:
		return nil, errf(CodeAmountRange, "the amount is out of range")
	case least > MaxContractGas:
		return nil, errf(CodeTxField, "the data is too long for one transaction")
	case gas < least || gas > MaxContractGas:
		return nil, errf(CodeTxField, "the gas must be %d..%d", least, MaxContractGas)
	}
	return w.build(fields{recipient: to, amount: amount, optData: data, delegatedForLocking: delegatedOne(), gas: gas},
		gasPrice, height, sendingTime, nonce)
}
