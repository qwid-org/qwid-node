package common

import (
	"strings"
	"testing"
	"time"
)

// An amount of a million digits was converted to a number before it was
// refused, which took most of a second of processor time per request.
func TestParseUnitsRefusesLongAmountsBeforeConverting(t *testing.T) {
	const n = 1_900_000 // about the website's request limit; converting it takes seconds
	start := time.Now()
	for _, text := range []string{strings.Repeat("9", n), "1" + strings.Repeat("0", n) + ".5"} {
		if v, err := ParseUnits(text, 8); err == nil || err.Error() != "amount is too large" {
			t.Fatalf("%d digits: %d, %v; want \"amount is too large\"", len(text), v, err)
		}
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("refusing two long amounts took %v", d)
	}
}

// The early refusal changes no answer: leading zeros still do not count, and
// the largest amount still passes.
func TestParseUnitsBoundaryAnswers(t *testing.T) {
	zeros := strings.Repeat("0", 1_000_000)
	for _, c := range []struct {
		text     string
		decimals uint8
		want     int64
	}{
		{zeros, 8, 0}, {zeros + "12", 8, 1_200_000_000}, {zeros + ".5", 8, 50_000_000},
		{"9223372036854775807", 0, 9223372036854775807}, {"0009223372036854775807", 0, 9223372036854775807},
		{"9.223372036854775807", 18, 9223372036854775807},
	} {
		if got, err := ParseUnits(c.text, c.decimals); err != nil || got != c.want {
			t.Errorf("%d characters, %d decimals: %d, %v; want %d", len(c.text), c.decimals, got, err, c.want)
		}
	}
	for _, text := range []string{"9223372036854775808", "10000000000000000000", "00010000000000000000000"} {
		if got, err := ParseUnits(text, 0); err == nil {
			t.Errorf("%s = %d, want refused", text, got)
		}
	}
}
