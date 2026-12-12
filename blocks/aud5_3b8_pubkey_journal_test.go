package blocks

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
)

// journalTopForTest reads PJ+TOP; absent is -1.
func journalTopForTest(t *testing.T) int64 {
	t.Helper()
	top, found, err := pubKeyJournalTop()
	if err != nil {
		t.Fatalf("read PJ+TOP: %v", err)
	}
	if !found {
		return -1
	}
	return top
}

// journalCutForTest reads PJ+CUT; absent is -1.
func journalCutForTest(t *testing.T) int64 {
	t.Helper()
	v, found, err := database.MainDB.GetOptional(pubKeyJournalCutKey)
	if err != nil {
		t.Fatalf("read PJ+CUT: %v", err)
	}
	if !found {
		return -1
	}
	return common.GetInt64FromByte(v)
}

// journalEntriesAt is the number of journal entries of a height.
func journalEntriesAt(t *testing.T, h int64) int {
	t.Helper()
	keys, err := database.MainDB.LoadAllKeys(append(common.PubKeyRegistrationJournalDBPrefix[:], common.GetByteInt64(h)...))
	if err != nil {
		t.Fatal(err)
	}
	return len(keys)
}

func requireListed(t *testing.T, pk common.PubKey, want bool, what string) {
	t.Helper()
	listed, err := pubkeys.IsRegisteredUnder(pk.MainAddress, pk.Address)
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if listed != want {
		t.Fatalf("%s: listed = %v, want %v", what, listed, want)
	}
}

// TestJournalTopRaisedBeforeEntry: a registration raises PJ+TOP to its
// height, never lowers it.
func TestJournalTopRaisedBeforeEntry(t *testing.T) {
	withTempRegistry(t)
	k50 := testKey(t, testIdentity(t, 0x61), 0x71, true)
	k40 := testKey(t, testIdentity(t, 0x62), 0x72, true)
	if err := registerPubKeyAtHeight(k50, 50, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	if top := journalTopForTest(t); top != 50 {
		t.Fatalf("TOP = %d after a registration at 50", top)
	}
	if err := registerPubKeyAtHeight(k40, 40, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	if top := journalTopForTest(t); top != 50 {
		t.Fatalf("TOP = %d after a registration at 40, want 50 kept", top)
	}
	if journalEntriesAt(t, 40) != 1 || journalEntriesAt(t, 50) != 1 {
		t.Fatal("the journal entries at 40 and 50 are not both there")
	}
}

// TestJournalTopRaiseFailureWritesNothing (Review Focus 5): a failed write
// of PJ+TOP fails the registration as a registry read fault (a local fault
// in block application) and writes nothing of it.
func TestJournalTopRaiseFailureWritesNothing(t *testing.T) {
	withTempRegistry(t)
	k := testKey(t, testIdentity(t, 0x63), 0x73, true)
	if err := registerPubKeyAtHeight(testKey(t, testIdentity(t, 0x64), 0x74, true), 30, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	before := registrySnapshot(t)
	saved := putJournalMeta
	putJournalMeta = func(k, v []byte) error { return errors.New("injected meta write fault") }
	err := registerPubKeyAtHeight(k, 60, common.SigName(), common.SigName2())
	putJournalMeta = saved
	if !errors.Is(err, pubkeys.ErrRegistryRead) {
		t.Fatalf("err = %v, want ErrRegistryRead", err)
	}
	requireSameRegistry(t, "a failed TOP raise", before)
	requireListed(t, k, false, "after the failed raise")

	// A failed READ of TOP likewise.
	restore := database.FailReadsWhereForTest(func(key []byte) bool { return string(key) == string(pubKeyJournalTopKey) })
	err = registerPubKeyAtHeight(k, 60, common.SigName(), common.SigName2())
	restore()
	if !errors.Is(err, pubkeys.ErrRegistryRead) {
		t.Fatalf("unreadable TOP: err = %v, want ErrRegistryRead", err)
	}
	requireSameRegistry(t, "an unreadable TOP", before)

	// The write went through but the registration stopped before its entry
	// (a crash): TOP stays raised, harmless, and the next start sweeps it.
	putJournalMeta = func(k, v []byte) error { return database.MainDB.Put(k, v) }
	t.Cleanup(func() { putJournalMeta = saved })
	if err := raisePubKeyJournalTop(60); err != nil {
		t.Fatal(err)
	}
	sweeps := fullJournalSweeps.Load()
	if err := UnregisterPubKeysAboveStart(30); err != nil {
		t.Fatal(err)
	}
	if fullJournalSweeps.Load() != sweeps {
		t.Fatal("a TOP 30 heights up made a full sweep")
	}
	if top := journalTopForTest(t); top != 30 {
		t.Fatalf("TOP = %d after a start at 30", top)
	}
	snap := registrySnapshot(t)
	delete(snap, string(pubKeyJournalTopKey))
	delete(before, string(pubKeyJournalTopKey))
	if len(snap) != len(before) {
		t.Fatalf("the start changed the registry: %d -> %d records", len(before), len(snap))
	}
}

// TestStartupSkipsSweepWhenTopAtOrBelow: with TOP at the start height the
// journal is not scanned; the scheme records above it are still trimmed.
func TestStartupSkipsSweepWhenTopAtOrBelow(t *testing.T) {
	withTempRegistry(t)
	k := testKey(t, testIdentity(t, 0x65), 0x75, true)
	if err := registerPubKeyAtHeight(k, 70, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	if err := pubkeys.RecordSchemeBreak(75, pubkeys.Slot1); err != nil {
		t.Fatal(err)
	}
	sweeps := fullJournalSweeps.Load()
	if err := UnregisterPubKeysAboveStart(70); err != nil {
		t.Fatal(err)
	}
	if fullJournalSweeps.Load() != sweeps {
		t.Fatal("a full journal sweep with TOP at the start height")
	}
	if b, err := database.MainDB.Get(common.SchemeBreaksDBPrefix[:]); err != nil || len(b) != 0 {
		t.Fatalf("the scheme break at 75 survived a start at 70: %x, %v", b, err)
	}
	requireListed(t, k, true, "the key registered at 70")
	if journalEntriesAt(t, 70) != 1 {
		t.Fatal("the entry at 70 is gone")
	}
	if top := journalTopForTest(t); top != 70 {
		t.Fatalf("TOP = %d", top)
	}
}

// TestStartupPerHeightAboveTop: entries above the start height are undone
// height by height up to TOP, then TOP is lowered to the start height.
func TestStartupPerHeightAboveTop(t *testing.T) {
	withTempRegistry(t)
	var ks []common.PubKey
	for i, h := range []int64{71, 72, 73} {
		k := testKey(t, testIdentity(t, byte(0x66+i)), byte(0x76+i), true)
		if err := registerPubKeyAtHeight(k, h, common.SigName(), common.SigName2()); err != nil {
			t.Fatal(err)
		}
		ks = append(ks, k)
	}
	if top := journalTopForTest(t); top != 73 {
		t.Fatalf("TOP = %d", top)
	}
	sweeps := fullJournalSweeps.Load()
	if err := UnregisterPubKeysAboveStart(70); err != nil {
		t.Fatal(err)
	}
	if fullJournalSweeps.Load() != sweeps {
		t.Fatal("a full sweep for three heights above the start")
	}
	for _, k := range ks {
		requireListed(t, k, false, "a key registered above the start")
		if _, err := pubkeys.LoadPubKey(k.Address.GetBytes()); !errors.Is(err, pubkeys.ErrKeyNotFound) {
			t.Fatalf("key record left: %v", err)
		}
	}
	if top := journalTopForTest(t); top != 70 {
		t.Fatalf("TOP = %d after the start, want 70", top)
	}
}

// TestPre3BDatabaseSweepsOnceThenWritesTop (Review Focus 4): a database
// written before 3B has journal entries and no PJ+TOP: the first start
// sweeps the whole journal, undoes what lies above it and writes TOP; the
// next start does not sweep.
func TestPre3BDatabaseSweepsOnceThenWritesTop(t *testing.T) {
	withTempRegistry(t)
	k10 := testKey(t, testIdentity(t, 0x6A), 0x7A, true)
	k80 := testKey(t, testIdentity(t, 0x6B), 0x7B, true)
	for _, r := range []struct {
		k common.PubKey
		h int64
	}{{k10, 10}, {k80, 80}} {
		if err := registerPubKeyAtHeight(r.k, r.h, common.SigName(), common.SigName2()); err != nil {
			t.Fatal(err)
		}
	}
	// The database before 3B: no meta key.
	if err := database.MainDB.Delete(pubKeyJournalTopKey); err != nil {
		t.Fatal(err)
	}
	if top := journalTopForTest(t); top != -1 {
		t.Fatal("TOP still there")
	}
	sweeps := fullJournalSweeps.Load()
	if err := UnregisterPubKeysAboveStart(70); err != nil {
		t.Fatal(err)
	}
	if got := fullJournalSweeps.Load() - sweeps; got != 1 {
		t.Fatalf("%d full sweeps at the first start, want 1", got)
	}
	requireListed(t, k80, false, "the key of 80 after a start at 70")
	requireListed(t, k10, true, "the key of 10 after a start at 70")
	if journalEntriesAt(t, 80) != 0 || journalEntriesAt(t, 10) != 1 {
		t.Fatal("journal entries wrong after the sweep")
	}
	if top := journalTopForTest(t); top != 70 {
		t.Fatalf("TOP = %d after the first start, want 70", top)
	}
	if err := UnregisterPubKeysAboveStart(70); err != nil {
		t.Fatal(err)
	}
	if got := fullJournalSweeps.Load() - sweeps; got != 1 {
		t.Fatalf("the second start swept again (%d sweeps)", got)
	}
}

// TestStartupFullSweepWhenTopFarAbove: TOP beyond the per-height limit
// falls back to the full sweep, then TOP = start.
func TestStartupFullSweepWhenTopFarAbove(t *testing.T) {
	withTempRegistry(t)
	k := testKey(t, testIdentity(t, 0x6C), 0x7C, true)
	far := int64(10 + journalPerHeightScanLimit + 5)
	if err := registerPubKeyAtHeight(k, far, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	sweeps := fullJournalSweeps.Load()
	if err := UnregisterPubKeysAboveStart(10); err != nil {
		t.Fatal(err)
	}
	if fullJournalSweeps.Load()-sweeps != 1 {
		t.Fatal("no full sweep for a TOP beyond the per-height limit")
	}
	requireListed(t, k, false, "the far key")
	if top := journalTopForTest(t); top != 10 {
		t.Fatalf("TOP = %d", top)
	}
}

// TestStartupMetaFaults: an unreadable TOP or a failed TOP write stops the
// start as a registry fault.
func TestStartupMetaFaults(t *testing.T) {
	withTempRegistry(t)
	if err := registerPubKeyAtHeight(testKey(t, testIdentity(t, 0x6D), 0x7D, true), 20, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	restore := database.FailReadsWhereForTest(func(key []byte) bool { return string(key) == string(pubKeyJournalTopKey) })
	err := UnregisterPubKeysAboveStart(10)
	restore()
	if !errors.Is(err, pubkeys.ErrRegistryRead) {
		t.Fatalf("unreadable TOP: %v", err)
	}
	saved := putJournalMeta
	putJournalMeta = func(k, v []byte) error { return errors.New("injected") }
	err = UnregisterPubKeysAboveStart(10)
	putJournalMeta = saved
	if !errors.Is(err, pubkeys.ErrRegistryRead) {
		t.Fatalf("failed TOP write: %v", err)
	}
	// Malformed TOP: an error, never "absent".
	if err := database.MainDB.Put(pubKeyJournalTopKey, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := pubKeyJournalTop(); !errors.Is(err, pubkeys.ErrRegistryRead) {
		t.Fatalf("malformed TOP: %v", err)
	}
}

// writeRawJournal writes journal entries at heights from..to with the raw
// journal key.
func writeRawJournal(t *testing.T, from, to int64) {
	t.Helper()
	id := testIdentity(t, 0x5E)
	for h := from; h <= to; h++ {
		d := testIdentity(t, byte(h))
		if err := database.MainDB.Put(pubKeyJournalKey(h, d), id.GetBytes()); err != nil {
			t.Fatal(err)
		}
	}
}

// TestPruneFromAbsentCut (Review Focus 4): with no PJ+CUT pruning starts at
// height 0, 64 heights a call, never above the floor.
func TestPruneFromAbsentCut(t *testing.T) {
	withTempRegistry(t)
	writeRawJournal(t, 0, 200)
	if err := raisePubKeyJournalTop(200); err != nil {
		t.Fatal(err)
	}
	if cut, err := PrunePubKeyJournal(-1); err != nil || cut != -1 {
		t.Fatalf("PrunePubKeyJournal(-1) = %d, %v", cut, err)
	}
	if journalCutForTest(t) != -1 || journalEntriesAt(t, 0) != 1 {
		t.Fatal("a floor of -1 pruned something")
	}
	cut, err := PrunePubKeyJournal(100)
	if err != nil || cut != 63 {
		t.Fatalf("first prune: %d, %v", cut, err)
	}
	for h := int64(0); h <= 200; h++ {
		want := 1
		if h <= 63 {
			want = 0
		}
		if got := journalEntriesAt(t, h); got != want {
			t.Fatalf("height %d: %d entries after the first prune, want %d", h, got, want)
		}
	}
	if journalCutForTest(t) != 63 {
		t.Fatal("CUT not 63")
	}
	if cut, err = PrunePubKeyJournal(100); err != nil || cut != 100 {
		t.Fatalf("second prune: %d, %v", cut, err)
	}
	if cut, err = PrunePubKeyJournal(100); err != nil || cut != 100 {
		t.Fatalf("third prune: %d, %v", cut, err)
	}
	for h := int64(0); h <= 200; h++ {
		want := 1
		if h <= 100 {
			want = 0
		}
		if got := journalEntriesAt(t, h); got != want {
			t.Fatalf("height %d: %d entries, want %d", h, got, want)
		}
	}
	if top := journalTopForTest(t); top != 200 {
		t.Fatalf("TOP = %d after pruning", top)
	}
}

// TestPruneNeverAboveFloor: no call deletes an entry above the floor it is
// given, and a rewind to the floor after pruning still undoes everything
// above it while every registry answer at or below it stays.
func TestPruneNeverAboveFloor(t *testing.T) {
	withTempRegistry(t)
	type reg struct {
		k common.PubKey
		h int64
	}
	var regs []reg
	for i, h := range []int64{5, 20, 21, 30} {
		k := testKey(t, testIdentity(t, byte(0x40+i)), byte(0x30+i), true)
		if err := registerPubKeyAtHeight(k, h, common.SigName(), common.SigName2()); err != nil {
			t.Fatal(err)
		}
		regs = append(regs, reg{k, h})
	}
	before := registrySnapshot(t)
	if cut, err := PrunePubKeyJournal(20); err != nil || cut != 20 {
		t.Fatalf("prune: %d, %v", cut, err)
	}
	if journalEntriesAt(t, 21) != 1 || journalEntriesAt(t, 30) != 1 {
		t.Fatal("an entry above the floor was pruned")
	}
	// Every registry record but the pruned journal entries is unchanged.
	after := registrySnapshot(t)
	for k, v := range before {
		key := []byte(k)
		pruned := len(key) == pubKeyJournalKeyLen && common.GetInt64FromByte(key[2:10]) <= 20
		if pruned {
			if _, ok := after[k]; ok {
				t.Fatalf("journal entry %x at or below the floor kept", key)
			}
			continue
		}
		if string(after[k]) != string(v) && k != string(pubKeyJournalCutKey) {
			t.Fatalf("record %x changed by pruning", key)
		}
	}
	for _, r := range regs {
		if h, err := pubkeys.RegistrationHeight(r.k.Address.GetBytes()); err != nil || h != r.h {
			t.Fatalf("registration height of the key of %d: %d, %v", r.h, h, err)
		}
	}
	// The rewind to the floor.
	if err := UnregisterPubKeysAboveHeight(20, 30); err != nil {
		t.Fatal(err)
	}
	for _, r := range regs {
		requireListed(t, r.k, r.h <= 20, "after a rewind to the floor")
	}
}

// TestPersistPointPrunesJournal: a successful persist point prunes the
// journal up to the EVM journal floor; a failed one does not.
func TestPersistPointPrunesJournal(t *testing.T) {
	logger.InitLogger()
	switchDB(t)
	var calls []int64
	saved := pruneJournalAtPersist
	pruneJournalAtPersist = func(floor int64) (int64, error) {
		calls = append(calls, floor)
		return floor, errors.New("a pruning error is only logged")
	}
	t.Cleanup(func() { pruneJournalAtPersist = saved })
	msgs := replaceFatal(t)

	indexTestBlock(t, 3)
	PersistStateOrDie(3)
	if len(*msgs) != 0 {
		t.Fatalf("a pruning error stopped the node: %q", *msgs)
	}
	if len(calls) != 1 || calls[0] != State.JournalFloor() {
		t.Fatalf("prune calls %v, want one with the floor %d", calls, State.JournalFloor())
	}
	// A failed persist prunes nothing.

	restore := database.SetBatchFaultForTest(func(string) database.BatchFault { return database.BatchFaultBeforeWrite })
	indexTestBlock(t, 4)
	PersistStateOrDie(4)
	restore()
	if len(*msgs) != 1 || len(calls) != 1 {
		t.Fatalf("after a failed persist: %d fatal messages, %d prune calls", len(*msgs), len(calls))
	}
}
