package common

import (
	"fmt"
	"math"
)

// CoinToBaseUnits converts a decimal coin amount (e.g. 1.5 QWD) to integer base
// units, rounding to the nearest unit. WH-M4: the previous int64(amount*1e8)
// truncated toward zero, losing a base unit for values whose float
// representation fell just below the integer (e.g. 0.29 -> 28999999). Rounding
// removes that off-by-one for typical amounts. (Amounts above 2^53 base units
// still exceed float64 precision; a string-based amount API would be needed for
// exactness at that scale.)
func CoinToBaseUnits(amount float64) int64 {
	return int64(math.Round(amount * math.Pow10(int(Decimals))))
}

// maxCheckedCoinBaseUnits is the largest base-unit value a float64 holds
// exactly (2^53); a browser amount at or above it cannot be trusted.
const maxCheckedCoinBaseUnits = float64(1 << 53)

// CoinToBaseUnitsChecked converts a decimal coin amount typed into a browser
// to base units, or refuses it (AUD-M6). It refuses NaN and infinities,
// negative values, anything whose base-unit value is 2^53 or more (past exact
// float64 precision; the plain conversion even overflowed int64), more than
// Decimals decimals, and a positive value that rounds to 0 base units (which
// would turn e.g. a DEX price limit into "no limit"). Exactly 0 is returned
// as 0: callers that give 0 a meaning (0 = unlimited) keep it.
func CoinToBaseUnitsChecked(amount float64) (int64, error) {
	if math.IsNaN(amount) || math.IsInf(amount, 0) {
		return 0, fmt.Errorf("amount is not a number")
	}
	if amount < 0 {
		return 0, fmt.Errorf("amount must not be negative")
	}
	if amount == 0 {
		return 0, nil
	}
	x := amount * math.Pow10(int(Decimals))
	if x >= maxCheckedCoinBaseUnits {
		return 0, fmt.Errorf("amount is too large")
	}
	r := math.Round(x)
	if r < 1 {
		return 0, fmt.Errorf("amount is below the smallest unit (1e-%d)", int(Decimals))
	}
	// float noise (0.29*1e8) is a few ulps; a real extra decimal is >= 0.1 unit
	if math.Abs(x-r) > 1e-6+x*1e-15 {
		return 0, fmt.Errorf("amount has more than %d decimals", int(Decimals))
	}
	return int64(r), nil
}
