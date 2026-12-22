package index

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func openTemp(t *testing.T) Store {
	t.Helper()
	s, err := OpenSQLite(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.Pin([32]byte{1}); err != nil {
		t.Fatal(err)
	}
	return s
}

func h32(b ...byte) (h [32]byte) { copy(h[:], b); return }
func a20(b byte) (a [20]byte)    { a[0], a[19] = 0xA0, b; return }

// blockAt is a Change holding a block at height with the given rows.
func blockAt(height int64, txs ...TxRow) Change {
	c := Change{Block: BlockRow{Height: height, Hash: h32(0xB0, byte(height)), Parent: h32(0xB0, byte(height-1)), Time: 1000 + height}}
	for i := range txs {
		txs[i].Height, txs[i].Index = height, i
		c.Block.TxHashes = append(c.Block.TxHashes, txs[i].Hash)
	}
	c.Txs = txs
	return c
}

func row(hash byte, from, to byte, amount int64) TxRow {
	return TxRow{Hash: h32(hash), Sender: a20(from), Recipient: a20(to), Amount: amount, Fee: 3,
		Kind: KindTransfer, State: StateConfirmed, CreditHeight: -1, DecidedAt: -1, Raw: []byte{hash}}
}

func credit(r TxRow, height int64) Event {
	return Event{Type: EventCredit, Address: r.Recipient, TxHash: r.Hash, Amount: r.Amount, Height: height}
}

func mustApply(t *testing.T, s Store, c Change) {
	t.Helper()
	if err := s.Apply(c); err != nil {
		t.Fatal(err)
	}
}

func TestPinRefusesOtherChain(t *testing.T) {
	s := openTemp(t)
	tag, id, indexed, err := s.Meta()
	if err != nil || tag != [32]byte{1} || len(id) != 16 || indexed != -1 {
		t.Fatalf("meta: %x %q %d %v", tag[:2], id, indexed, err)
	}
	if err := s.Pin([32]byte{1}); err != nil {
		t.Fatal("same tag again must pass:", err)
	}
	if _, id2, _, _ := s.Meta(); id2 != id {
		t.Fatal("a second Pin changed the index id")
	}
	if err := s.Pin([32]byte{2}); !errors.Is(err, ErrOtherChain) {
		t.Fatal("want ErrOtherChain, got", err)
	}
}

func TestApplyIsAtomic(t *testing.T) {
	s := openTemp(t)
	mustApply(t, s, blockAt(0, row(1, 1, 2, 5)))
	bad := blockAt(1, row(2, 1, 2, 5), row(1, 1, 2, 5)) // hash 1 again
	if err := s.Apply(bad); err == nil {
		t.Fatal("a duplicate transaction hash was applied")
	}
	if _, _, indexed, _ := s.Meta(); indexed != 0 {
		t.Fatal("indexed height moved to", indexed)
	}
	if _, found, _ := s.Tx(h32(2)); found {
		t.Fatal("part of a failed Change was written")
	}
	if _, found, _ := s.Block(1); found {
		t.Fatal("the block of a failed Change was written")
	}
}

func TestApplyOutOfOrderRefused(t *testing.T) {
	s := openTemp(t)
	mustApply(t, s, blockAt(0))
	if err := s.Apply(blockAt(2)); err == nil {
		t.Fatal("a block two above the indexed height was applied")
	}
}

func TestHistoryPaging(t *testing.T) {
	s := openTemp(t)
	me := byte(9)
	n := 0
	for height := int64(0); height < 40; height++ {
		var rows []TxRow
		for i := 0; i < 3; i++ {
			n++
			r := row(byte(n), me, 50, 1) // sent
			if n%2 == 0 {
				r = row(byte(n), 50, me, 1) // received
			}
			rows = append(rows, r)
		}
		rows = append(rows, TxRow{Hash: h32(0xEE, byte(height)), Sender: a20(70), Recipient: a20(71), Kind: KindTransfer, State: StateConfirmed, CreditHeight: -1, DecidedAt: -1, Raw: []byte{0}})
		mustApply(t, s, blockAt(height, rows...))
	}
	seen := map[[32]byte]bool{}
	var cursor int64
	lastH, lastI, pages := int64(1<<40), 0, 0
	for {
		rows, next, err := s.History(a20(me), cursor, 50)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, r := range rows {
			if seen[r.Hash] {
				t.Fatalf("row %x twice", r.Hash[:2])
			}
			seen[r.Hash] = true
			if r.Sender != a20(me) && r.Recipient != a20(me) {
				t.Fatal("a row of another address")
			}
			if r.Height > lastH || (r.Height == lastH && r.Index >= lastI) {
				t.Fatal("not newest first")
			}
			lastH, lastI = r.Height, r.Index
		}
		if next == 0 {
			break
		}
		cursor = next
	}
	if len(seen) != 120 || pages != 3 {
		t.Fatalf("%d rows in %d pages, want 120 in 3", len(seen), pages)
	}
}

func TestRollbackAppendsReverts(t *testing.T) {
	s := openTemp(t)
	for height := int64(0); height <= 7; height++ {
		c := blockAt(height)
		if height >= 5 {
			r := row(byte(height), 1, 2, 10*height)
			r.CreditHeight = height
			c = blockAt(height, r)
			c.Credits = []Event{credit(c.Txs[0], height)}
		}
		mustApply(t, s, c)
	}
	if err := s.Rollback(5); err != nil {
		t.Fatal(err)
	}
	ev, err := s.Events([][20]byte{a20(2)}, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for i, e := range ev {
		if i > 0 && e.Seq <= ev[i-1].Seq {
			t.Fatal("seq not ascending")
		}
		kinds = append(kinds, e.Type+string(rune('0'+e.Height)))
	}
	want := []string{"credit5", "credit6", "credit7", "revert6", "revert7"}
	if len(kinds) != 5 {
		t.Fatalf("events %v, want %v (in any revert order)", kinds, want)
	}
	reverts := map[int64]int64{}
	for _, e := range ev[3:] {
		if e.Type != EventRevert {
			t.Fatalf("events %v", kinds)
		}
		reverts[e.Height] = e.Amount
	}
	if reverts[6] != 60 || reverts[7] != 70 {
		t.Fatalf("reverts %v", reverts)
	}
	if _, _, indexed, _ := s.Meta(); indexed != 5 {
		t.Fatal("indexed", indexed)
	}
	if _, found, _ := s.Tx(h32(6)); found {
		t.Fatal("a transaction above the rollback height survived")
	}
	if _, found, _ := s.Block(6); found {
		t.Fatal("a block above the rollback height survived")
	}
	if err := s.Rollback(5); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.Events([][20]byte{a20(2)}, 0, 100); len(again) != 5 {
		t.Fatalf("a second rollback appended events: %d", len(again))
	}
}

func TestRollbackRestoresHeld(t *testing.T) {
	s := openTemp(t)
	for height := int64(0); height <= 2; height++ {
		mustApply(t, s, blockAt(height))
	}
	held := row(1, 1, 2, 50)
	held.State, held.Pool = StateHeld, "escrow"
	voided := row(2, 1, 2, 60)
	voided.State, voided.Pool = StateHeld, "escrow"
	c := blockAt(3, held, voided)
	c.SetWaiting = []Waiting{{TxHash: held.Hash, Reason: "escrow", Height: 3, DueHeight: 7}, {TxHash: voided.Hash, Reason: "escrow", Height: 3, DueHeight: 7}}
	mustApply(t, s, c)
	for height := int64(4); height <= 6; height++ {
		mustApply(t, s, blockAt(height))
	}
	settled, cancelled := c.Txs[0], c.Txs[1]
	settled.State, settled.CreditHeight = StateConfirmed, 7
	cancelled.State, cancelled.DecidedAt = StateCancelled, 7
	c7 := blockAt(7)
	c7.UpdateTx = []TxRow{settled, cancelled}
	c7.Credits = []Event{credit(settled, 7)}
	c7.ClearWaiting = [][32]byte{held.Hash, voided.Hash}
	mustApply(t, s, c7)
	if due, _ := s.WaitingDue(100, 10); len(due) != 0 {
		t.Fatal("waiting rows left after settlement")
	}

	if err := s.Rollback(5); err != nil {
		t.Fatal(err)
	}
	for _, hash := range [][32]byte{held.Hash, voided.Hash} {
		r, found, _ := s.Tx(hash)
		if !found || r.State != StateHeld || r.CreditHeight != -1 || r.DecidedAt != -1 {
			t.Fatalf("%x after rollback: %+v", hash[:1], r)
		}
		w, found, _ := s.WaitingNamedBy(hash)
		if !found || w.Reason != "escrow" || w.Height != 3 {
			t.Fatalf("%x: waiting row not restored: %+v", hash[:1], w)
		}
	}
	ev, _ := s.Events([][20]byte{a20(2)}, 0, 100)
	if len(ev) != 2 || ev[1].Type != EventRevert || ev[1].Height != 7 {
		t.Fatalf("events %+v", ev)
	}
}

func TestWaitingAndApprovals(t *testing.T) {
	s := openTemp(t)
	main := row(1, 1, 2, 50)
	main.State, main.Pool = StateHeld, "multisig"
	c := blockAt(0, main)
	c.SetWaiting = []Waiting{{TxHash: main.Hash, Reason: "multisig", Height: 0}}
	mustApply(t, s, c)
	if due, _ := s.WaitingDue(1000, 10); len(due) != 0 {
		t.Fatal("a row with no due height and no deadline is never due")
	}
	ap := func(hash byte) TxRow {
		r := row(hash, 3, 2, 0)
		r.Kind, r.Names = KindApproval, main.Hash
		return r
	}
	mustApply(t, s, blockAt(1, ap(10)))
	mustApply(t, s, blockAt(2))
	mustApply(t, s, blockAt(3, ap(11)))
	last, found, err := s.ApprovalsNaming(main.Hash)
	if err != nil || !found || last != 3 {
		t.Fatal(last, found, err)
	}
	if _, found, _ := s.ApprovalsNaming(h32(99)); found {
		t.Fatal("approvals of an unnamed hash")
	}
	c4 := blockAt(4)
	c4.SetWaiting = []Waiting{{TxHash: h32(5), Reason: "deferred", Height: 2, DecideBy: 9}, {TxHash: h32(6), Reason: "escrow", Height: 2, DueHeight: 6}}
	mustApply(t, s, c4)
	if due, _ := s.WaitingDue(5, 10); len(due) != 0 {
		t.Fatal("due too early")
	}
	if due, _ := s.WaitingDue(6, 10); len(due) != 1 || due[0].TxHash != h32(6) {
		t.Fatal("escrow row due at 6")
	}
	if due, _ := s.WaitingDue(9, 10); len(due) != 2 {
		t.Fatal("both due at 9")
	}
	sweep, _ := s.WaitingAfter([32]byte{}, 2)
	if len(sweep) != 2 || sweep[0].TxHash != main.Hash {
		t.Fatalf("sweep order: %+v", sweep)
	}
	rest, _ := s.WaitingAfter(sweep[1].TxHash, 2)
	if len(rest) != 1 || rest[0].TxHash != h32(6) {
		t.Fatalf("sweep continuation: %+v", rest)
	}
}

func TestEventsFilterAndCursor(t *testing.T) {
	s := openTemp(t)
	c := blockAt(0, row(1, 1, 2, 5), row(2, 1, 3, 6), row(3, 1, 2, 7))
	for _, r := range c.Txs {
		c.Credits = append(c.Credits, credit(r, 0))
	}
	mustApply(t, s, c)
	all, _ := s.Events([][20]byte{a20(2), a20(3)}, 0, 10)
	if len(all) != 3 {
		t.Fatal(len(all))
	}
	only2, _ := s.Events([][20]byte{a20(2)}, 0, 10)
	if len(only2) != 2 || only2[0].TxHash != h32(1) || only2[1].TxHash != h32(3) {
		t.Fatalf("%+v", only2)
	}
	page, _ := s.Events([][20]byte{a20(2)}, only2[0].Seq, 10)
	if len(page) != 1 || page[0].TxHash != h32(3) {
		t.Fatal("cursor does not resume after its event")
	}
	limited, _ := s.Events([][20]byte{a20(2), a20(3)}, 0, 2)
	if len(limited) != 2 {
		t.Fatal("limit ignored")
	}
}

func TestSecondOpenLocked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	s, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSQLite(path); !errors.Is(err, ErrLocked) {
		t.Fatal("want ErrLocked, got", err)
	}
	s.Close()
	s2, err := OpenSQLite(path)
	if err != nil {
		t.Fatal("reopen after Close:", err)
	}
	s2.Close()
}

func TestReopenKeepsIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	s, _ := OpenSQLite(path)
	s.Pin([32]byte{1})
	_, id, _, _ := s.Meta()
	mustApply(t, s, blockAt(0, row(1, 1, 2, 5)))
	s.Close()
	s, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tag, id2, indexed, _ := s.Meta()
	if tag != [32]byte{1} || id2 != id || indexed != 0 {
		t.Fatal("meta lost on reopen")
	}
	if r, found, _ := s.Tx(h32(1)); !found || r.Amount != 5 || r.Recipient != a20(2) {
		t.Fatal("row lost on reopen")
	}
}

func TestRollbackIndexOnExistingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	old, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Pin(h32(1)); err != nil {
		t.Fatal(err)
	}
	if _, err := old.(*sqliteStore).db.Exec("DROP INDEX txs_hold_decision"); err != nil {
		t.Fatal(err)
	}
	kept, expired := row(1, 1, 2, 10), row(2, 1, 2, 20)
	kept.Pool, kept.CreditHeight = "escrow", 1
	expired.Pool, expired.State, expired.DecidedAt = "multisig", StateExpired, 2
	mustApply(t, old, blockAt(0, kept, expired))
	c := blockAt(1)
	c.Credits = []Event{credit(kept, 1)}
	mustApply(t, old, c)
	mustApply(t, old, blockAt(2))
	_, id, _, err := old.Meta()
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, got, h, err := s.Meta(); err != nil || got != id || h != 2 {
		t.Fatalf("meta after upgrade: %q %d %v", got, h, err)
	}
	for _, query := range []string{reopenHolds, resetHolds} {
		rows, err := s.(*sqliteStore).db.Query("EXPLAIN QUERY PLAN "+query, 1)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var a, b, c int
			var detail string
			if err := rows.Scan(&a, &b, &c, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(plan, " "), "SEARCH txs USING INDEX txs_hold_decision") {
			t.Fatalf("expected a range search for %s, got %v", query, plan)
		}
	}
	if err := s.Rollback(1); err != nil {
		t.Fatal(err)
	}
	if r, ok, err := s.Tx(kept.Hash); err != nil || !ok || r.State != StateConfirmed || r.CreditHeight != 1 {
		t.Fatalf("credit at target changed: %+v %v", r, err)
	}
	if r, ok, err := s.Tx(expired.Hash); err != nil || !ok || r.State != StateHeld || r.DecidedAt != -1 {
		t.Fatalf("expiry not undone: %+v %v", r, err)
	}
	if w, ok, err := s.WaitingNamedBy(expired.Hash); err != nil || !ok || w.Reason != "multisig" {
		t.Fatalf("missing multisig: %+v %v", w, err)
	}
	if ev, err := s.Events([][20]byte{kept.Recipient}, 0, 10); err != nil || len(ev) != 1 || ev[0].Seq != 1 || ev[0].Reverted {
		t.Fatalf("deposit changed: %+v %v", ev, err)
	}
}
