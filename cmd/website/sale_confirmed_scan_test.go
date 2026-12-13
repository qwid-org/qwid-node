package main

import (
	"encoding/json"
	"os"
	"os/exec"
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
	fn := saleFunc(t, saleJSSource(t), "async function scanConfirmed(")
	if !strings.Contains(fn, "if (to < latest) rememberConfirmedNext(c, id, to + 1)") {
		t.Error("the cursor moves past a window that ends at the head")
	}
}

// A provider that refuses wide log ranges: the page asks a smaller range after
// each refusal, never the same refused query again, and the scan moves on
// until it finds the event. Runs the page's own functions under node.
func TestSaleConfirmedScanShrinksAndResumes(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("node is not installed; CI's runner must run this test")
		}
		t.Skip("node is not installed")
	}
	src := saleJSSource(t)
	script := `
const CONFIRMED_RANGE = 10000;
const extra = {};
function purchaseExtraOf(c) { return extra; }
function storePurchaseExtra(c) {}
` + saleFunc(t, src, "function confirmedFromBlock(") + "\n" +
		saleFunc(t, src, "function rememberConfirmedNext(") + "\n" +
		saleFunc(t, src, "async function scanConfirmed(") + `
(async () => {
    const c = { deployBlock: 1000 }, id = 7, event = 26000, latest = 41000, cap = 500;
    const queries = [];
    const query = async (from, to) => {
        const refused = to - from + 1 > cap;
        queries.push({ from, to, refused });
        if (refused) throw new Error('block range too large');
        return from <= event && event <= to ? [{ blockNumber: event }] : [];
    };
    let found = null, polls = 0;
    while (found === null && polls < 2000) {
        polls++;
        const evs = await scanConfirmed(c, id, async () => latest, query);
        if (evs.length) found = evs[0].blockNumber;
    }
    console.log(JSON.stringify({ found, polls, queries }));
})();
`
	out, err := exec.Command(nodeBin, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got struct {
		Found   *int
		Polls   int
		Queries []struct {
			From, To int
			Refused  bool
		}
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("node output %q: %v", out, err)
	}
	if got.Found == nil || *got.Found != 26000 {
		t.Fatalf("event not found after %d polls", got.Polls)
	}
	if q := got.Queries[0]; q.From != 1000 || !q.Refused {
		t.Fatalf("first query %+v, want a refused window from the deployment block", q)
	}
	refused := 0
	for i, q := range got.Queries {
		if !q.Refused {
			continue
		}
		refused++
		if i+1 < len(got.Queries) {
			if n := got.Queries[i+1]; n.From != q.From || n.To-n.From >= q.To-q.From {
				t.Fatalf("after refused %+v the page asked %+v, not a smaller window from the same block", q, n)
			}
		}
	}
	// 10,000 halves to 312 in five refusals; a served size is never grown
	// back to a refused one.
	if refused > 5 {
		t.Fatalf("%d refused queries, want at most 5: the page asks refused sizes again", refused)
	}
}

// A provider that is down or rate-limiting refuses every query, one block
// wide or not: the span stays, every poll fails and the back-off doubles up to
// 10 minutes, never reset while the provider fails (it used to be reset after
// each shrink, so an outage was polled every 15 s). Once the provider serves
// again, at its range cap, the scan finds the event.
func TestSaleConfirmedScanBacksOffDuringOutage(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("node is not installed; CI's runner must run this test")
		}
		t.Skip("node is not installed")
	}
	src := saleJSSource(t)
	script := `
const CONFIRMED_RANGE = 10000;
const POLL_MS = 15000;
const extra = {};
function purchaseExtraOf(c) { return extra; }
function storePurchaseExtra(c) {}
` + saleFunc(t, src, "function confirmedFromBlock(") + "\n" +
		saleFunc(t, src, "function rememberConfirmedNext(") + "\n" +
		saleFunc(t, src, "async function scanConfirmed(") + "\n" +
		saleFunc(t, src, "function confirmedBackoffFail(") + "\n" +
		saleFunc(t, src, "function confirmedBackoffReset(") + `
(async () => {
    const c = { deployBlock: 1000 }, id = 7, event = 26000, latest = 41000, cap = 500;
    let down = true;
    const queries = [], waits = [];
    const query = async (from, to) => {
        queries.push({ from, to, down });
        if (down) throw new Error(queries.length % 2 ? 'timeout' : '429 Too Many Requests');
        if (to - from + 1 > cap) throw new Error('block range too large');
        return from <= event && event <= to ? [{ blockNumber: event }] : [];
    };
    // The page's caller: reset only after scanConfirmed returned.
    const poll = async () => {
        try {
            const evs = await scanConfirmed(c, id, async () => latest, query);
            confirmedBackoffReset(id);
            return evs;
        } catch (e) {
            confirmedBackoffFail(id);
            return null;
        }
    };
    let failed = 0;
    for (let i = 0; i < 12; i++) {
        if (await poll() === null) failed++;
        waits.push(confirmedWait[id] ? confirmedWait[id].ms : 0);
    }
    const outage = queries.length;
    down = false;
    let found = null, polls = 0;
    while (found === null && polls < 2000) {
        polls++;
        const evs = await poll();
        if (evs && evs.length) found = evs[0].blockNumber;
    }
    console.log(JSON.stringify({ failed, waits, outage, found, after: queries.slice(outage), during: queries.slice(0, outage) }));
})();
`
	out, err := exec.Command(nodeBin, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	type q struct{ From, To int }
	var got struct {
		Failed int
		Waits  []int
		Outage int
		Found  *int
		During []q
		After  []q
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("node output %q: %v", out, err)
	}
	if got.Failed != 12 {
		t.Fatalf("%d of 12 polls failed during the outage", got.Failed)
	}
	for i, w := range got.Waits {
		want := min(15000<<(i+1), 600000)
		if w != want {
			t.Fatalf("wait after failure %d is %d ms, want %d: %v", i+1, w, want, got.Waits)
		}
	}
	// Each failed poll asked its window and the one-block probe, and the
	// window never shrank.
	if len(got.During) != 24 {
		t.Fatalf("%d queries in 12 failed polls, want 24", len(got.During))
	}
	for i, x := range got.During {
		want := q{1000, 10999}
		if i%2 == 1 {
			want = q{1000, 1000}
		}
		if x != want {
			t.Fatalf("query %d during the outage %+v, want %+v", i, x, want)
		}
	}
	if got.Found == nil || *got.Found != 26000 {
		t.Fatalf("event not found after the outage: %+v", got.After)
	}
	if f := got.After[0]; f.From != 1000 || f.To != 10999 {
		t.Fatalf("first query after the outage %+v, want the full window", f)
	}
}
