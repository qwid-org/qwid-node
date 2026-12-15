package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// Audit 2026-12-15, low 2: a block that fails inside a sync batch has
// written its key registrations (application writes the registry before the
// block is stored), one height ABOVE the last stored block. The rewind
// scanned the journal only up to that stored block, so the key stayed
// registered at a height this node never kept until the next start. The
// journal's own top (PJ+TOP) now bounds the scan.
func TestRewindUndoesRegistrationsOfABlockNeverStored(t *testing.T) {
	withTempRegistry(t)
	kept := testKey(t, testIdentity(t, 0x81), 0x91, true)
	stored := testKey(t, testIdentity(t, 0x82), 0x92, true)
	failed := testKey(t, testIdentity(t, 0x83), 0x93, true)
	for _, r := range []struct {
		k common.PubKey
		h int64
	}{{kept, 100}, {stored, 105}, {failed, 106}} {
		if err := registerPubKeyAtHeight(r.k, r.h, common.SigName(), common.SigName2()); err != nil {
			t.Fatal(err)
		}
	}
	// The last stored block is 105; block 106 failed after its registration.
	if err := UnregisterPubKeysAboveHeight(100, 105); err != nil {
		t.Fatal(err)
	}
	requireListed(t, kept, true, "the key at the target")
	requireListed(t, stored, false, "the key of a removed block")
	requireListed(t, failed, false, "the key of the block that was never stored")
	if journalEntriesAt(t, 106) != 0 {
		t.Fatal("the journal entry of the failed block is still there")
	}
}

// A database from before the journal's top marker: the whole journal above
// the target is swept, as at start-up.
func TestRewindWithoutJournalTopSweepsTheJournal(t *testing.T) {
	withTempRegistry(t)
	kept := testKey(t, testIdentity(t, 0x84), 0x94, true)
	failed := testKey(t, testIdentity(t, 0x85), 0x95, true)
	if err := registerPubKeyAtHeight(kept, 100, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	if err := registerPubKeyAtHeight(failed, 106, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	if err := database.MainDB.Delete(pubKeyJournalTopKey); err != nil {
		t.Fatal(err)
	}
	if err := UnregisterPubKeysAboveHeight(100, 105); err != nil {
		t.Fatal(err)
	}
	requireListed(t, kept, true, "the key at the target")
	requireListed(t, failed, false, "the key above the stored tip, no top marker")
}
