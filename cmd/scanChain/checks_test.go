package main

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func addr(b byte) common.Address {
	a := common.Address{}
	a.ByteValue[19] = b
	a.ByteValue[5] = 0xAA // never a delegated account
	return a
}

func TestOutOfRangeFields(t *testing.T) {
	old := common.MaxTotalSupply
	common.MaxTotalSupply = 1000
	defer func() { common.MaxTotalSupply = old }()

	tx := transactionsDefinition.Transaction{}
	tx.TxData.Amount = 1000
	tx.TxData.LockedAmount = -1000
	if bad := outOfRangeFields(tx); len(bad) != 0 {
		t.Fatalf("values at the bound reported: %v", bad)
	}
	tx.TxData.Amount = -1001
	tx.TxData.LockedAmount = 1001
	tx.TxData.ReleasePerBlock = 1 << 62
	bad := outOfRangeFields(tx)
	if len(bad) != 3 || bad[0] != "Amount" || bad[1] != "LockedAmount" || bad[2] != "ReleasePerBlock" {
		t.Fatalf("want all three fields, got %v", bad)
	}
}

func TestIsDexOrder(t *testing.T) {
	tx := transactionsDefinition.Transaction{}
	tx.TxData.Recipient = common.GetDelegatedAccountAddress(600)
	if !isDexOrder(tx) {
		t.Fatal("delegated account 600 is a DEX order")
	}
	for _, n := range []int16{1, 255, 256, 511} {
		tx.TxData.Recipient = common.GetDelegatedAccountAddress(n)
		if isDexOrder(tx) {
			t.Fatalf("delegated account %d is not a DEX order", n)
		}
	}
	tx.TxData.Recipient = addr(1)
	if isDexOrder(tx) {
		t.Fatal("an ordinary address is not a DEX order")
	}
}

func TestBadTokenText(t *testing.T) {
	for _, s := range []string{"", "Token", "Żeton", "日本"} {
		if badTokenText(s) {
			t.Fatalf("%q reported", s)
		}
	}
	for _, s := range []string{"bad\xff", "was�bad"} {
		if !badTokenText(s) {
			t.Fatalf("%q not reported", s)
		}
	}
}

func TestGroupSettlements(t *testing.T) {
	a, b, c, d := addr(1), addr(2), addr(3), addr(4)
	all := []settlement{
		{Sender: a, Recipient: b, Due: 10}, // alone at 10
		{Sender: a, Recipient: b, Due: 20}, // 20: independent pair
		{Sender: c, Recipient: d, Due: 20},
		{Sender: a, Recipient: b, Due: 30}, // 30: chain a->b, b->c
		{Sender: b, Recipient: c, Due: 30},
		{Sender: a, Recipient: b, Due: 40}, // 40: one sender twice
		{Sender: a, Recipient: c, Due: 40},
		{Sender: a, Recipient: b, Due: 99}, // beyond the tip
		{Sender: b, Recipient: c, Due: 99},
		{Sender: a, Recipient: a, Due: 50}, // 50: a self-transfer beside an unrelated one
		{Sender: c, Recipient: d, Due: 50},
	}
	groups := groupSettlements(all, 60)
	want := []struct {
		h   int64
		dep bool
	}{{20, false}, {30, true}, {40, true}, {50, false}}
	if len(groups) != len(want) {
		t.Fatalf("want %d groups, got %+v", len(want), groups)
	}
	for i, w := range want {
		if groups[i].Height != w.h || groups[i].Dependent != w.dep || len(groups[i].Entries) != 2 {
			t.Fatalf("group %d: want height %d dependent %v, got %+v", i, w.h, w.dep, groups[i])
		}
	}
}
