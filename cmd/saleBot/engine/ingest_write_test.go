package engine

import (
	"testing"

	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
)

// A finalized range is stored in one durable write: its new purchases and the
// last ingested block together (RF-11). A stop before that write leaves
// neither; after it, ingesting again adds nothing.
func TestIngestOneWritePerRange(t *testing.T) {
	h := newHarness(t)
	for id := uint64(1); id <= 100; id++ {
		h.purchase(id, 1e8)
	}
	h.st.LimitWritesForTest(1)
	if err := h.e.ingest(); err != nil {
		t.Fatalf("ingest of one range with one write allowed: %v", err)
	}
	if n := len(h.st.ByState(store.StateSeen)); n != 100 || h.st.LastEthBlock() != h.chain.finalized {
		t.Fatalf("%d purchases, last block %d (want 100, %d)", n, h.st.LastEthBlock(), h.chain.finalized)
	}

	h = newHarness(t)
	for id := uint64(1); id <= 100; id++ {
		h.purchase(id, 1e8)
	}
	h.st.LimitWritesForTest(0) // a stop before the range's write
	if err := h.e.ingest(); !IsFatal(err) {
		t.Fatalf("ingest with no write allowed = %v, want a fatal store error", err)
	}
	h.reopen()
	if n := len(h.st.ByState(store.StateSeen)); n != 0 || h.st.LastEthBlock() != 0 {
		t.Fatalf("after a stop before the write: %d purchases, last block %d", n, h.st.LastEthBlock())
	}
	for i := 0; i < 2; i++ { // the second time after a restart past the write
		if err := h.e.ingest(); err != nil {
			t.Fatal(err)
		}
		if n := len(h.st.ByState(store.StateSeen)); n != 100 || h.st.LastEthBlock() != h.chain.finalized {
			t.Fatalf("pass %d: %d purchases, last block %d", i, n, h.st.LastEthBlock())
		}
		h.reopen()
	}

	// A stop between two ranges keeps the first whole and nothing of the
	// second; the next run goes on from the first's last block.
	h = newHarness(t)
	h.cfg.BlockRange = 50
	h.reopen()
	for id := uint64(1); id <= 100; id++ {
		h.purchase(id, 1e8) // blocks 11..110: ranges 1..50, 51..100, 101..150
	}
	h.st.LimitWritesForTest(1)
	if err := h.e.ingest(); !IsFatal(err) {
		t.Fatalf("ingest stopped after the first range = %v, want a fatal store error", err)
	}
	h.reopen()
	if n := len(h.st.ByState(store.StateSeen)); n != 40 || h.st.LastEthBlock() != 50 {
		t.Fatalf("after a stop between two ranges: %d purchases, last block %d (want 40, 50)", n, h.st.LastEthBlock())
	}
	if err := h.e.ingest(); err != nil {
		t.Fatal(err)
	}
	if n := len(h.st.ByState(store.StateSeen)); n != 100 || h.st.LastEthBlock() != h.chain.finalized {
		t.Fatalf("after the restart: %d purchases, last block %d", n, h.st.LastEthBlock())
	}
}
