package transactionServices

import (
	"bytes"
	"github.com/qwid-org/qwid-node/internal/testkeys"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// unverifiableTx is a transaction that fails Verify under the current state:
// it carries a public key (so the bx handler can verify it) and a signature
// that key never made - as a transaction whose authorising registration lies
// earlier in the same sync batch looks to a node that has not applied it.
func unverifiableTx(t *testing.T, marker byte) transactionsDefinition.Transaction {
	t.Helper()
	tx := keylessTx(t, marker)
	var pk common.PubKey
	if err := testkeys.Init(&pk, bytes.Repeat([]byte{marker}, common.PubKeyLength()), tx.TxParam.Sender); err != nil {
		t.Fatal(err)
	}
	tx.TxData.Pubkey = pk
	tx.GasUsage = tx.MinGasUsage()
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	if tx.Verify(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2()) {
		t.Fatal("test transaction unexpectedly verifies")
	}
	return tx
}

// AUD5-FINAL (review Important 1): once the verified-ahead record has lapsed
// and IsSyncing is false, a body this node asked for (a block of the batch it
// is fetching lists it) must still be stored even though it fails Verify on
// the current state - block application verifies it in context. Otherwise the
// batch never completes and the record cannot re-arm from the same headers.
// An unsolicited body is still dropped.
func TestSolicitedBodyStoredAfterVerifiedAheadLapses(t *testing.T) {
	withBxTestDB(t)
	ClearExpectedTxBodies()
	common.ClearVerifiedAhead()
	savedHeight := common.GetHeight()
	savedSyncing := common.IsSyncing.Load()
	now := time.Now()
	restoreClock := common.SetVerifiedAheadClockForTest(func() time.Time { return now })
	savedSweep := transactionsPool.SweepNow
	t.Cleanup(func() {
		restoreClock()
		common.ClearVerifiedAhead()
		common.SetHeight(savedHeight)
		common.IsSyncing.Store(savedSyncing)
		ClearExpectedTxBodies()
		transactionsPool.SweepNow = savedSweep
	})

	// A node at 100 verified headers up to 120; the body fetch outlived the
	// record and the sync loop cleared IsSyncing.
	common.SetHeight(100)
	solicited := unverifiableTx(t, 0xE1)
	common.SetVerifiedAhead(common.VerifiedAheadNow(), 120, now.Add(common.VerifiedAheadTTL), solicited.Hash)
	now = now.Add(common.VerifiedBodyFetchLimit + time.Second)
	if common.VerifiedAhead() != 0 {
		t.Fatal("the record did not lapse")
	}
	common.IsSyncing.Store(false)
	// The same headers cannot re-arm it while our height stands still.
	common.SetVerifiedAhead(common.VerifiedAheadNow(), 120, now.Add(common.VerifiedAheadTTL), solicited.Hash)
	if common.VerifiedAhead() != 0 {
		t.Fatal("precondition: the same batch re-armed the lapsed record")
	}

	ExpectTxBodies([][]byte{solicited.Hash.GetBytes()})
	OnMessage([4]byte{198, 51, 100, 20}, bxMessage(solicited))

	if !transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], solicited.Hash.GetBytes()) {
		t.Fatal("a solicited body that fails Verify on the current state was dropped after the record lapsed")
	}
	block := blocks.Block{TransactionsHashes: []common.Hash{solicited.Hash}}
	if missing := blocks.IsAllTransactions(block); len(missing) != 0 {
		t.Fatalf("the batch still misses %d body(ies)", len(missing))
	}
	if transactionsPool.PoolsTx.TransactionExists(solicited.Hash.GetBytes()) {
		t.Fatal("a body stored for a block was admitted to the pool (M1)")
	}

	// Unsolicited: dropped as before.
	unsolicitedTx := unverifiableTx(t, 0xE2)
	OnMessage([4]byte{198, 51, 100, 21}, bxMessage(unsolicitedTx))
	if transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], unsolicitedTx.Hash.GetBytes()) {
		t.Fatal("an unsolicited body was stored")
	}

	// D0 leak: if its block never arrives, the unverified body is swept once
	// the expectation window has passed.
	transactionsPool.SweepNow = func() time.Time { return time.Now().Add(expectedBodyForget + time.Minute) }
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], solicited.Hash.GetBytes()) {
		t.Fatal("an unverified solicited body outlived the expectation window with no block for it")
	}
}
