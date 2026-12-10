package serverrpc

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// R2-COORD-01 (fix plan 05): "on our chain" is the inclusion mark IX, which
// a rewind removes, never the body archive TT, which it keeps. DETS and pool
// admission used to read TT, so a transaction whose block was rewound stayed
// "confirmed_db" and every resend was "already known".

// onChainDB opens a temporary database for a wired chain.
func onChainDB(t *testing.T) {
	t.Helper()
	logger.InitLogger()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB, savedHeight := database.MainDB, common.GetHeight()
	database.MainDB = pdb
	t.Cleanup(func() {
		common.SetHeight(savedHeight)
		pdb.Close()
		database.MainDB = savedDB
	})
}

// short is a reply's first bytes, for a failure message.
func short(reply []byte) string {
	if len(reply) > 24 {
		return fmt.Sprintf("%q... (%d bytes)", reply[:24], len(reply))
	}
	return fmt.Sprintf("%q", reply)
}

// detsLocation is DETS's reply for hash h and the location it names ("" for
// none).
func detsLocation(h []byte) (string, []byte) {
	var reply []byte
	handleDETS(h, &reply)
	if len(reply) > 3 && string(reply[:2]) == "TX" && len(reply) >= 3+int(reply[2]) {
		return string(reply[3 : 3+int(reply[2])]), reply
	}
	return "", reply
}

// appliedTransfer is X's transfer applied live in the block on the tip; it
// returns the transaction, its block and that block's parent.
func appliedTransfer(t *testing.T, c *wiredchain.Chain) (transactionsDefinition.Transaction, blocks.Block, blocks.Block) {
	t.Helper()
	tx := c.Tx(t, addressEndingIn(0x77), nil)
	tx.TxData.Amount = 1_000_000
	c.X.SignTx(t, &tx)
	parent := c.Tip
	return tx, c.Next(t, tx), parent
}

// rewind removes the tip's block, as a fork rewind does.
func rewind(t *testing.T, c *wiredchain.Chain, parent blocks.Block) {
	t.Helper()
	if !services.ResetAccountsAndBlocksSync(parent.GetHeader().Height) {
		t.Fatal("rewind refused")
	}
	c.Tip = parent
}

// onChainFacts answers, for tx not pooled: does DETS say confirmed, does IX
// hold it, and does admission answer "already known" (accepted, not pooled).
func onChainFacts(t *testing.T, stage string, tx transactionsDefinition.Transaction) (dets, ix, known bool) {
	t.Helper()
	h := tx.Hash.GetBytes()
	if transactionsPool.PoolsTx.HasTransaction(h) {
		t.Fatalf("%s: the transaction is pooled before admission", stage)
	}
	loc, _ := detsLocation(h)
	_, ix, err := transactionsPool.LookupIncludedTxHeight(h)
	if err != nil {
		t.Fatal(err)
	}
	err = transactionServices.AdmitLocalTransactions([]transactionsDefinition.Transaction{tx})
	known = err == nil && !transactionsPool.PoolsTx.HasTransaction(h)
	return strings.HasPrefix(loc, "confirmed_db"), ix, known
}

// TestOnChainParity: across apply, rewind and re-apply, "DETS says
// confirmed" <=> IX holds the hash <=> admission answers "already known" for
// a transaction that is not pooled.
func TestOnChainParity(t *testing.T) {
	onChainDB(t)
	c := wiredchain.New(t)
	tx, bl, parent := appliedTransfer(t, c)
	check := func(stage string, want bool) {
		t.Helper()
		dets, ix, known := onChainFacts(t, stage, tx)
		if dets != want || ix != want || known != want {
			t.Errorf("R2-COORD-01: %s: DETS confirmed %v, IX %v, admission already known %v; want all %v", stage, dets, ix, known, want)
		}
	}
	check("applied", true)
	rewind(t, c, parent)
	check("rewound", false) // admission pooled it again
	if _, err := wiredchain.ApplyLive(t, bl, parent); err != nil {
		t.Fatalf("re-applying the block: %v", err)
	}
	check("re-applied", true)
}

// TestOrphanedTxIsNotConfirmed: after its block is rewound, a transaction
// whose body stays in TT is (a) unknown to DETS, (b) admitted again by the
// pool - and then DETS reports it pooled (memory_main, R2-WEB-02). A failed
// read of IX is no answer: DETS replies with an error that is not "TX", and
// admission refuses it as a local fault.
func TestOrphanedTxIsNotConfirmed(t *testing.T) {
	onChainDB(t)
	c := wiredchain.New(t)
	tx, _, parent := appliedTransfer(t, c)
	rewind(t, c, parent)
	h := tx.Hash.GetBytes()
	if !transactionsDefinition.CheckFromDBPoolTx(common.TransactionDBPrefix[:], h) {
		t.Fatal("setup: the rewind dropped the TT body (this fix relies on TT being kept)")
	}

	restore := database.FailReadsForTest(common.IncludedTxDBPrefix)
	_, faulted := detsLocation(h)
	err := transactionServices.AdmitLocalTransactions([]transactionsDefinition.Transaction{tx})
	restore()
	if len(faulted) >= 2 && string(faulted[:2]) == "TX" {
		t.Errorf("an unreadable IX answered DETS %s: a bare or located TX reads as an answer", short(faulted))
	}
	if err == nil || !strings.Contains(err.Error(), "could not read its own state") {
		t.Errorf("an unreadable IX at admission: %v, want the local-fault refusal", err)
	}

	if loc, reply := detsLocation(h); string(reply) != "TX" {
		t.Errorf("R2-COORD-01 (a): DETS for the orphaned transaction answered %s (location %q), want the bare \"TX\" of an unknown hash", short(reply), loc)
	}
	if err := transactionServices.AdmitLocalTransactions([]transactionsDefinition.Transaction{tx}); err != nil || !transactionsPool.PoolsTx.HasTransaction(h) {
		t.Fatalf("R2-COORD-01 (b): the orphaned transaction was not admitted again: %v, pooled %v", err, transactionsPool.PoolsTx.HasTransaction(h))
	}
	if loc, _ := detsLocation(h); loc != "memory_main" {
		t.Errorf("the resent orphaned transaction is pooled; DETS said %q, want memory_main", loc)
	}
}

// R2-WEB-02, node half (adopted from the research test
// TestResearchR2Web02_PendingTransactionAnswersPoolDB): admission pools a
// transaction AND stores its body in D0, so a transaction waiting in the
// main pool is pooled, not a stale D0 body.
func TestPendingTransactionAnswersMemoryMain(t *testing.T) {
	onChainDB(t)
	withEmptyPools(t)
	tx := txFrom(addressEndingIn(43), 43)
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	var err error
	if tx.Signature, err = common.GetSignatureFromBytes(make([]byte, common.SignatureLength()), tx.TxParam.Sender); err != nil {
		t.Fatal(err)
	}
	if err := tx.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	if loc, _ := detsLocation(tx.Hash.GetBytes()); loc != "pool_db" {
		t.Fatalf("a D0 body in no pool: DETS said %q, want pool_db", loc)
	}
	transactionsPool.PoolsTx.AddTransaction(tx, tx.Hash)
	if loc, _ := detsLocation(tx.Hash.GetBytes()); loc != "memory_main" {
		t.Fatalf("R2-WEB-02: a transaction waiting in the main pool answered %q, want memory_main", loc)
	}
}

// genesisDB stores block 0 listing the genesis transaction g, whose body is
// in TT (genesis writes no IX), and another TT body o that no block lists.
func genesisDB(t *testing.T) (g, o []byte) {
	t.Helper()
	onChainDB(t)
	withEmptyPools(t)
	body := func(marker byte) transactionsDefinition.Transaction {
		tx := txFrom(addressEndingIn(marker), marker)
		if err := tx.CalcHashAndSet(); err != nil {
			t.Fatal(err)
		}
		var err error
		if tx.Signature, err = common.GetSignatureFromBytes(make([]byte, common.SignatureLength()), tx.TxParam.Sender); err != nil {
			t.Fatal(err)
		}
		if err := tx.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	gt, ot := body(51), body(52)
	sig, err := common.GetSignatureFromBytes([]byte{0, 1, 2, 3}, common.EmptyAddress())
	if err != nil {
		t.Fatal(err)
	}
	bl := blocks.Block{BaseBlock: blocks.BaseBlock{BaseHeader: blocks.BaseHeader{PreviousHash: common.EmptyHash(), DelegatedAccount: common.EmptyAddress(),
		OperatorAccount: common.EmptyAddress(), Height: 0, Encryption1: []byte{}, Encryption2: []byte{}, SignatureMessage: []byte{1}, Signature: sig},
		BlockTimeStamp: 1000, PriceOracleData: []byte{}, RandOracleData: []byte{}}, TransactionsHashes: []common.Hash{gt.Hash}}
	if bl.BlockHash, err = bl.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
	if err := bl.StoreBlock(); err != nil {
		t.Fatal(err)
	}
	return gt.Hash.GetBytes(), ot.Hash.GetBytes()
}

// A genesis transaction is on our chain without an IX mark: DETS says
// confirmed. A TT body no block of ours lists is unknown. A failed read of
// block 0 is no answer.
func TestDETSGenesisTransactionIsConfirmed(t *testing.T) {
	g, o := genesisDB(t)
	if loc, _ := detsLocation(g); loc != "confirmed_db" {
		t.Errorf("a genesis transaction answered %q, want confirmed_db", loc)
	}
	if _, reply := detsLocation(o); string(reply) != "TX" {
		t.Errorf("a TT body no block of ours lists answered %s, want the bare TX", short(reply))
	}
	restore := database.FailReadsForTest(common.BlockByHeightDBPrefix)
	_, reply := detsLocation(o)
	restore()
	if len(reply) >= 2 && string(reply[:2]) == "TX" {
		t.Errorf("an unreadable block 0 answered DETS %s", short(reply))
	}
}
