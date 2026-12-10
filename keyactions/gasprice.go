package keyactions

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// DefaultGasPrice is the gas price a wallet signs at when the user gives none
// (fix plan 07, COORD-04; fix plan 02, G7).
const DefaultGasPrice int64 = 10

// GasPrice reads a gas price typed by the user: empty text is
// DefaultGasPrice, anything else a decimal integer from 1 to
// common.MaxGasPrice.
func GasPrice(text string) (int64, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return DefaultGasPrice, nil
	}
	p, err := strconv.ParseInt(text, 10, 64)
	if err != nil || p < 1 || p > common.MaxGasPrice {
		return 0, fmt.Errorf("gas price must be a whole number from 1 to %d", common.MaxGasPrice)
	}
	return p, nil
}

// priceOrDefault is a builder's price: 0 means DefaultGasPrice.
func priceOrDefault(p int64) int64 {
	if p == 0 {
		return DefaultGasPrice
	}
	return p
}

// Quote is a front end's answer to a fee request (a send with "quote" set):
// the transaction as it would be signed - its gas price, declared gas and the
// most it can pay, price x gas - before anything is signed or sent
// (COORD-04).
func Quote(tx transactionsDefinition.Transaction) map[string]interface{} {
	fee := tx.GasPrice * tx.GasUsage // at most MaxGasPrice x MaxGasUsage, ~1.4e12
	return map[string]interface{}{
		"quote":        true,
		"gasPrice":     tx.GasPrice,
		"gasUsage":     tx.GasUsage,
		"feeBaseUnits": fee,
		"fee": fmt.Sprintf("%d.%08d QWD (gas price %d x %d gas)",
			fee/100_000_000, fee%100_000_000, tx.GasPrice, tx.GasUsage),
	}
}

// DefiniteRefusal: the node refused the transaction ("transaction rejected:
// ...") or the request was never sent (clientrpc.NotSent), so sending it
// again - at a higher gas price when the pool is full - cannot pay twice. Any
// other answer (Timeout, no answer) leaves the outcome unknown: with no
// replacement by fee a second transaction would pay twice (COORD-04).
func DefiniteRefusal(err error) bool {
	return err != nil && (strings.HasPrefix(err.Error(), "transaction rejected") || clientrpc.NotSent(err))
}

// SubmitFailure is what a wallet tells its user after a TRAN that did not
// succeed, and whether it may offer to send the transaction again.
func SubmitFailure(err error) (string, bool) {
	if DefiniteRefusal(err) {
		return "Transaction rejected by node: " + err.Error() +
			". It was not taken: you may send it again (at a higher gas price if the pool is full).", true
	}
	return "The node did not confirm the transaction (" + err.Error() + "). It may still be pending: check Pending " +
		"before sending it again - a second transaction would pay its amount and fee twice.", false
}
