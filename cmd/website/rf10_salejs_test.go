package main

import (
	"strings"
	"testing"
)

// RF-10: buy() dropped its kept voucher as soon as the purchase was sent, so a
// purchase that reverted on chain (outside the limits, slippage, paused, cap)
// - which leaves the voucher unused - made the retry ask for a new voucher,
// charged again. The voucher is dropped only once the receipt shows the
// purchase (its Purchased event) or a revert names the voucher itself.
func TestSaleKeepsVoucherUntilThePurchaseIsOnChain(t *testing.T) {
	js, err := staticFiles.ReadFile("static/sale.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(js)
	b := strings.Index(src, "async function buy()")
	e := strings.Index(src, "async function refund(")
	if b < 0 || e < b {
		t.Fatal("no buy() in sale.js")
	}
	buy := src[b:e]
	wait := strings.Index(buy, "await tx.wait()")
	found := strings.Index(buy, "if (id === null) throw")
	catch := strings.LastIndex(buy, "} catch (e) {") // buy()'s own, after the log loop's
	if wait < 0 || found < wait || catch < found {
		t.Fatal("buy() no longer waits for the receipt and looks for the purchase id")
	}
	for at := 0; ; {
		i := strings.Index(buy[at:], "voucherKept = null")
		if i < 0 {
			break
		}
		at += i
		line := buy[strings.LastIndex(buy[:at], "\n")+1 : at+strings.Index(buy[at:], "\n")]
		switch {
		case at > found && at < catch:
		case at > catch && strings.Contains(line, "/Voucher/.test(revertOf(e)"):
		default:
			t.Errorf("buy() drops its voucher before the receipt shows the purchase: %q", strings.TrimSpace(line))
		}
		at += len("voucherKept = null")
	}
	if !strings.Contains(buy[found:catch], "voucherKept = null") {
		t.Error("buy() keeps a voucher the purchase used")
	}
	if !strings.Contains(buy[catch:], "if (/Voucher/.test(revertOf(e)?.name || '')) voucherKept = null") {
		t.Error("buy() keeps a voucher the contract refused")
	}
}
