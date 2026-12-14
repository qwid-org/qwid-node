package serverrpc

import (
	"bytes"
	"github.com/qwid-org/qwid-node/wallet"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// TestHandleDETSFillsTxHistory: the address-details views (webui explorer,
// history) are built from the DETS reply. Since the account state stopped
// carrying the history lists, DETS must fill them from the DB index like ACCT
// does - the regression here was a details view showing only the counters and
// no individual transactions.
func TestHandleDETSFillsTxHistory(t *testing.T) {
	defer account.TakeWriterForTest()()

	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB := database.MainDB
	database.MainDB = pdb
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB = savedDB
	})

	restore := account.SnapshotStateForTest()
	account.ResetStateForTest()

	t.Cleanup(restore)

	var addr [common.AddressLength]byte
	addr[0] = 0xDE

	account.SetAccountForTest(account.Account{Address: addr, Balance: 42})

	sent := common.Hash{}
	sent[0] = 0x11
	recv := common.Hash{}
	recv[0] = 0x22
	account.AddTransactionsSender(addr, sent)
	account.AddTransactionsRecipient(addr, recv)

	var reply []byte
	handleDETS(common.AccountDetailsRequest(addr[:])[4:], &reply)

	if len(reply) < 2 || string(reply[:2]) != "AC" {
		t.Fatalf("DETS reply = %q, expected the AC prefix", reply[:2])
	}
	acc := account.Account{}
	if err := acc.ReadReply(reply[2:]); err != nil {
		t.Fatalf("Unmarshal odpowiedzi DETS: %v", err)
	}
	if len(acc.TransactionsSender) != 1 || acc.TransactionsSender[0] != sent {
		t.Fatalf("sent list in the DETS reply = %v, expected [%x] - the address detail view "+
			"would show only counters and no transactions", acc.TransactionsSender, sent[:4])
	}
	if len(acc.TransactionsRecipient) != 1 || acc.TransactionsRecipient[0] != recv {
		t.Fatalf("received list in the DETS reply = %v, expected [%x]", acc.TransactionsRecipient, recv[:4])
	}
	if acc.SentCount != 1 || acc.ReceivedCount != 1 {
		t.Fatalf("counters = %d/%d, expected 1/1", acc.SentCount, acc.ReceivedCount)
	}
}

func TestUnknownAddressIsZeroAccount(t *testing.T) {
	owner := m1RPCNewKey(t)
	m1RPCState(t, owner)
	addr := rpcAddress(0x43)
	var reply []byte
	handleACCT(addr.GetBytes(), &reply)
	key, a, sent, received, err := account.DecodeAccountReply(reply)
	if err != nil || key != addr.ByteValue || a.Balance != 0 || a.HasCommitments() || a.PolicyInForce() || sent != 0 || received != 0 {
		t.Fatalf("default account: key %x, account %+v, error %v", key, a, err)
	}
}

func TestRepliesAreNormalised(t *testing.T) {
	defer account.TakeWriterForTest()()

	owner := m1RPCNewKey(t)
	m1RPCState(t, owner)
	h := max(common.GetHeight(), int64(1))
	a := account.GetAccount(owner.addr.ByteValue, h)
	before := func() [][]byte {
		var acct, dets, puba []byte
		handleACCT(owner.addr.GetBytes(), &acct)
		handleDETS(owner.addr.GetBytes(), &dets)
		handlePUBA(wallet.PUBAPayload(owner.addr, owner.addr), &puba)
		return [][]byte{acct, dets, puba}
	}
	want := before()
	a.RecoveryPendingCommit = [common.AddressLength]byte{18}
	a.SparePendingCommit = [common.AddressLength]byte{15}
	a.RecoveryPendingHeight = h
	a.PendingTransactionDelay = 20
	a.PolicyPendingHeight = h
	account.SetAccountForTest(a)
	account.RecordSchemeBreak(h)
	got := before()
	for i := range want {
		if !bytes.Equal(want[i], got[i]) {
			t.Fatalf("reply %d exposed a voided group", i)
		}
	}
}
