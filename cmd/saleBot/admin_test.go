package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
)

func adminStore(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "sale.json")
	st, err := store.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []store.Record{
		{ID: 1, State: store.StateSeen, QwdAmount: 1},
		{ID: 2, State: store.StateSeen, QwdAmount: 1},
		{ID: 2, State: store.StateAcceptSent, QwdAmount: 1},
		{ID: 3, State: store.StateSeen, QwdAmount: 1},
		{ID: 3, State: store.StateForeign, QwdAmount: 1, Note: "accepted on chain without our intent"},
	} {
		if err := st.Put(r); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func TestAdminRelease(t *testing.T) {
	p := adminStore(t)
	var out bytes.Buffer
	if err := runAdmin([]string{"release", "-store", p, "-id", "3"}, &out); err != nil {
		t.Fatal(err)
	}
	st, _ := store.Open(p)
	if r, _ := st.Get(3); r.State != store.StateAccepted {
		t.Fatalf("%+v", r)
	}
	if err := runAdmin([]string{"release", "-store", p, "-id", "1"}, &out); err == nil {
		t.Fatal("released a Seen purchase")
	}
	if err := runAdmin([]string{"release", "-store", p}, &out); err == nil {
		t.Fatal("release without -id")
	}
}

func TestAdminParkRestored(t *testing.T) {
	p := adminStore(t)
	var out bytes.Buffer
	if err := runAdmin([]string{"park-restored", "-store", p}, &out); err != nil {
		t.Fatal(err)
	}
	st, _ := store.Open(p)
	if r, _ := st.Get(2); r.State != store.StateForeign {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(out.String(), "2") {
		t.Fatalf("output %q does not name purchase 2", out.String())
	}
}

func TestAdminRefusesLockedStore(t *testing.T) {
	p := adminStore(t)
	unlock, err := lockStore(p)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if err := runAdmin([]string{"park-restored", "-store", p}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "locked") {
		t.Fatalf("got %v, want a lock refusal (the bot is running)", err)
	}
}

func TestIsAdminCommand(t *testing.T) {
	if !isAdminCommand([]string{"release"}) || !isAdminCommand([]string{"park-restored", "-store", "x"}) {
		t.Fatal("admin command not recognised")
	}
	if isAdminCommand(nil) || isAdminCommand([]string{"-eth-rpc", "x"}) {
		t.Fatal("bot flags taken for an admin command")
	}
}

func TestAdminAckHotTxAndHotChecked(t *testing.T) {
	p := adminStore(t)
	var out bytes.Buffer
	h := strings.Repeat("ab", 32)
	// Purchase 2 is accept-sent: the ack needs -confirm (TestAdminAckHotTxRefusesUnparked).
	if err := runAdmin([]string{"ack-hot-tx", "-store", p, "-hash", "0x" + h, "-note", "sweep", "-confirm"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{
		{"ack-hot-tx", "-store", p},
		{"ack-hot-tx", "-store", p, "-hash", "abcd"},
		{"hot-checked", "-store", p},
		{"hot-checked", "-store", p, "-count", "-2"},
	} {
		if err := runAdmin(bad, &out); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if err := runAdmin([]string{"hot-checked", "-store", p, "-count", "60"}, &out); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	var want [32]byte
	for i := range want {
		want[i] = 0xab
	}
	if !st.KnownHotTx(want) {
		t.Fatal("acked hash unknown")
	}
	if n, ok := st.HotSentChecked(); !ok || n != 60 {
		t.Fatalf("checked = %d, %v", n, ok)
	}
	if !isAdminCommand([]string{"ack-hot-tx"}) || !isAdminCommand([]string{"hot-checked"}) {
		t.Fatal("new commands not recognised")
	}
}

// ack-hot-tx on a store that still holds accept-sent or accepted records may
// be an operator skipping park-restored: refused unless -confirm.
func TestAdminAckHotTxRefusesUnparked(t *testing.T) {
	p := adminStore(t) // purchase 2 accept-sent
	st, err := store.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Put(store.Record{ID: 4, State: store.StateSeen, QwdAmount: 1}); err != nil {
		t.Fatal(err)
	}
	if err := st.Put(store.Record{ID: 4, State: store.StateAcceptSent, QwdAmount: 1}); err != nil {
		t.Fatal(err)
	}
	if err := st.Put(store.Record{ID: 4, State: store.StateAccepted, QwdAmount: 1}); err != nil {
		t.Fatal(err)
	}
	h := strings.Repeat("cd", 32)
	var hash [32]byte
	for i := range hash {
		hash[i] = 0xcd
	}
	var out bytes.Buffer
	err = runAdmin([]string{"ack-hot-tx", "-store", p, "-hash", h}, &out)
	if err == nil {
		t.Fatal("acked with unparked accepted records")
	}
	for _, want := range []string{"[2 4]", "if this store was restored, run park-restored first; a delivery of one of these would be paid twice"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal %q lacks %q", err, want)
		}
	}
	if st, _ := store.Open(p); st.KnownHotTx(hash) {
		t.Fatal("refused ack was stored")
	}
	if err := runAdmin([]string{"ack-hot-tx", "-store", p, "-hash", h, "-confirm"}, &out); err != nil {
		t.Fatal(err)
	}
	if st, _ := store.Open(p); !st.KnownHotTx(hash) {
		t.Fatal("confirmed ack not stored")
	}
	// After park-restored no -confirm is needed.
	p2 := adminStore(t)
	if err := runAdmin([]string{"park-restored", "-store", p2}, &out); err != nil {
		t.Fatal(err)
	}
	if err := runAdmin([]string{"ack-hot-tx", "-store", p2, "-hash", h}, &out); err != nil {
		t.Fatalf("ack after park-restored: %v", err)
	}
}

// R3-WEB-02: ack-breaker acknowledges every trip, and says so when none.
func TestAdminAckBreaker(t *testing.T) {
	p := adminStore(t)
	var out bytes.Buffer
	if err := runAdmin([]string{"ack-breaker", "-store", p}, &out); err != nil || !strings.Contains(out.String(), "not tripped") {
		t.Fatalf("closed breaker: %v %q", err, out.String())
	}
	st, err := store.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint64{4, 2} {
		if _, err := st.TripBreaker(id, store.CauseUnconfirmed); err != nil {
			t.Fatal(err)
		}
	}
	out.Reset()
	if err := runAdmin([]string{"ack-breaker", "-store", p}, &out); err != nil || !strings.Contains(out.String(), "purchase(s) [2 4] (2: unconfirmed at day 22; 4: unconfirmed at day 22)") {
		t.Fatalf("ack-breaker: %v %q", err, out.String())
	}
	if st, err = store.Open(p); err != nil || len(st.BreakerTripped()) != 0 {
		t.Fatalf("still tripped after ack-breaker: %v %v", st.BreakerTripped(), err)
	}
	if !isAdminCommand([]string{"ack-breaker"}) {
		t.Error("ack-breaker is not an admin command")
	}
}
