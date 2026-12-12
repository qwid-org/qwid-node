package main

import (
	"strings"
	"testing"
)

// R3-WEB-03 Low-2: every voucher issued is charged, so buy() first looks for
// the voucher it kept (an earlier attempt's, unexpired, covering the
// purchase) and asks for a proof and a new voucher only without one; the page
// says an unused voucher stays charged.
func TestSaleReusesKeptVoucher(t *testing.T) {
	js, err := staticFiles.ReadFile("static/sale.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(js)
	b := strings.Index(src, "async function buy()")
	if b < 0 {
		t.Fatal("no buy() in sale.js")
	}
	buy := src[b:]
	kept := strings.Index(buy, "keptVoucher(c, buyer, qwid, maxUsd)")
	proof := strings.Index(buy, "$('sale-proof').files[0]")
	checkout := strings.Index(buy, "postSale('checkout'")
	if kept < 0 || proof < kept || checkout < proof {
		t.Error("buy() does not look for its kept voucher before asking for a proof and a new voucher")
	}
	if !strings.Contains(src, "voucherKept = { key: voucherKey(c, buyer, qwid), maxUsd, voucher, expiry: Number(res.expiry) }") {
		t.Error("buy() does not keep the voucher it was issued")
	}
	if !strings.Contains(src, "even if you do not complete the purchase") {
		t.Error("the page does not say an unused voucher stays charged")
	}
	if !strings.Contains(src, "reuses it while it has more than 5 minutes left; a reload or a second tab asks for a new voucher, which is charged again") || strings.Contains(src, "a retry within the hour") {
		t.Error("the page does not say when a voucher is reused (the runbook's rule)")
	}
}
