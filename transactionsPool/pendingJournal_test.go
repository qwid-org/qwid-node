package transactionsPool

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func inEscrow(tx transactionsDefinition.Transaction) (pool, db bool) {
	pool = PoolTxEscrow.TransactionExists(tx.GetHash().GetBytes())
	// A raw read: LoadFromDBPoolTx refuses a held entry, whose Height differs
	// from the signed body.
	b, err := database.MainDB.Get(append(common.EscrowPoolDBPrefix[:], tx.GetHash().GetBytes()...))
	return pool, err == nil && len(b) > 0
}

// Audit 2026-10-07 F3-07: a rewind brings the escrow pool back to the target
// height - settlements above it come back, entries added above it go - and a
// re-applied block first undoes what a cut-short apply of it left behind.
func TestRewindRestoresTheEscrowPool(t *testing.T) {
	logger.InitLogger()
	defer withInMemoryDB(t)()
	a, b, c := buildEscrowTx(1), buildEscrowTx(2), buildEscrowTx(3)
	t.Cleanup(func() {
		for _, tx := range []transactionsDefinition.Transaction{a, b, c} {
			PoolTxEscrow.RemoveTransactionByHash(tx.GetHash().GetBytes())
		}
	})
	check := func(when string, tx transactionsDefinition.Transaction, want bool) {
		t.Helper()
		if p, d := inEscrow(tx); p != want || d != want {
			t.Fatalf("%s: tx %d in pool=%v db=%v, want %v", when, tx.TxParam.Nonce, p, d, want)
		}
	}

	BeginPendingPoolJournal(10) // block 10 holds a
	AddEscrowTransaction(a)
	EndPendingPoolJournal()
	BeginPendingPoolJournal(11) // block 11 settles a and holds b
	RemoveEscrowTransaction(a.GetHash().GetBytes())
	AddEscrowTransaction(b)
	EndPendingPoolJournal()
	check("after block 11", a, false)
	check("after block 11", b, true)

	BeginPendingPoolJournal(12) // block 12 holds c, then the node crashes
	AddEscrowTransaction(c)
	BeginPendingPoolJournal(12) // block 12 applied again
	check("re-applying block 12", c, false)
	EndPendingPoolJournal()

	UndoPendingPoolsAbove(10)
	check("rewound to 10", a, true)
	check("rewound to 10", b, false)
	UndoPendingPoolsAbove(9)
	check("rewound to 9", a, false)
	UndoPendingPoolsAbove(9) // nothing left to undo
	check("rewound to 9 twice", a, false)
}

// Audit 2026-10-07 F3-08: an escrow entry whose Height block application reset
// to its inclusion block survives a restart. It used to fail the loader's
// hash check and be deleted. Without its signed original it is kept but not
// loaded.
func TestHeldEscrowSurvivesRestart(t *testing.T) {
	logger.InitLogger()
	defer withInMemoryDB(t)()
	signed := buildEscrowTx(7)
	t.Cleanup(func() { PoolTxEscrow.RemoveTransactionByHash(signed.GetHash().GetBytes()) })
	if err := signed.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	held := signed
	held.Height = 250 // what ProcessTransaction does on inclusion
	MarkTxIncluded(held.GetHash().GetBytes(), held.Height)
	AddEscrowTransaction(held)
	PoolTxEscrow.RemoveTransactionByHash(held.GetHash().GetBytes()) // restart: memory is gone

	if err := LoadEscrowPoolFromDB(); err != nil {
		t.Fatal(err)
	}
	got, ok := PoolTxEscrow.GetTransactionByHash(held.GetHash().GetBytes())
	if !ok || got.Height != 250 {
		t.Fatalf("held escrow after restart: present=%v height=%d, want present at 250", ok, got.Height)
	}

	// Without the signed original: kept in the DB, not loaded.
	PoolTxEscrow.RemoveTransactionByHash(held.GetHash().GetBytes())
	if err := transactionsDefinition.RemoveTransactionFromDBbyHash(common.TransactionDBPrefix[:], signed.GetHash().GetBytes()); err != nil {
		t.Fatal(err)
	}
	if err := LoadEscrowPoolFromDB(); err != nil {
		t.Fatal(err)
	}
	if PoolTxEscrow.TransactionExists(held.GetHash().GetBytes()) {
		t.Fatal("an entry without its signed original was loaded")
	}
	if _, db := inEscrow(held); !db {
		t.Fatal("an entry without its signed original was deleted")
	}
}

// A rewind target with a long journal at and below it, and a few entries
// above. The entries above are undone newest first. An entry at the target
// that does not decode is left in place and does not stop the undo.
func TestPendingJournalUndoReadsOnlyAboveTarget(t *testing.T) {
	logger.InitLogger()
	defer withInMemoryDB(t)()
	a, b, c, kept := buildEscrowTx(1), buildEscrowTx(2), buildEscrowTx(3), buildEscrowTx(4)
	t.Cleanup(func() {
		for _, tx := range []transactionsDefinition.Transaction{a, b, c, kept} {
			PoolTxEscrow.RemoveTransactionByHash(tx.GetHash().GetBytes())
		}
	})

	const target = int64(10)
	BeginPendingPoolJournal(target)
	AddEscrowTransaction(kept)
	EndPendingPoolJournal()
	BeginPendingPoolJournal(11) // added, then removed: only newest-first brings it back to absent
	AddEscrowTransaction(a)
	RemoveEscrowTransaction(a.GetHash().GetBytes())
	EndPendingPoolJournal()
	BeginPendingPoolJournal(12)
	AddEscrowTransaction(b)
	EndPendingPoolJournal()
	BeginPendingPoolJournal(13)
	AddEscrowTransaction(c)
	EndPendingPoolJournal()
	// More entries above the target than one read page, so a rewind that
	// stops after the first page leaves some of them behind.
	extra := buildEscrowTx(5)
	extraBody := append([]byte{journalEscrow, journalAdded}, extra.GetBytes()...)
	const above = 70
	for seq := uint32(0); seq < above; seq++ {
		k := binary.BigEndian.AppendUint32(pendingJournalPrefix(14), seq)
		if err := database.MainDB.Put(k, extraBody); err != nil {
			t.Fatal(err)
		}
	}

	garbage := []byte{'E', 'A', 0x01}
	for h := int64(1); h <= target; h++ {
		for seq := uint32(0); seq < 40; seq++ {
			if h == target && seq == 0 {
				continue // the real entry at the target
			}
			k := binary.BigEndian.AppendUint32(pendingJournalPrefix(h), seq)
			if err := database.MainDB.Put(k, garbage); err != nil {
				t.Fatal(err)
			}
		}
	}
	boundary := binary.BigEndian.AppendUint32(pendingJournalPrefix(target), ^uint32(0))
	if err := database.MainDB.Put(boundary, garbage); err != nil {
		t.Fatal(err)
	}
	short := append(pendingJournalPrefix(target-1), []byte{1, 2, 3}...)
	if err := database.MainDB.Put(short, []byte{1}); err != nil {
		t.Fatal(err)
	}

	var seen [][]byte
	notePendingJournalReadForTest = func(k []byte) {
		seen = append(seen, append([]byte(nil), k...))
	}
	t.Cleanup(func() { notePendingJournalReadForTest = nil })
	if err := UndoPendingPoolsAbove(target); err != nil {
		t.Fatalf("undo above %d: %v", target, err)
	}
	floor := pendingJournalPrefix(target + 1)
	for _, k := range seen {
		if bytes.Compare(k, floor) < 0 {
			t.Fatalf("undo read a journal key at or below the target: %x", k)
		}
	}
	if len(seen) != above+4 {
		t.Fatalf("undo read %d journal keys, want the %d above the target", len(seen), above+4)
	}
	if p, d := inEscrow(a); p || d {
		t.Fatalf("the transfer added and then removed came back (pool=%v db=%v): an older journal entry was applied first", p, d)
	}
	if p, d := inEscrow(b); p || d {
		t.Fatalf("entry from height 12 still pending (pool=%v db=%v)", p, d)
	}
	if p, d := inEscrow(c); p || d {
		t.Fatalf("entry from height 13 still pending (pool=%v db=%v)", p, d)
	}
	if p, d := inEscrow(kept); !p || !d {
		t.Fatalf("the entry at the target is pending in pool=%v db=%v, want both", p, d)
	}
	if _, found, err := database.MainDB.GetOptional(boundary); err != nil || !found {
		t.Fatalf("a journal entry at the target was not left in place (found %v, %v)", found, err)
	}
	if _, found, err := database.MainDB.GetOptional(short); err != nil || !found {
		t.Fatalf("a short journal key below the target was not left in place (found %v, %v)", found, err)
	}
	for seq := uint32(0); seq < above; seq++ {
		k := binary.BigEndian.AppendUint32(pendingJournalPrefix(14), seq)
		if _, found, err := database.MainDB.GetOptional(k); err != nil || found {
			t.Fatalf("journal entry at height 14 sequence %d still stored (found %v, %v)", seq, found, err)
		}
	}
}

// An entry above the target that cannot be undone stops the rewind and stays
// stored, named in the error.
func TestMalformedPendingJournalEntryAboveTargetStops(t *testing.T) {
	logger.InitLogger()
	check := func(t *testing.T, key []byte) {
		t.Helper()
		err := UndoPendingPoolsAbove(10)
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%x", key)) {
			t.Fatalf("undo error %v, want the key %x", err, key)
		}
		if _, found, gerr := database.MainDB.GetOptional(key); gerr != nil || !found {
			t.Fatalf("the journal entry is gone (found %v, %v)", found, gerr)
		}
	}
	t.Run("body does not decode", func(t *testing.T) {
		defer withInMemoryDB(t)()
		key := binary.BigEndian.AppendUint32(pendingJournalPrefix(20), 0)
		if err := database.MainDB.Put(key, []byte{'E', 'A', 0x01}); err != nil {
			t.Fatal(err)
		}
		check(t, key)
	})
	t.Run("wrong length", func(t *testing.T) {
		defer withInMemoryDB(t)()
		key := append(pendingJournalPrefix(21), []byte{9}...)
		if err := database.MainDB.Put(key, []byte{1}); err != nil {
			t.Fatal(err)
		}
		check(t, key)
	})
}

// A target below -1 must still reach every height: the seek key is a uint64
// and must not wrap past the whole journal.
func TestPendingJournalUndoBelowZeroReachesEveryHeight(t *testing.T) {
	logger.InitLogger()
	defer withInMemoryDB(t)()
	key := append(pendingJournalPrefix(1), []byte{9}...)
	if err := database.MainDB.Put(key, []byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := UndoPendingPoolsAbove(-5); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%x", key)) {
		t.Fatalf("undo above -5: error %v, want the key %x at height 1", err, key)
	}
}
