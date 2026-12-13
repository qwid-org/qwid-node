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

func journalKey(height int64, seq uint32) []byte {
	return binary.BigEndian.AppendUint32(pendingJournalPrefix(height), seq)
}

func stored(t *testing.T, key []byte) ([]byte, bool) {
	t.Helper()
	v, found, err := database.MainDB.GetOptional(key)
	if err != nil {
		t.Fatal(err)
	}
	return v, found
}

// A recovery longer than two pages undoes each page, newest first, before it
// reads the next one: the keys held in memory stay one page.
func TestPendingJournalUndoPagesBackward(t *testing.T) {
	logger.InitLogger()
	defer withInMemoryDB(t)()
	tx := buildEscrowTx(41)
	body := append([]byte{journalEscrow, journalAdded}, tx.GetBytes()...)
	const n = 2*pendingJournalPage + 10
	for i := uint32(0); i < n; i++ {
		if err := database.MainDB.Put(journalKey(30+int64(i/8), i%8), body); err != nil {
			t.Fatal(err)
		}
	}
	var read [][]byte
	notePendingJournalReadForTest = func(k []byte) {
		if len(read) > 0 && len(read)%pendingJournalPage == 0 {
			for _, old := range read[len(read)-pendingJournalPage:] {
				if _, found := stored(t, old); found {
					t.Errorf("page ending %x read while %x of the page before is still journalled", k, old)
				}
			}
		}
		if len(read) > 0 && bytes.Compare(k, read[len(read)-1]) >= 0 {
			t.Errorf("key %x read after %x: not newest first", k, read[len(read)-1])
		}
		read = append(read, append([]byte(nil), k...))
	}
	t.Cleanup(func() { notePendingJournalReadForTest = nil })
	if err := UndoPendingPoolsAbove(29); err != nil {
		t.Fatal(err)
	}
	if len(read) != n {
		t.Fatalf("read %d journal keys, want %d", len(read), n)
	}
	for i := uint32(0); i < n; i++ {
		if _, found := stored(t, journalKey(30+int64(i/8), i%8)); found {
			t.Fatalf("entry %d still journalled", i)
		}
	}
}

// An entry above the target that decodes but cannot be undone exactly stops
// the undo with its key named, and changes nothing: the journal key, the pool
// and its record, and the void marker stay.
func TestPendingJournalEntryNotUndoneStops(t *testing.T) {
	logger.InitLogger()
	const height = int64(20)
	cases := map[string]func(t *testing.T, tx transactionsDefinition.Transaction) []byte{
		"unknown pool": func(t *testing.T, tx transactionsDefinition.Transaction) []byte {
			return append([]byte{'X', journalRemoved}, tx.GetBytes()...)
		},
		"unknown kind": func(t *testing.T, tx transactionsDefinition.Transaction) []byte {
			return append([]byte{journalEscrow, 'Z'}, tx.GetBytes()...)
		},
		"trailing byte": func(t *testing.T, tx transactionsDefinition.Transaction) []byte {
			return append(append([]byte{journalEscrow, journalRemoved}, tx.GetBytes()...), 0)
		},
		"restore refused": func(t *testing.T, tx transactionsDefinition.Transaction) []byte {
			// A full pool: the one place it holds is taken.
			saved := PoolTxEscrow
			PoolTxEscrow = NewTransactionPool(1, 1)
			t.Cleanup(func() { PoolTxEscrow = saved })
			other := buildEscrowTx(52)
			if !PoolTxEscrow.AddTransaction(other, other.GetHash()) {
				t.Fatal("setup: the pool took nothing")
			}
			return append([]byte{journalEscrow, journalRemoved}, tx.GetBytes()...)
		},
	}
	for name, entry := range cases {
		t.Run(name, func(t *testing.T) {
			defer withInMemoryDB(t)()
			tx := buildEscrowTx(51)
			hash := tx.GetHash().GetBytes()
			t.Cleanup(func() { PoolTxEscrow.RemoveTransactionByHash(hash) })
			body := entry(t, tx)
			key := journalKey(height, 0)
			if err := database.MainDB.Put(key, body); err != nil {
				t.Fatal(err)
			}
			voidKey := append(common.VoidedTxDBPrefix[:], hash...)
			void := common.VoidedRecord(height, common.VoidedCancelled)
			if err := database.MainDB.Put(voidKey, void); err != nil {
				t.Fatal(err)
			}
			poolBefore := PoolTxEscrow.NumberOfTransactions()

			err := UndoPendingPoolsAbove(height - 1)
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%x", key)) {
				t.Fatalf("undo error %v, want one naming %x", err, key)
			}
			if v, found := stored(t, key); !found || !bytes.Equal(v, body) {
				t.Fatal("the journal entry was dropped")
			}
			if v, found := stored(t, voidKey); !found || !bytes.Equal(v, void) {
				t.Fatal("the void marker was changed")
			}
			if PoolTxEscrow.TransactionExists(hash) || PoolTxEscrow.NumberOfTransactions() != poolBefore {
				t.Fatal("the escrow pool was changed")
			}
			if _, d := inEscrow(tx); d {
				t.Fatal("the escrow record was written")
			}
		})
	}
}

// Pruning to the journal floor F keeps every entry a rewind can still need:
// a rewind to F after the prune brings the pools back to F exactly.
func TestPendingJournalPruneKeepsWhatARewindToTheFloorNeeds(t *testing.T) {
	logger.InitLogger()
	defer withInMemoryDB(t)()
	a, b, c, d := buildEscrowTx(61), buildEscrowTx(62), buildEscrowTx(63), buildEscrowTx(64)
	t.Cleanup(func() {
		for _, tx := range []transactionsDefinition.Transaction{a, b, c, d} {
			PoolTxEscrow.RemoveTransactionByHash(tx.GetHash().GetBytes())
		}
	})
	block := func(h int64, f func()) {
		if err := BeginPendingPoolJournal(h); err != nil {
			t.Fatal(err)
		}
		f()
		EndPendingPoolJournal()
	}
	block(8, func() { AddEscrowTransaction(a) })
	block(9, func() { AddEscrowTransaction(b) })
	block(10, func() { RemoveEscrowTransaction(a.GetHash().GetBytes()); AddEscrowTransaction(c) })
	block(11, func() { RemoveEscrowTransaction(b.GetHash().GetBytes()); AddEscrowTransaction(d) })

	const floor = 9
	n, err := PrunePendingPoolJournal(floor)
	if err != nil || n != 2 {
		t.Fatalf("pruned %d, %v; want the 2 entries of heights 8 and 9", n, err)
	}
	for _, h := range []int64{8, 9} {
		if _, found := stored(t, journalKey(h, 0)); found {
			t.Fatalf("entry at height %d kept", h)
		}
	}
	for _, k := range [][]byte{journalKey(10, 0), journalKey(10, 1), journalKey(11, 0), journalKey(11, 1)} {
		if _, found := stored(t, k); !found {
			t.Fatalf("entry %x above the floor pruned", k)
		}
	}
	if err := UndoPendingPoolsAbove(floor); err != nil {
		t.Fatal(err)
	}
	for _, w := range []struct {
		tx   transactionsDefinition.Transaction
		want bool
	}{{a, true}, {b, true}, {c, false}, {d, false}} {
		if p, db := inEscrow(w.tx); p != w.want || db != w.want {
			t.Fatalf("after the rewind to the floor tx %d in pool=%v db=%v, want %v", w.tx.TxParam.Nonce, p, db, w.want)
		}
	}
}

// One prune deletes at most pendingJournalPruneKeys keys, oldest first, and
// never one above the floor; the next calls take the rest.
func TestPendingJournalPruneIsBounded(t *testing.T) {
	logger.InitLogger()
	defer withInMemoryDB(t)()
	if n, err := PrunePendingPoolJournal(-1); err != nil || n != 0 {
		t.Fatalf("floor -1 pruned %d, %v", n, err)
	}
	const extra = 3
	b := database.NewBatch()
	for i := range pendingJournalPruneKeys + extra {
		b.Put(journalKey(1+int64(i%4), uint32(i)), []byte{1})
	}
	above := journalKey(5, 0)
	b.Put(above, []byte{1})
	if err := database.MainDB.CommitBatch(b); err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{pendingJournalPruneKeys, extra, 0} {
		if n, err := PrunePendingPoolJournal(4); err != nil || n != want {
			t.Fatalf("call %d pruned %d, %v; want %d", i+1, n, err, want)
		}
	}
	if _, found := stored(t, above); !found {
		t.Fatal("the entry above the floor was pruned")
	}
}
