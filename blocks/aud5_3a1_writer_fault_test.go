package blocks

import (
	"bytes"
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/pubkeys"
)

// registrySnapshot is every record of the key registry and its journal,
// key -> bytes, read with no fault installed.
func registrySnapshot(t *testing.T) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for _, p := range [][2]byte{
		common.SchemeBreaksDBPrefix, common.RetiredSchemesDBPrefix,
		common.PubKeyRegistrationHeightDBPrefix, common.PubKeyMarshalDBPrefix,
		common.PubKeyBytesMerkleTrieDBPrefix, common.PubKeyRootHashMerkleTreeDBPrefix,
		common.PubKeyMerkleTrieDBPrefix, common.PubKeyRegistrationJournalDBPrefix,
	} {
		keys, err := database.MainDB.LoadAllKeys(p[:])
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range keys {
			v, err := database.MainDB.Get(k)
			if err != nil {
				t.Fatal(err)
			}
			out[string(k)] = v
		}
	}
	return out
}

func requireSameRegistry(t *testing.T, what string, before map[string][]byte) {
	t.Helper()
	after := registrySnapshot(t)
	if len(after) != len(before) {
		t.Fatalf("%s: %d registry records before, %d after", what, len(before), len(after))
	}
	for k, v := range before {
		if !bytes.Equal(after[k], v) {
			t.Fatalf("%s: record %x changed: %x -> %x", what, k, v, after[k])
		}
	}
}

// TestWritersWriteNothingOnReadFault (AUD5-3A-1, Review Focus 2): a writer of
// the key registry that cannot read its record returns ErrRegistryRead and
// leaves every record byte-identical. Before, RecordSchemeBreak and its kin
// rewrote the whole record from an empty read, erasing earlier entries.
func TestWritersWriteNothingOnReadFault(t *testing.T) {
	withTempRegistry(t)
	id := testIdentity(t, 0x41)
	k1 := testKey(t, id, 0x51, true)
	k2 := testKey(t, id, 0x52, false)
	if err := registerPubKeyAtHeight(k1, 10, common.SigName(), common.SigName2()); err != nil {
		t.Fatalf("register k1: %v", err)
	}
	if err := registerPubKey(k2, 12, pubkeys.Slot1, common.SigName(), common.SigName2()); err != nil {
		t.Fatalf("register k2: %v", err)
	}
	for _, b := range []struct {
		h     int64
		slots byte
	}{{20, pubkeys.Slot1}, {30, pubkeys.Slot2}} {
		if err := pubkeys.RecordSchemeBreak(b.h, b.slots); err != nil {
			t.Fatal(err)
		}
	}
	if err := pubkeys.RecordRetiredScheme(25, "OLD-A"); err != nil {
		t.Fatal(err)
	}
	k3 := testKey(t, id, 0x53, true)

	cases := []struct {
		name   string
		prefix [2]byte
		write  func() error
	}{
		{"RecordSchemeBreak", common.SchemeBreaksDBPrefix, func() error { return pubkeys.RecordSchemeBreak(40, pubkeys.Slot1) }},
		{"DropSchemeBreaksAbove", common.SchemeBreaksDBPrefix, func() error { return pubkeys.DropSchemeBreaksAbove(0) }},
		{"RecordRetiredScheme", common.RetiredSchemesDBPrefix, func() error { return pubkeys.RecordRetiredScheme(45, "OLD-B") }},
		{"DropRetiredSchemesAbove", common.RetiredSchemesDBPrefix, func() error { return pubkeys.DropRetiredSchemesAbove(0) }},
		{"registerPubKey/PM", common.PubKeyMarshalDBPrefix, func() error {
			return registerPubKeyAtHeight(k3, 50, common.SigName(), common.SigName2())
		}},
		{"registerPubKey/BK", common.PubKeyBytesMerkleTrieDBPrefix, func() error {
			return registerPubKeyAtHeight(k3, 50, common.SigName(), common.SigName2())
		}},
		{"registerPubKey/PR", common.PubKeyRegistrationHeightDBPrefix, func() error {
			return registerPubKeyAtHeight(k3, 50, common.SigName(), common.SigName2())
		}},
		{"removeFromKeyList", common.PubKeyBytesMerkleTrieDBPrefix, func() error { return removeFromKeyList(k1.Address, id) }},
		{"unregisterPubKey", common.PubKeyBytesMerkleTrieDBPrefix, func() error { return unregisterPubKey(k1.Address, id) }},
		{"UnregisterPubKeysAboveHeight", common.SchemeBreaksDBPrefix, func() error { return UnregisterPubKeysAboveHeight(5, 60) }},
		{"UnregisterPubKeysAboveHeight/PS", common.RetiredSchemesDBPrefix, func() error { return UnregisterPubKeysAboveHeight(26, 60) }},
		// A journal entry (PJ) that cannot be read (AUD5-3A-2, Task 1 review
		// minor): the per-height undo stops at it, the entry kept, nothing
		// undone.
		{"UnregisterPubKeysAtHeight/PJ", common.PubKeyRegistrationJournalDBPrefix, func() error { return UnregisterPubKeysAtHeight(12) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := registrySnapshot(t)
			restore := database.FailReadsForTest(c.prefix)
			err := c.write()
			restore()
			if !errors.Is(err, pubkeys.ErrRegistryRead) {
				t.Fatalf("err = %v, want ErrRegistryRead", err)
			}
			requireSameRegistry(t, c.name, before)
		})
	}

	// The whole-journal sweep with its first entry unreadable: the scheme
	// records above the target are dropped first (they were readable), then
	// the sweep stops at the entry - every journal entry and every key
	// record is kept. The caller, a rewind past its loads, stops the node.
	t.Run("UnregisterPubKeysAboveHeight/PJ sweep", func(t *testing.T) {
		// A registration above every scheme record, so the sweep from 31
		// has a journal entry to read and no scheme record to cut.
		if err := registerPubKeyAtHeight(testKey(t, id, 0x54, true), 35, common.SigName(), common.SigName2()); err != nil {
			t.Fatal(err)
		}
		before := registrySnapshot(t)
		restore := database.FailReadsForTest(common.PubKeyRegistrationJournalDBPrefix)
		err := UnregisterPubKeysAboveHeight(31, 31+journalPerHeightScanLimit+1)
		restore()
		if !errors.Is(err, pubkeys.ErrRegistryRead) {
			t.Fatalf("err = %v, want ErrRegistryRead", err)
		}
		requireSameRegistry(t, "the sweep stopped at an unreadable journal entry", before)
	})

	// The earlier entries are still there, readable.
	if b, err := database.MainDB.Get(common.SchemeBreaksDBPrefix[:]); err != nil || len(b) != 18 {
		t.Fatalf("scheme breaks record: %x, %v; want the two breaks", b, err)
	}
	if r, err := pubkeys.SchemeRetiredAsOf("OLD-A", pubkeys.NoHeightLimit); err != nil || !r {
		t.Fatalf("retired OLD-A: (%v, %v)", r, err)
	}
	if listed, err := pubkeys.IsRegisteredUnder(id, k3.Address); err != nil || listed {
		t.Fatalf("k3 listed: (%v, %v)", listed, err)
	}
	if v, err := pubkeys.VoidedAsOf(k2.Address.GetBytes(), 20); err != nil || !v {
		t.Fatalf("k2 voided by the slot-1 break at 20: (%v, %v)", v, err)
	}

	// With the fault gone the same writes succeed (the records are fine).
	if err := registerPubKeyAtHeight(k3, 50, common.SigName(), common.SigName2()); err != nil {
		t.Fatalf("register k3 without a fault: %v", err)
	}
	if err := UnregisterPubKeysAboveHeight(5, 60); err != nil {
		t.Fatalf("rewind without a fault: %v", err)
	}
	if as, err := pubkeys.LoadAddresses(id); !errors.Is(err, pubkeys.ErrKeyNotFound) {
		t.Fatalf("after the rewind to 5 the identity has no list: (%v, %v)", as, err)
	}
}

// A scheme-break or retired-scheme writer that could not read its record
// fails the block being applied as a local storage fault (recovered by
// CheckBlockAndTransferFunds): a block applied without its break would leave
// this node's registry apart from the chain's.
func TestRegistryWriterFaultIsLocalStorage(t *testing.T) {
	raiseRegistryWriterFault(nil)
	raiseRegistryWriterFault(errors.New("a write failed"))
	readErr := pubkeys.RecordSchemeBreak(0, 0) // a refused mask: no read error
	raiseRegistryWriterFault(readErr)

	withTempRegistry(t)
	restore := database.FailReadsForTest(common.SchemeBreaksDBPrefix)
	err := pubkeys.RecordSchemeBreak(7, pubkeys.Slot1)
	restore()
	defer func() {
		r := recover()
		se, ok := storageErrorOf(r)
		if !ok || !errors.Is(se.Err, pubkeys.ErrRegistryRead) {
			t.Fatalf("recovered %v, want a StorageError carrying ErrRegistryRead", r)
		}
	}()
	raiseRegistryWriterFault(err)
	t.Fatal("no panic")
}
