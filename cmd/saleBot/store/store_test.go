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
	all := []State{StateSeen, StateAcceptSent, StateAccepted, StateSigned, StateSettled, StateConfirmed, StateRejected, StateHalted, StateForeign}
	ok := map[[2]State]bool{
		// The intent to accept is stored before accept() is sent (final review I1).
		{StateSeen, StateAcceptSent}:     true,
		{StateAcceptSent, StateAccepted}: true,
		{StateAcceptSent, StateRejected}: true,
		// Accepted on Ethereum without our stored intent (lost or restored store),
		// or parked by an operator after a restore: never delivered by the bot.
		{StateSeen, StateForeign}:       true,
		{StateAcceptSent, StateForeign}: true,
		{StateAccepted, StateForeign}:   true,
		// Operator release after checking QWID (Release), or refunded on Ethereum.
		{StateForeign, StateAccepted}:  true,
		{StateForeign, StateRejected}:  true,
		{StateAccepted, StateSigned}:   true,
		{StateSigned, StateSettled}:    true,
		{StateSettled, StateConfirmed}: true,
		{StateSettled, StateHalted}:    true,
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

func TestSeenCannotSkipTheAcceptIntent(t *testing.T) {
	s, _ := open(t)
	if err := s.Put(rec(1, StateSeen)); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(rec(1, StateAccepted)); err == nil {
		t.Fatal("Seen -> Accepted must go through AcceptSent")
	}
}

func TestReleaseOnlyFromForeign(t *testing.T) {
	s, _ := open(t)
	s.Put(rec(1, StateSeen))
	if err := s.Release(1); err == nil {
		t.Fatal("released a Seen record")
	}
	if err := s.Release(9); err == nil {
		t.Fatal("released a missing record")
	}
	f := rec(1, StateForeign)
	f.Note = "accepted on chain without our intent"
	if err := s.Put(f); err != nil {
		t.Fatal(err)
	}
	if err := s.Release(1); err != nil {
		t.Fatal(err)
	}
	g, _ := s.Get(1)
	if g.State != StateAccepted || g.Note == "" {
		t.Fatalf("after release: %+v", g)
	}
}

func TestParkRestoredMovesUnsignedAcceptsOnly(t *testing.T) {
	s, _ := open(t)
	s.Put(rec(1, StateSeen))
	s.Put(rec(2, StateSeen))
	s.Put(rec(2, StateAcceptSent))
	s.Put(rec(3, StateSeen))
	s.Put(rec(3, StateAcceptSent))
	s.Put(rec(3, StateAccepted))
	s.putUnchecked(signed(4))
	got, err := s.ParkUnsigned("restored")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Fatalf("parked %v, want [2 3]", got)
	}
	for id, want := range map[uint64]State{1: StateSeen, 2: StateForeign, 3: StateForeign, 4: StateSigned} {
		if g, _ := s.Get(id); g.State != want {
			t.Errorf("record %d: %s, want %s", id, g.State, want)
		}
	}
}

func TestHotSentGuardState(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.json")
	st, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := st.HotSentChecked(); ok {
		t.Fatal("a new store reports an initialised guard")
	}
	foundation := [32]byte{7}
	if err := st.AckHotTx(foundation, "sweep"); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.HotSentChecked(); ok {
		t.Fatal("an ack initialised the guard")
	}
	if err := st.SetHotSentChecked(12); err != nil {
		t.Fatal(err)
	}
	if err := st.SetHotSentChecked(-1); err == nil {
		t.Fatal("negative index accepted")
	}
	delivery := [32]byte{9}
	r := Record{ID: 1, State: StateSeen}
	if err := st.Put(r); err != nil {
		t.Fatal(err)
	}
	for _, s := range []State{StateAcceptSent, StateAccepted} {
		r.State = s
		if err := st.Put(r); err != nil {
			t.Fatal(err)
		}
	}
	r.State, r.QwidTxHash, r.QwidTxBytes = StateSigned, delivery, []byte{1}
	if err := st.Put(r); err != nil {
		t.Fatal(err)
	}

	// Survives a reopen.
	st2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if n, ok := st2.HotSentChecked(); !ok || n != 12 {
		t.Fatalf("checked = %d, %v; want 12, true", n, ok)
	}
	if !st2.KnownHotTx(foundation) || !st2.KnownHotTx(delivery) {
		t.Fatal("acked or stored delivery not known")
	}
	if st2.KnownHotTx([32]byte{5}) || st2.KnownHotTx([32]byte{}) {
		t.Fatal("unknown or zero hash reported known")
	}
}

// The guard state names the hot account it counts for; ResetHotSent restarts
// it for another account, keeping the acknowledgements, and SetHotSentChecked
// keeps the address.
func TestHotSentStateTiedToHotAddress(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.json")
	st, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.HotSentAddress() != "" {
		t.Fatal("a new store names a hot account")
	}
	ack := [32]byte{7}
	if err := st.AckHotTx(ack, "sweep"); err != nil {
		t.Fatal(err)
	}
	if err := st.ResetHotSent("aa", 30); err != nil {
		t.Fatal(err)
	}
	if err := st.SetHotSentChecked(31); err != nil {
		t.Fatal(err)
	}
	if err := st.ResetHotSent("bb", -1); err == nil {
		t.Fatal("negative index accepted")
	}
	st2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if n, ok := st2.HotSentChecked(); !ok || n != 31 || st2.HotSentAddress() != "aa" {
		t.Fatalf("checked %d, %v, address %q; want 31, true, aa", n, ok, st2.HotSentAddress())
	}
	if err := st2.ResetHotSent("bb", 2); err != nil {
		t.Fatal(err)
	}
	if n, _ := st2.HotSentChecked(); n != 2 || st2.HotSentAddress() != "bb" || !st2.KnownHotTx(ack) {
		t.Fatalf("after reset: checked %d, address %q, ack known %v", n, st2.HotSentAddress(), st2.KnownHotTx(ack))
	}
}
