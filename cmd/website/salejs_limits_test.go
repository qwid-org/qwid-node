package main

import (
	"strings"
	"testing"
)

// A KYC voucher is charged when the checkout issues it, used or not
// (R3-WEB-03), and a USDC order pays for its approve: an order the sale
// contract refuses for its purchase limits (OutsideLimits) must be refused
// by the page first. quote() refuses an order surely below minUsd or above
// maxUsd, and buy() runs quote() before it reuses a kept voucher, asks for a
// new one or approves USDC - for ETH and USDC orders alike. Limits the page
// cannot read block nothing: the contract judges them at the purchase.
func TestSaleRefusesOrdersOutsideLimitsBeforeCheckout(t *testing.T) {
	js, err := staticFiles.ReadFile("static/sale.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(js)
	q := strings.Index(src, "async function quote()")
	b := strings.Index(src, "async function buy()")
	if q < 0 || b < 0 {
		t.Fatal("no quote() or buy() in sale.js")
	}
	quote := src[q:]
	quote = quote[:strings.Index(quote, "\n    }\n")]
	for _, rule := range []string{
		"Promise.all([sale.minUsd(), sale.maxUsd(), sale.priceUsd()]).catch(() => null)",
		"if ((qwd + 1n) * price <= minUsd * 100000000n) throw",
		"if (qwd * price > maxUsd * 100000000n) throw",
	} {
		if !strings.Contains(quote, rule) {
			t.Errorf("quote() does not judge the purchase limits as it must: no %q", rule)
		}
	}
	buy := src[b:]
	quoted := strings.Index(buy, "limits = await quote();")
	for _, step := range []string{"keptVoucher(c, buyer, qwid, maxUsd)", "postSale('checkout'", "usdc.approve(", "saleW.buyWithETH("} {
		if i := strings.Index(buy, step); quoted < 0 || i < quoted {
			t.Errorf("buy() reaches %s before quote() judged the limits", step)
		}
	}
}
