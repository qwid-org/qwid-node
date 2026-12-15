package httpapi

import (
	"fmt"
	"testing"
)

type depositQuery struct {
	Addresses []string `json:"addresses"`
	Cursor    string   `json:"cursor,omitempty"`
	Limit     int      `json:"limit,omitempty"`
}

func (e *env) deposits(q depositQuery) reply {
	e.t.Helper()
	return e.do("POST", "/v1/deposits/query", q)
}

func events(r reply) []map[string]any {
	var out []map[string]any
	for _, x := range r.Body["events"].([]any) {
		out = append(out, x.(map[string]any))
	}
	return out
}

func TestDepositsFromEmptyCursor(t *testing.T) {
	e := newEnv(t, Config{})
	tx := mkTx(t, 1, 7, 500)
	e.f.AddBlock(tx)
	e.f.AddBlock()
	e.sync()
	r := e.deposits(depositQuery{Addresses: []string{txtAddr(7)}})
	ev := events(r)
	if r.Code != 200 || len(ev) != 1 || r.Body["indexedHeight"] != 2.0 || r.Body["nodeHeight"] != 2.0 {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	d := ev[0]
	if d["type"] != "credit" || d["address"] != txtAddr(7) || d["txHash"] != hexOf(tx.Hash[:]) || d["amount"] != "500" ||
		d["creditHeight"] != 1.0 || d["confirmations"] != 2.0 || d["final"] != false || d["seq"] != "1" {
		t.Fatalf("%v", d)
	}
	_, id, _, _ := e.s.Meta()
	if r.Body["cursor"] != id+".1" {
		t.Fatalf("cursor %v", r.Body["cursor"])
	}
	// Nothing yet for an address: an empty list (not null) and a cursor
	// already bound to this index.
	n := e.deposits(depositQuery{Addresses: []string{txtAddr(99)}})
	if list, ok := n.Body["events"].([]any); !ok || len(list) != 0 || n.Body["cursor"] != id+".0" {
		t.Fatalf("%s", n.Raw)
	}
}

func TestDepositsOnlyListedAddresses(t *testing.T) {
	e := newEnv(t, Config{})
	e.f.AddBlock(mkTx(t, 1, 7, 1), mkTx(t, 1, 8, 2), mkTx(t, 1, 9, 3))
	e.sync()
	r := e.deposits(depositQuery{Addresses: []string{txtAddr(7), txtAddr(9), txtAddr(7)}})
	ev := events(r)
	if len(ev) != 2 || ev[0]["address"] != txtAddr(7) || ev[1]["address"] != txtAddr(9) {
		t.Fatalf("%s", r.Raw)
	}
	// The sender of a transfer gets no event.
	if s := e.deposits(depositQuery{Addresses: []string{txtAddr(1)}}); len(events(s)) != 0 {
		t.Fatalf("%s", s.Raw)
	}
}

func TestDepositsResumeFromCursor(t *testing.T) {
	e := newEnv(t, Config{})
	for i := 1; i <= 5; i++ {
		e.f.AddBlock(mkTx(t, 1, 7, int64(i)))
	}
	e.sync()
	cursor, got := "", []string{}
	for call := 0; call < 4; call++ {
		r := e.deposits(depositQuery{Addresses: []string{txtAddr(7)}, Cursor: cursor, Limit: 2})
		if r.Code != 200 {
			t.Fatal(r.Raw)
		}
		for _, d := range events(r) {
			got = append(got, d["amount"].(string))
		}
		cursor = r.Body["cursor"].(string)
	}
	if fmt.Sprint(got) != "[1 2 3 4 5]" {
		t.Fatalf("events %v", got)
	}
}

func TestDepositsRevertFollowsCredit(t *testing.T) {
	e := newEnv(t, Config{})
	e.f.AddBlock()
	tx := mkTx(t, 1, 7, 500)
	e.f.AddBlock(tx) // 2
	e.sync()
	first := e.deposits(depositQuery{Addresses: []string{txtAddr(7)}})
	e.f.Rewind(1)
	e.f.AddBlock()
	e.f.AddBlock()
	e.sync()
	r := e.deposits(depositQuery{Addresses: []string{txtAddr(7)}, Cursor: first.Body["cursor"].(string)})
	ev := events(r)
	if len(ev) != 1 || ev[0]["type"] != "revert" || ev[0]["txHash"] != hexOf(tx.Hash[:]) || ev[0]["amount"] != "500" ||
		ev[0]["creditHeight"] != 2.0 || ev[0]["confirmations"] != 0.0 || ev[0]["final"] != false {
		t.Fatalf("%s", r.Raw)
	}
}

func TestCursorOfAnotherIndex409(t *testing.T) {
	old := newEnv(t, Config{})
	old.f.AddBlock(mkTx(t, 1, 7, 5))
	old.sync()
	cursor := old.deposits(depositQuery{Addresses: []string{txtAddr(7)}}).Body["cursor"].(string)

	rebuilt := newEnv(t, Config{}) // the same chain, a new index file
	rebuilt.f.AddBlock(mkTx(t, 1, 7, 5))
	rebuilt.sync()
	r := rebuilt.deposits(depositQuery{Addresses: []string{txtAddr(7)}, Cursor: cursor})
	if r.Code != 409 || r.errCode() != "cursor_from_another_index" {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	if _, ok := r.Body["events"]; ok {
		t.Fatal("events served for a cursor of another index")
	}
	_, id, _, _ := rebuilt.s.Meta()
	for _, bad := range []string{"1", id, id + ".", id + ".x", id + ".-1", id + ".1.2", "." + "1"} {
		if r := rebuilt.deposits(depositQuery{Addresses: []string{txtAddr(7)}, Cursor: bad}); r.Code != 400 && r.Code != 409 {
			t.Fatalf("cursor %q: %d %s", bad, r.Code, r.Raw)
		} else if _, ok := r.Body["events"]; ok {
			t.Fatalf("cursor %q served events", bad)
		}
	}
}

func TestTooManyAddresses400(t *testing.T) {
	e := newEnv(t, Config{})
	e.f.AddBlock(mkTx(t, 1, 7, 5))
	e.sync()
	q := depositQuery{}
	for i := 0; i < 1000; i++ {
		q.Addresses = append(q.Addresses, fmt.Sprintf("0x%040x", i+1<<20))
	}
	q.Addresses[999] = txtAddr(7)
	if r := e.deposits(q); r.Code != 200 || len(events(r)) != 1 {
		t.Fatalf("1000 addresses: %d %.300s", r.Code, r.Raw)
	}
	q.Addresses = append(q.Addresses, txtAddr(8))
	if r := e.deposits(q); r.Code != 400 || r.errCode() != "too_many_addresses" {
		t.Fatalf("1001 addresses: %d %.300s", r.Code, r.Raw)
	}
	for name, body := range map[string]any{
		"no addresses": depositQuery{},
		"bad address":  depositQuery{Addresses: []string{"xyz"}},
		"limit 0":      `{"addresses":["` + txtAddr(7) + `"],"limit":0}`,
		"limit 1001":   depositQuery{Addresses: []string{txtAddr(7)}, Limit: 1001},
		"not JSON":     "addresses",
	} {
		if r := e.deposits2(body); r.Code != 400 || r.errCode() != "bad_request" {
			t.Fatalf("%s: %d %s", name, r.Code, r.Raw)
		}
	}
}

func (e *env) deposits2(body any) reply { return e.do("POST", "/v1/deposits/query", body) }

func TestDepositsReportLag(t *testing.T) {
	e := newEnv(t, Config{})
	e.f.AddBlock(mkTx(t, 1, 7, 5))
	e.sync()
	e.f.AddBlock(mkTx(t, 1, 7, 6))
	e.f.AddBlock()
	e.ix.Pass() // one pass sees the node at 3...
	r := e.deposits(depositQuery{Addresses: []string{txtAddr(7)}})
	if r.Body["nodeHeight"] != 3.0 || r.Body["indexedHeight"] != 3.0 || len(events(r)) != 2 {
		t.Fatalf("%s", r.Raw)
	}
	e.f.AddBlock(mkTx(t, 1, 7, 7)) // ...and the index has not seen block 4
	e.f.FailNext("Tip", fmt.Errorf("down"))
	e.ix.Pass()
	e.f.BumpSeq(1) // the node is rewinding: no pass advances
	e.ix.Pass()
	r = e.deposits(depositQuery{Addresses: []string{txtAddr(7)}})
	if r.Code != 200 || r.Body["indexedHeight"] != 3.0 || len(events(r)) != 2 {
		t.Fatalf("a lagging index must still answer what it has: %s", r.Raw)
	}
}

func TestCursorRoundTrip(t *testing.T) {
	c := encodeCursor("0123456789abcdef", 42)
	if seq, err := decodeCursor(c, "0123456789abcdef"); err != nil || seq != 42 {
		t.Fatal(seq, err)
	}
	if _, err := decodeCursor(c, "fedcba9876543210"); err != errOtherIndex {
		t.Fatal(err)
	}
	if seq, err := decodeCursor("", "0123456789abcdef"); err != nil || seq != 0 {
		t.Fatal(seq, err)
	}
}

// Audit 2026-12-15 S4: a credit a fork undid is never shown as counting -
// also to a reader that starts from an empty cursor long after, and also
// when its revert lies on the next page.
func TestRevertedCreditIsNeverFinal(t *testing.T) {
	e := newEnv(t, Config{})
	e.f.AddBlock()
	tx := mkTx(t, 1, 7, 500)
	e.f.AddBlock(tx) // 2
	e.sync()
	e.f.Rewind(1)
	for i := 0; i < 140; i++ { // far past the depth at which a credit is final
		e.f.AddBlock()
	}
	e.sync()
	r := e.deposits(depositQuery{Addresses: []string{txtAddr(7)}, Limit: 1})
	ev := events(r)
	if len(ev) != 1 || ev[0]["type"] != "credit" {
		t.Fatalf("first page: %s", r.Raw)
	}
	if ev[0]["final"] != false || ev[0]["confirmations"] != 0.0 || ev[0]["reverted"] != true {
		t.Fatalf("a reverted credit is shown as counting: %s", r.Raw)
	}
	// The revert still follows, in order, from the page's cursor.
	r = e.deposits(depositQuery{Addresses: []string{txtAddr(7)}, Cursor: r.Body["cursor"].(string), Limit: 1})
	ev = events(r)
	if len(ev) != 1 || ev[0]["type"] != "revert" {
		t.Fatalf("second page: %s", r.Raw)
	}
	// A credit that stands is final at that depth, and not marked.
	tx2 := mkTx(t, 1, 8, 300)
	e.f.AddBlock(tx2)
	for i := 0; i < 140; i++ {
		e.f.AddBlock()
	}
	e.sync()
	r = e.deposits(depositQuery{Addresses: []string{txtAddr(8)}})
	ev = events(r)
	if len(ev) != 1 || ev[0]["final"] != true || ev[0]["reverted"] != false {
		t.Fatalf("a standing credit: %s", r.Raw)
	}
}
