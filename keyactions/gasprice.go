package keyactions

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/qwid-org/qwid-node/common"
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
