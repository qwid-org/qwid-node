package transactionsDefinition

import (
	"bytes"

	"github.com/qwid-org/qwid-node/common"
)

// TokenShaped reports whether OptData carries all five token selectors
// (name, symbol, decimals, balanceOf, transfer) anywhere - a byte search,
// decidable from the transaction alone. A successful top-level deployment of
// token-shaped OptData gets the registration views, so its declared floor
// carries their reserve (ImplicitViewReserve). Constructor arguments are part
// of OptData, so a non-token can be token-shaped: it pays the reserve and gets
// the views, identically on every node.
func TokenShaped(optData []byte) bool {
	for _, sel := range [][]byte{common.SelectorName, common.SelectorBalanceOf, common.SelectorTransfer,
		common.SelectorSymbol, common.SelectorDecimals} {
		if !bytes.Contains(optData, sel) {
			return false
		}
	}
	return true
}

// ImplicitViewReserve is the gas a transaction's implicit contract views may
// burn (stage 2D, EVM-02): DexViewsPerOrder views for a DEX order (its two
// balance views), TokenViewsPerDeploy for a deployment of token-shaped
// OptData (name, symbol, decimals), each ImplicitViewGas; else 0. It is part
// of MinGasUsage, so Verify, the block check, pool admission and the producer
// see it without running the EVM. A token-shaped deployment that never runs
// the EVM (an escrow or multisig sender) still pays it.
func (mt *Transaction) ImplicitViewReserve() int64 {
	if isDexOperation(mt.TxData.Recipient) {
		return common.DexViewsPerOrder * common.ImplicitViewGas
	}
	if mt.TxData.Recipient == common.EmptyAddress() && mt.runsEVM() && TokenShaped(mt.TxData.OptData) {
		return common.TokenViewsPerDeploy * common.ImplicitViewGas
	}
	return 0
}
