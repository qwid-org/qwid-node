package main

import (
	"strings"
	"testing"
)

// saleJSSource is the Buy QWD page. The checks below read that source.
func saleJSSource(t *testing.T) string {
	t.Helper()
	js, err := staticFiles.ReadFile("static/sale.js")
	if err != nil {
		t.Fatal(err)
	}
	return string(js)
}

// saleFunc returns one function of the page, from its signature through the
// line before the next function at the same indent.
func saleFunc(t *testing.T, src, sig string) string {
	t.Helper()
	b := strings.Index(src, sig)
	if b < 0 {
		t.Fatalf("no %s in sale.js", sig)
	}
	rest := src[b+len(sig):]
	e := len(rest)
	for _, mark := range []string{"\n    function ", "\n    async function "} {
		if i := strings.Index(rest, mark); i >= 0 && i < e {
			e = i
		}
	}
	return src[b : b+len(sig)+e]
}

// A wallet speed-up of the same purchase makes tx.wait() reject with
// TRANSACTION_REPLACED and the replacement's mined receipt. That receipt
// and the ordinary one are both read by purchaseIdOf. A receipt that did
// not succeed stays on the error path.
func TestSaleReplacedReceiptFeedsTheSharedParser(t *testing.T) {
	buy := saleFunc(t, saleJSSource(t), "async function buy()")
	repl := strings.Index(buy, "e.code === 'TRANSACTION_REPLACED'")
	assigned := strings.Index(buy, "receipt = e.receipt")
	call := strings.Index(buy, "purchaseIdOf(")
	wait := strings.Index(buy, "receipt = await tx.wait()")
	if wait < 0 || repl < wait || assigned < repl || call < assigned {
		t.Fatalf("buy() does not parse e.receipt through purchaseIdOf (wait %d, replaced %d, receipt %d, call %d)", wait, repl, assigned, call)
	}
	if !strings.Contains(buy, "e.receipt.status === 1") {
		t.Error("buy() accepts a replaced transaction whose receipt did not succeed")
	}
	if strings.Contains(buy, "for (const log of") {
		t.Error("buy() parses receipt logs itself instead of purchaseIdOf")
	}
	fn := saleFunc(t, saleJSSource(t), "function purchaseIdOf(")
	if !strings.Contains(fn, "receipt.logs") || !strings.Contains(fn, "ev.name === 'Purchased'") {
		t.Error("purchaseIdOf does not read Purchased from the receipt logs")
	}
}

// The purchase number is shown before buy() stores it. A storage failure
// adds the note that tells the buyer to write the number down.
func TestSaleShowsPurchaseBeforeSavingIt(t *testing.T) {
	buy := saleFunc(t, saleJSSource(t), "async function buy()")
	show := strings.Index(buy, "setSaleAlert(pendingText, false)")
	save := strings.Index(buy, "rememberId(")
	item := strings.Index(buy, "localStorage.setItem")
	if show < 0 || save < 0 || show > save {
		t.Fatalf("setSaleAlert of the purchase id comes after the save (show %d, rememberId %d)", show, save)
	}
	if item >= 0 && item < show {
		t.Errorf("localStorage.setItem in buy() at %d precedes setSaleAlert at %d", item, show)
	}
	if !strings.Contains(buy, "Note the purchase number: this browser could not save it.") {
		t.Error("buy() does not tell the buyer to note the purchase number when storage fails")
	}
}

// rememberId must not throw: a full or private-mode store used to replace
// the purchase alert with the storage exception.
func TestSaleRememberIdCatchesStorageErrors(t *testing.T) {
	fn := saleFunc(t, saleJSSource(t), "function rememberId(")
	tryAt := strings.Index(fn, "try {")
	setAt := strings.Index(fn, "localStorage.setItem")
	if tryAt < 0 || setAt < tryAt {
		t.Fatalf("rememberId does not wrap localStorage.setItem in try (try %d, setItem %d)", tryAt, setAt)
	}
	if !strings.Contains(fn[tryAt:], "catch") {
		t.Error("rememberId has no catch around localStorage.setItem")
	}
}

// A poll tick while refreshAll is running returns before it loads or draws.
func TestSaleRefreshAllHasInFlightGuard(t *testing.T) {
	fn := saleFunc(t, saleJSSource(t), "async function refreshAll()")
	guard := strings.Index(fn, "if (refreshRunning) return;")
	load := strings.Index(fn, "loadConfig()")
	if guard < 0 || (load >= 0 && guard > load) {
		t.Fatalf("refreshAll has no in-flight guard before it loads (guard %d, load %d)", guard, load)
	}
}

// A Confirmed purchase whose QWID transaction hash is already stored skips
// queryFilter. A purchase this page sent is queried from its own block;
// every other id still starts at block 0. The hash lives beside the id
// list, which stays a list of decimal ids.
func TestSaleConfirmedSkipsCachedHash(t *testing.T) {
	src := saleJSSource(t)
	qf := strings.Index(src, "sale.queryFilter(sale.filters.Confirmed(")
	if qf < 0 {
		t.Fatal("no Confirmed queryFilter")
	}
	status := strings.LastIndex(src[:qf], "status === 3")
	if status < 0 {
		t.Fatal("Confirmed queryFilter is outside the confirmed status")
	}
	branch := src[status:qf]
	if !strings.Contains(branch, "confirmedHashOf(") || !strings.Contains(branch, "if (known)") {
		t.Error("queryFilter for Confirmed is not skipped when a cached hash exists")
	}
	call := src[qf:]
	if nl := strings.Index(call, "\n"); nl >= 0 {
		call = call[:nl]
	}
	if strings.Contains(call, ", 0,") {
		t.Error("queryFilter for Confirmed always starts at block 0")
	}
	scan := saleFunc(t, src, "async function scanConfirmed(")
	if !strings.Contains(call, "from, to)") || !strings.Contains(scan, "const from = confirmedFromBlock(c, id)") {
		t.Error("queryFilter for Confirmed ignores a stored purchase block")
	}
	buy := saleFunc(t, src, "async function buy()")
	if !strings.Contains(buy, "receipt.blockNumber") {
		t.Error("buy() does not store the purchase block")
	}
	if !strings.Contains(src, "storageKey(c) + ':extra'") {
		t.Error("the confirmed hash is not stored under its own key")
	}
	ids := saleFunc(t, src, "function storedIds(")
	if !strings.Contains(ids, "/^[0-9]+$/") {
		t.Error("the purchase id list no longer keeps decimal ids")
	}
}
