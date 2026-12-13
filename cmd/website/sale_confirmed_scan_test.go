package main

import (
	"strings"
	"testing"
)

// A Confirmed purchase is scanned in a fixed block range from the later of
// the deployment block and the purchase block, not from block 0 through latest.
func TestSaleConfirmedQueryIsBounded(t *testing.T) {
	src := saleJSSource(t)
	if !strings.Contains(src, "CONFIRMED_RANGE = 10000") {
		t.Error("confirmed log query has no 10000-block range")
	}
	call := confirmedQueryLine(t, src)
	if strings.Contains(call, "'latest'") {
		t.Error("confirmed queryFilter runs to latest")
	}
	fn := saleFunc(t, src, "function confirmedFromBlock(")
	if !strings.Contains(fn, "deployBlock") || !strings.Contains(fn, "Math.max") {
		t.Error("confirmed query does not start at the later of the deployment block and the purchase block")
	}
}

// Each poll stores the next block in the purchase extra cache and the
// following poll continues from it.
func TestSaleConfirmedCursorIsStored(t *testing.T) {
	src := saleJSSource(t)
	fn := saleFunc(t, src, "function confirmedFromBlock(")
	if !strings.Contains(fn, "cur.next") {
		t.Error("the next poll does not continue from a stored cursor")
	}
	if !strings.Contains(src, "function rememberConfirmedNext(") {
		t.Error("the scan does not remember the next block")
		return
	}
	rem := saleFunc(t, src, "function rememberConfirmedNext(")
	if !strings.Contains(rem, "storePurchaseExtra(") {
		t.Error("the cursor is not stored in the purchase extra cache")
	}
}

// A failed Confirmed query waits twice as long for that purchase, from the
// poll interval up to 10 minutes, and a success clears the wait.
func TestSaleConfirmedQueryBacksOff(t *testing.T) {
	src := saleJSSource(t)
	if !strings.Contains(src, "10 * 60 * 1000") {
		t.Error("a failed confirmed query does not back off up to 10 minutes")
	}
	if !strings.Contains(src, "prev * 2") {
		t.Error("a failed confirmed query does not double its wait")
	}
	i := strings.Index(src, "status === 3")
	if i < 0 {
		t.Fatal("no confirmed status")
	}
	rest := src[i:]
	j := strings.Index(rest, "status === 4")
	if j < 0 {
		t.Fatal("no refunded status after confirmed")
	}
	branch := rest[:j]
	if !strings.Contains(branch, "confirmedBackoffFail(") {
		t.Error("a failed confirmed query does not back off that purchase")
	}
	if !strings.Contains(branch, "confirmedBackoffReset(") {
		t.Error("a successful confirmed query does not reset the back-off")
	}
}

func confirmedQueryLine(t *testing.T, src string) string {
	t.Helper()
	qf := strings.Index(src, "sale.queryFilter(sale.filters.Confirmed(")
	if qf < 0 {
		t.Fatal("no Confirmed queryFilter")
	}
	call := src[qf:]
	if nl := strings.Index(call, "\n"); nl >= 0 {
		call = call[:nl]
	}
	return call
}

// A Confirmed purchase has its event at or below the head, so an empty window
// ending at the head means the provider's logs lag, not that the range is
// empty: the cursor moves only past a window wholly below the head, and the
// next poll scans the tail again.
func TestSaleConfirmedCursorStaysBelowHead(t *testing.T) {
	src := saleJSSource(t)
	i := strings.Index(src, "status === 3")
	if i < 0 {
		t.Fatal("no confirmed status")
	}
	branch := src[i:]
	if j := strings.Index(branch, "status === 4"); j >= 0 {
		branch = branch[:j]
	}
	if !strings.Contains(branch, "if (to < latest) rememberConfirmedNext(cfg, id, to + 1)") {
		t.Error("the cursor moves past a window that ends at the head")
	}
}
