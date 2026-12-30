package core

import (
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Decimals of QWD.
const Decimals = 8

var amountText = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

// ParseAmount turns an amount as typed into base units, exactly
// (common.ParseUnits(text, 8)): digits with an optional fractional part of at
// most 8 digits, within int64. A sign, an exponent, a comma or a space is
// refused, never rounded.
func ParseAmount(text string) (int64, error) {
	if !amountText.MatchString(text) {
		return 0, errf(CodeAmountFormat, "an amount is digits with an optional decimal point")
	}
	whole, frac, _ := strings.Cut(text, ".")
	if len(frac) > Decimals {
		return 0, errf(CodeAmountFormat, "an amount has at most %d decimals", Decimals)
	}
	// Before the conversion, whose time grows faster than the text.
	whole = strings.TrimLeft(whole, "0")
	if len(whole) > 19 { // the digits of the largest int64
		return 0, errf(CodeAmountRange, "the amount is too large")
	}
	v, ok := new(big.Int).SetString("0"+whole+frac+strings.Repeat("0", Decimals-len(frac)), 10)
	if !ok || !v.IsInt64() {
		return 0, errf(CodeAmountRange, "the amount is too large")
	}
	return v.Int64(), nil
}

// FormatAmount writes base units as QWD without trailing zeros.
func FormatAmount(units int64) string {
	neg := units < 0
	u := uint64(units)
	if neg {
		u = -u
	}
	const one = 100000000
	s := strconv.FormatUint(u/one, 10)
	if frac := u % one; frac != 0 {
		f := strconv.FormatUint(frac, 10)
		s += "." + strings.TrimRight(strings.Repeat("0", Decimals-len(f))+f, "0")
	}
	if neg {
		s = "-" + s
	}
	return s
}
