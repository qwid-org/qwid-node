package store

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func rec(id uint64, st State) Record {
	return Record{ID: id, Buyer: "0xabc", Qwid: [20]byte{1, 2, 3}, QwdAmount: 100, CreatedAt: 7, State: st}
}

func signed(id uint64) Record {
	r := rec(id, StateSigned)
	r.QwidTxHash = [32]byte{9, 9}
	r.QwidTxBytes = []byte{1, 2, 3, 4}
	return r
}

func open(t *testing.T) (*Store, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "bot.json")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	return s, p
}

func TestPutGetRoundTrip(t *testing.T) {
	s, _ := open(t)
	r := signed(1)
	if err := s.putUnchecked(r); err != nil {
		t.Fatal(err)
	}
	g, ok := s.Get(1)
	if !ok || g.QwidTxHash != r.QwidTxHash || !bytes.Equal(g.QwidTxBytes, r.QwidTxBytes) || g.Qwid != r.Qwid || g.Buyer != r.Buyer {
		t.Fatalf("round trip mismatch: %+v", g)
	}
	if _, ok := s.Get(2); ok {
		t.Fatal("unexpected record")
	}
}

func TestReopenKeepsRecords(t *testing.T) {
	s, p := open(t)
	if err := s.putUnchecked(signed(1)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLastEthBlock(12345); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	g, ok := s2.Get(1)
	if !ok || g.State != StateSigned || len(g.QwidTxBytes) != 4 {
		t.Fatalf("lost record: %+v", g)
	}
	if s2.LastEthBlock() != 12345 {
		t.Fatal("lost last block")
	}
}

func TestTmpLeftoverIgnored(t *testing.T) {
	s, p := open(t)
	if err := s.Put(rec(1, StateSeen)); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(p+".tmp", []byte("{garbage"), 0o600)
	s2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.Get(1); !ok {
		t.Fatal("record lost")
	}
	// and a leftover with no main file is a fresh store
	p2 := filepath.Join(t.TempDir(), "x.json")
	os.WriteFile(p2+".tmp", []byte("{garbage"), 0o600)
	if _, err := Open(p2); err != nil {
		t.Fatal(err)
	}
}

func TestByState(t *testing.T) {
	s, _ := open(t)
	s.Put(rec(3, StateSeen))
	s.Put(rec(1, StateSeen))
	s.Put(rec(2, StateAccepted))
	got := s.ByState(StateSeen)
	if len(got) != 2 || got[0].ID != 1 || got[1].ID != 3 {
		t.Fatalf("got %+v", got)
	}
	if len(s.ByState(StateHalted)) != 0 {
		t.Fatal("expected none")
	}
}

func TestPutRejectsBackwardTransition(t *testing.T) {
	s, _ := open(t)
	if err := s.putUnchecked(signed(1)); err != nil {
		t.Fatal(err)
	}
	back := signed(1)
	back.State = StateAccepted
	if err := s.Put(back); err == nil {
		t.Fatal("Signed -> Accepted must fail")
	}
	// replacing tx bytes or hash
	r := signed(1)
	r.QwidTxBytes = []byte{5, 5}
	if err := s.Put(r); err == nil {
		t.Fatal("bytes replacement must fail")
	}
	r = signed(1)
	r.QwidTxHash = [32]byte{1}
	if err := s.Put(r); err == nil {
		t.Fatal("hash replacement must fail")
	}
	// dropping them while moving forward
	r = signed(1)
	r.State = StateSettled
	r.QwidTxBytes = nil
	if err := s.Put(r); err == nil {
		t.Fatal("dropping bytes must fail")
	}
	g, _ := s.Get(1)
	if g.State != StateSigned || !bytes.Equal(g.QwidTxBytes, []byte{1, 2, 3, 4}) {
		t.Fatal("record changed by failed puts")
	}
	// legitimate path
	r = signed(1)
	r.State = StateSettled
	r.SettledHeight = 5
	if err := s.Put(r); err != nil {
		t.Fatal(err)
	}
	r.State = StateConfirmed
	if err := s.Put(r); err != nil {
		t.Fatal(err)
	}
	r.State = StateSettled
	if err := s.Put(r); err == nil {
		t.Fatal("terminal must not move")
	}
}

func TestTransitionTable(t *testing.T) {
	all := []State{StateSeen, StateAccepted, StateSigned, StateSettled, StateConfirmed, StateRejected, StateHalted}
	ok := map[[2]State]bool{
		{StateSeen, StateAccepted}:     true,
		{StateAccepted, StateSigned}:   true,
		{StateSigned, StateSettled}:    true,
		{StateSettled, StateConfirmed}: true,
		{StateSeen, StateRejected}:     true,
		// Refunded on Ethereum before a delivery was signed.
		{StateAccepted, StateRejected}: true,
		{StateSigned, StateHalted}:     true,
	}
	for _, from := range all {
		for _, to := range all {
			s, _ := open(t)
			a := rec(1, from)
			if from == StateSigned || from == StateSettled || from == StateConfirmed || from == StateHalted {
				a = signed(1)
				a.State = from
			}
			if err := s.putUnchecked(a); err != nil {
				t.Fatal(err)
			}
			b := a
			b.State = to
			if to == StateSigned || to == StateSettled || to == StateConfirmed || to == StateHalted {
				b.QwidTxHash = [32]byte{9, 9}
				b.QwidTxBytes = []byte{1, 2, 3, 4}
			}
			err := s.Put(b)
			want := from == to || ok[[2]State{from, to}]
			if (err == nil) != want {
				t.Errorf("%s -> %s: err=%v want ok=%v", from, to, err, want)
			}
		}
	}
}

func TestSignedRequiresTx(t *testing.T) {
	s, _ := open(t)
	if err := s.Put(rec(1, StateSigned)); err == nil {
		t.Fatal("new Signed record without tx must fail")
	}
	s.Put(rec(2, StateAccepted))
	if err := s.Put(rec(2, StateSigned)); err == nil {
		t.Fatal("Signed without tx must fail")
	}
}

func TestNewRecordMustStartAtSeen(t *testing.T) {
	s, _ := open(t)
	if err := s.Put(rec(1, StateConfirmed)); err == nil {
		t.Fatal("new record must start Seen")
	}
}
