package transactionServices

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// DEVNET-02: a hash this node banned is refused by TRAN, naming the ban. It
// used to answer "already known", which TRAN reports as success.
func TestAdmitLocalRefusesBannedTransaction(t *testing.T) {
	rich := admitSender(t, 1_000_000_000)
	tx := rich.signed(t, admitTx(rich.addr, admitAddr(2), 5, common.GetHeight(), 1))
	transactionsPool.PoolsTx.BlockTransactionByHash(tx.Hash.GetBytes())

	err := AdmitLocalTransactions([]transactionsDefinition.Transaction{tx})
	if err == nil || !strings.Contains(err.Error(), "banned") {
		t.Fatalf("a banned transaction was answered %v, want the ban", err)
	}
	if transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()) {
		t.Fatal("a banned transaction entered the pool")
	}
}

// The answer to our st for a banned hash is handled as before: answered
// "already known" and its body not stored outside the pool.
func TestSolicitedBannedBodyHandledAsBefore(t *testing.T) {
	rich := admitSender(t, 1_000_000_000)
	withSendChan(t)
	tx := rich.signed(t, admitTx(rich.addr, admitAddr(2), 5, common.GetHeight(), 1))
	h := tx.Hash.GetBytes()
	transactionsPool.PoolsTx.BlockTransactionByHash(h)

	SendGT([4]byte{10, 79, 1, 2}, [][]byte{h}, "st")
	if res := admitSolicited(tx); res != alreadyKnown {
		t.Fatalf("a solicited banned body was answered %q, want already known", res)
	}
	if inD0(h) {
		t.Fatal("a solicited banned body was stored outside the pool")
	}
}
