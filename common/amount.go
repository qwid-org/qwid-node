package common

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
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

// ToBaseUnitsChecked converts a decimal amount typed into a browser to the
// integer base units of an asset with the given number of decimals (a DEX
// token: its own decimals, up to 18; the coin uses CoinToBaseUnitsChecked).
// The float is read through its shortest round-trip decimal form, so the
// result is exact for any decimals, where amount*10^decimals in float64 is
// not (10^18 base units are far past 2^53). It refuses NaN and infinities,
// negative values, more fractional digits than the asset has, a positive
// value below one base unit, and a result beyond int64. Exactly 0 is 0.
func ToBaseUnitsChecked(amount float64, decimals uint8) (int64, error) {
	if math.IsNaN(amount) || math.IsInf(amount, 0) {
		return 0, fmt.Errorf("amount is not a number")
	}
	if amount < 0 {
		return 0, fmt.Errorf("amount must not be negative")
	}
	if amount == 0 {
		return 0, nil
	}
	v, err := ParseUnits(strconv.FormatFloat(amount, 'f', -1, 64), decimals)
	if err == nil && v <= 0 {
		return 0, fmt.Errorf("amount is below the smallest unit (1e-%d)", int(decimals))
	}
	return v, err
}

// unitsText is the one amount shape ParseUnits accepts.
var unitsText = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

// maxInt64Digits is the number of digits of the largest int64.
const maxInt64Digits = 19

// ParseUnits converts an amount as typed into a browser (R2-WEB-04) into the
// integer base units of an asset with the given decimals, exactly - no float
// on the way: digits with an optional fractional part, at most decimals
// fractional digits, within int64. Anything else - empty, a sign, an
// exponent, a comma, spaces - is refused. "0" is 0.
func ParseUnits(text string, decimals uint8) (int64, error) {
	if !unitsText.MatchString(text) {
		return 0, fmt.Errorf("amount must be digits with an optional decimal point, e.g. 1.5")
	}
	whole, frac, _ := strings.Cut(text, ".")
	if len(frac) > int(decimals) {
		if decimals == 0 {
			return 0, fmt.Errorf("amount must be a whole number")
		}
		return 0, fmt.Errorf("amount has more than %d decimals", int(decimals))
	}
	// Checked before the conversion, whose time grows faster than the text: a
	// million digits took most of a second. 10^19 is beyond int64 already.
	whole = strings.TrimLeft(whole, "0")
	if len(whole) > maxInt64Digits {
		return 0, fmt.Errorf("amount is too large")
	}
	v, ok := new(big.Int).SetString("0"+whole+frac+strings.Repeat("0", int(decimals)-len(frac)), 10)
	if !ok || !v.IsInt64() {
		return 0, fmt.Errorf("amount is too large")
	}
	return v.Int64(), nil
}

// DecimalText is an amount field of a browser request (R2-WEB-04, R2-WEB-05):
// a JSON string, or a JSON number kept as the literal text it was sent as -
// never read into a float64. An absent or null field is "".
type DecimalText string

func (d *DecimalText) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*d = DecimalText(s)
		return nil
	}
	if string(b) == "null" {
		*d = ""
		return nil
	}
	*d = DecimalText(b)
	return nil
}

// Units is ParseUnits of the text; an empty text (the field left out) is 0,
// for the fields where 0 means "none" (a DEX limit, a lock).
func (d DecimalText) Units(decimals uint8) (int64, error) {
	if d == "" {
		return 0, nil
	}
	return ParseUnits(string(d), decimals)
}

// CheckShape refuses a non-empty text that is not digits with an optional
// fractional part, before the asset's decimals are known.
func (d DecimalText) CheckShape() error {
	if d != "" && !unitsText.MatchString(string(d)) {
		return fmt.Errorf("amount must be digits with an optional decimal point, e.g. 1.5")
	}
	return nil
}

// AddInt64Checked returns a+b, and false when the sum does not fit an int64
// (audit 2026-12-05 COORD-06: fee+amount wrapped in the block check and pool
// admission, turning an unpayable transaction into a payable one).
func AddInt64Checked(a, b int64) (int64, bool) {
	s := a + b
	if (b > 0 && s < a) || (b < 0 && s > a) {
		return 0, false
	}
	return s, true
}
