package common

import (
	"math"
	"testing"
)

// TestCoinToBaseUnits verifies WH-M4: conversion rounds to the nearest base unit
// rather than truncating.
func TestCoinToBaseUnits(t *testing.T) {
	cases := []struct {
		in   float64
		want int64
	}{
		{1.0, 100000000},
		{1.5, 150000000},
		{0.29, 29000000}, // truncation used to yield 28999999
		{0.00000001, 1},
		{0, 0},
	}
	for _, c := range cases {
		if got := CoinToBaseUnits(c.in); got != c.want {
			t.Fatalf("CoinToBaseUnits(%v) = %d, want %d", c.in, got, c.want)
		}
	}
}

// AUD-M6: the checked conversion for amounts typed into a browser.
func TestCoinToBaseUnitsChecked(t *testing.T) {
	good := []struct {
		in   float64
		want int64
	}{
		{0, 0}, {1e-8, 1}, {0.29, 29000000}, {1, 100000000}, {1.5, 150000000},
		{123456.78901234, 12345678901234}, {1000000, 100000000000000},
	}
	for _, c := range good {
		got, err := CoinToBaseUnitsChecked(c.in)
		if err != nil || got != c.want {
			t.Fatalf("CoinToBaseUnitsChecked(%v) = %d, %v; want %d", c.in, got, err, c.want)
		}
	}
	bad := map[string]float64{
		"NaN": math.NaN(), "+Inf": math.Inf(1), "-Inf": math.Inf(-1),
		"negative": -1, "tiny negative": -1e-9,
		"2^53/1e8": float64(1<<53) / 1e8, "1e11": 1e11, "1e12": 1e12, "1e300": 1e300,
		"rounds to 0": 4e-9, "below 1 unit": 1e-9,
		"9 decimals": 1.000000001, "9 decimals above 1 unit": 0.000000015,
	}
	for name, in := range bad {
		if got, err := CoinToBaseUnitsChecked(in); err == nil {
			t.Fatalf("%s: CoinToBaseUnitsChecked(%v) = %d, want an error", name, in, got)
		}
	}
}

// DEX token amounts are scaled by the token's own decimals, not the coin's.
func TestToBaseUnitsCheckedUsesDecimals(t *testing.T) {
	cases := []struct {
		amount   float64
		decimals uint8
		want     int64
	}{
		{1, 2, 100},
		{1.25, 2, 125},
		{0.01, 2, 1},
		{3, 0, 3},
		{1, 18, 1000000000000000000},
		{2, 8, 200000000},
	}
	for _, c := range cases {
		got, err := ToBaseUnitsChecked(c.amount, c.decimals)
		if err != nil || got != c.want {
			t.Fatalf("ToBaseUnitsChecked(%v, %d) = %d, %v; want %d", c.amount, c.decimals, got, err, c.want)
		}
	}
	for _, c := range []struct {
		amount   float64
		decimals uint8
	}{
		{0.001, 2}, // more decimals than the token has
		{0.5, 0},   // a 0-decimal token has no fractions
		{100, 18},  // 1e20 base units: beyond int64
		{-1, 2},
	} {
		if _, err := ToBaseUnitsChecked(c.amount, c.decimals); err == nil {
			t.Fatalf("ToBaseUnitsChecked(%v, %d) must be refused", c.amount, c.decimals)
		}
	}
}

// AddInt64Checked reports a wrap instead of returning it (audit 2026-12-05
// COORD-06: fee+amount wrapped in the block check and pool admission).
func TestAddInt64Checked(t *testing.T) {
	cases := []struct {
		a, b int64
		sum  int64
		ok   bool
	}{
		{1, 2, 3, true},
		{math.MaxInt64, 0, math.MaxInt64, true},
		{math.MaxInt64, 1, 0, false},
		{100_000, math.MaxInt64, 0, false},
		{math.MinInt64, -1, 0, false},
		{math.MinInt64, 0, math.MinInt64, true},
		{math.MaxInt64, math.MinInt64, -1, true},
		{-5, 3, -2, true},
	}
	for _, c := range cases {
		sum, ok := AddInt64Checked(c.a, c.b)
		if ok != c.ok || (ok && sum != c.sum) {
			t.Errorf("AddInt64Checked(%d, %d) = (%d, %v), want (%d, %v)", c.a, c.b, sum, ok, c.sum, c.ok)
		}
	}
}
