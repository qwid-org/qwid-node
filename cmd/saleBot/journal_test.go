package main

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
)

// An admin command on a store a killed bot left with changes in its journal
// reads them, and folds the store when it ends: the file alone holds them.
func TestAdminCommandFoldsTheStore(t *testing.T) {
	p := adminStore(t)
	st, err := store.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.TripBreaker(2, store.CauseUnconfirmed); err != nil {
		t.Fatal(err)
	}
	// Killed: the trip is in the journal only.
	var out bytes.Buffer
	if err := runAdmin([]string{"ack-breaker", "-store", p}, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p + ".journal"); !os.IsNotExist(err) {
		t.Fatalf("the journal is still there after the command: %v", err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Records map[uint64]store.Record
		Trips   map[uint64]map[string]bool
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Records) != 3 || !f.Trips[2][store.CauseUnconfirmed] {
		t.Fatalf("store file after ack-breaker: %d records, trips %v", len(f.Records), f.Trips)
	}
}
