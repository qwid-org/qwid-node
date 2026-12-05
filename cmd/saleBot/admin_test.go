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
