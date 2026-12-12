package engine

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
)

// A kill between the signed delivery's record and its broadcast: the record
// is only in the store's journal, the restart reads it from there, and the
// delivery is broadcast with the stored bytes, never signed again.
func TestKillBetweenJournalledDeliveryAndBroadcast(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 500*1e8)
	h.step() // accepted
	h.q.broadcastPanic = true
	crashOnce(t, h)
	r := h.rec(1)
	if r.State != store.StateSigned || h.b.calls != 1 || len(h.q.broadcasts) != 0 {
		t.Fatalf("after the kill: %+v builds=%d", r, h.b.calls)
	}
	if b, _ := os.ReadFile(h.path); strings.Contains(string(b), string(store.StateSigned)) {
		t.Fatal("the store file already holds the delivery: the restart would not read the journal")
	}
	if _, err := os.Stat(h.path + ".journal"); err != nil {
		t.Fatalf("no journal after the kill: %v", err)
	}

	h.q.broadcastPanic = false
	h.reopen() // no Close: the killed process folded nothing
	if got := h.rec(1); got.State != store.StateSigned || got.QwidTxHash != r.QwidTxHash {
		t.Fatalf("after the restart: %+v, want the signed delivery %x", got, r.QwidTxHash)
	}
	h.step()
	if h.b.calls != 1 {
		t.Fatalf("the delivery was signed again (%d builds)", h.b.calls)
	}
	if len(h.q.broadcasts) != 1 || !bytes.Equal(h.q.broadcasts[0], r.QwidTxBytes) {
		t.Fatalf("broadcast %x, want the stored bytes %x", h.q.broadcasts, r.QwidTxBytes)
	}
}
