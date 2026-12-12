package transactionsPool

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// cancelledAt11 journals an escrow transfer held by block 10 and cancelled by
// block 11, with the void marker block 11 wrote (blocks.markVoided).
func cancelledAt11(t *testing.T) (transactionsDefinition.Transaction, []byte) {
	t.Helper()
	a := buildEscrowTx(1)
	t.Cleanup(func() { PoolTxEscrow.RemoveTransactionByHash(a.GetHash().GetBytes()) })
	BeginPendingPoolJournal(10)
	AddEscrowTransaction(a)
	EndPendingPoolJournal()
	BeginPendingPoolJournal(11)
	RemoveEscrowTransaction(a.GetHash().GetBytes())
	EndPendingPoolJournal()
	marker := append(common.VoidedTxDBPrefix[:], a.GetHash().GetBytes()...)
	if err := database.MainDB.Put(marker, common.VoidedRecord(11, common.VoidedCancelled)); err != nil {
		t.Fatal(err)
	}
	return a, marker
}

// restoredWithoutVoid checks that a rewind below block 11 left a pending
// transfer and no void marker: RPC VOID would report a void for it.
func restoredWithoutVoid(t *testing.T, a transactionsDefinition.Transaction, marker []byte) {
	t.Helper()
	if _, found, err := database.MainDB.GetOptional(marker); err != nil || found {
		t.Fatalf("after the rewind the restored transfer still has its void marker (found %v, %v): VOID reports a void", found, err)
	}
	if p, d := inEscrow(a); !p || !d {
		t.Fatalf("after the rewind the transfer is pending in pool=%v db=%v, want both", p, d)
	}
}

// R2-SALE-02: the undo of a cancellation restores the escrow entry and
// deletes the cancellation's void marker. A failed read of the marker used to
// be passed over and the journal entry deleted anyway, so the marker stayed
// for good beside the restored entry. Now the entry stays journalled and the
// next undo clears the marker.
func TestRewindLeavesNoVoidMarkerAfterAFailedMarkerRead(t *testing.T) {
	logger.InitLogger()
	defer withInMemoryDB(t)()
	a, marker := cancelledAt11(t)

	restore := database.FailReadsForTest(common.VoidedTxDBPrefix)
	UndoPendingPoolsAbove(10)
	restore()
	UndoPendingPoolsAbove(10)
	restoredWithoutVoid(t, a, marker)
}

// R2-SALE-02: the restored entry, the marker deletion and the journal key
// deletion are one batch. When it fails nothing of it is written, the undo
// returns an error (the rewind stops the node) and the entry stays
// journalled; the next undo - the next start - writes all of it.
func TestRewindRestoreAndVoidMarkerAreOneWrite(t *testing.T) {
	logger.InitLogger()
	defer withInMemoryDB(t)()
	a, marker := cancelledAt11(t)

	var tags []string
	restore := database.SetBatchFaultForTest(func(tag string) database.BatchFault {
		tags = append(tags, tag)
		if tag == pendingUndoBatchTag {
			return database.BatchFaultBeforeWrite
		}
		return database.BatchFaultNone
	})
	err := UndoPendingPoolsAbove(10)
	restore()
	if err == nil {
		t.Fatalf("a failed undo batch was not reported (batches %q)", tags)
	}
	if _, found, _ := database.MainDB.GetOptional(marker); !found {
		t.Fatal("the marker was deleted outside the failed batch")
	}
	if keys, _ := database.MainDB.LoadAllKeys(pendingJournalPrefix(11)); len(keys) == 0 {
		t.Fatal("the journal entry of the failed undo was deleted: no later undo can clear the marker")
	}
	if err := UndoPendingPoolsAbove(10); err != nil {
		t.Fatal(err)
	}
	restoredWithoutVoid(t, a, marker)
}
