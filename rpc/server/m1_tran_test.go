package serverrpc

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Audit 2026-12-04 M1: TRAN decoded with the shared decoder, which skipped
// Verify for items under the topic keys NN and SS, and pool admission did not
// verify either - a forged transaction submitted under NN reached the pending
// spend, the pool and D0. TRAN takes transactions under TT only, and
// admission verifies.

type m1RPCKey struct {
	s    oqs.Signature
	pub  []byte
	addr common.Address
}

func m1RPCNewKey(t *testing.T) m1RPCKey {
	t.Helper()
	var k m1RPCKey
	if err := k.s.Init(common.SigName(), nil); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	var err error
	if k.pub, err = k.s.GenerateKeyPair(); err != nil {
		t.Fatal(err)
	}
	if k.addr, err = common.PubKeyToAddress(k.pub, true); err != nil {
		t.Fatal(err)
	}
	return k
}

func (k m1RPCKey) sign(t *testing.T, tx *transactionsDefinition.Transaction) {
	t.Helper()
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	msg, err := common.SigningMessage(common.KindTx, tx.Hash.GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := k.s.Sign(msg)
	if err != nil {
		t.Fatal(err)
	}
	if tx.Signature, err = common.GetSignatureFromBytes(append([]byte{0}, raw...), tx.TxParam.Sender); err != nil {
		t.Fatal(err)
	}
}

// m1RPCState: a fresh DB, key registry and pool, and victim registered,
// funded and covered by a spare commitment.
func m1RPCState(t *testing.T, victim m1RPCKey) {
	t.Helper()
	logger.InitLogger()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB, savedTrie, savedPool := database.MainDB, pubkeys.GlobalMerkleTree, transactionsPool.PoolsTx
	database.MainDB = pdb
	pubkeys.InitPermanentTrie()
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
	account.AccountsRWMutex.Lock()
	savedAccounts := account.Accounts
	spare := rpcAddress(0xEE)
	account.Accounts = account.AccountsType{AllAccounts: map[[common.AddressLength]byte]account.Account{
		victim.addr.ByteValue: {Address: victim.addr.ByteValue, Balance: 1_000_000_000_000, SpareCommit: spare.ByteValue},
	}}
	account.AccountsRWMutex.Unlock()
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB, pubkeys.GlobalMerkleTree, transactionsPool.PoolsTx = savedDB, savedTrie, savedPool
		account.AccountsRWMutex.Lock()
		account.Accounts = savedAccounts
		account.AccountsRWMutex.Unlock()
	})
	var pk common.PubKey
	if err := pk.Init(victim.pub, victim.addr); err != nil {
		t.Fatal(err)
	}
	pk.Primary, pk.MainAddress = true, victim.addr
	if err := blocks.StorePubKey(pk); err != nil {
		t.Fatal(err)
	}
	if err := blocks.StorePubKeyInPatriciaTrie(pk, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
}

func m1RPCTransfer(sender common.Address, nonce int64) transactionsDefinition.Transaction {
	return transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: rpcAddress(0x42), Amount: 5_000_000},
		Height:  common.GetHeight(), GasPrice: 1, GasUsage: 100_000,
	}
}

func m1TRAN(t *testing.T, topic [2]byte, tx transactionsDefinition.Transaction) string {
	t.Helper()
	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), topic)
	if err != nil {
		t.Fatal(err)
	}
	var reply []byte
	handleTRAN(msg.GetBytes(), &reply)
	return string(reply)
}

func TestM1TRANRefusesForgedTransactionUnderNonceTopic(t *testing.T) {
	victim, forger := m1RPCNewKey(t), m1RPCNewKey(t)
	m1RPCState(t, victim)
	for i, topic := range [][2]byte{tcpip.NonceTopic, tcpip.SelfNonceTopic} {
		tx := m1RPCTransfer(victim.addr, int64(10+i))
		forger.sign(t, &tx)
		reply := m1TRAN(t, topic, tx)
		if !strings.HasPrefix(reply, "transaction rejected") {
			t.Errorf("a forged transaction under %s was answered %q", topic[:], reply)
		}
		if got := transactionsPool.PoolsTx.PendingSpend(victim.addr.ByteValue[:]); got != 0 {
			t.Errorf("%s: the forged transaction raised the victim's pending spend to %d", topic[:], got)
		}
		if transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()) ||
			transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], tx.Hash.GetBytes()) {
			t.Errorf("%s: the forged transaction reached the pool or D0", topic[:])
		}
	}
	// Even a validly signed transaction is refused under another topic: TRAN
	// takes the transaction topic only.
	valid := m1RPCTransfer(victim.addr, 20)
	victim.sign(t, &valid)
	if reply := m1TRAN(t, tcpip.NonceTopic, valid); !strings.Contains(reply, "topic") {
		t.Errorf("a submission under NN was answered %q", reply)
	}
}

func TestM1TRANAdmitsValidAndRefusesForgedUnderTT(t *testing.T) {
	victim, forger := m1RPCNewKey(t), m1RPCNewKey(t)
	m1RPCState(t, victim)
	forged := m1RPCTransfer(victim.addr, 1)
	forger.sign(t, &forged)
	if reply := m1TRAN(t, tcpip.TransactionTopic, forged); !strings.HasPrefix(reply, "transaction rejected") {
		t.Fatalf("a forged transaction under TT was answered %q", reply)
	}
	if transactionsPool.PoolsTx.PendingSpend(victim.addr.ByteValue[:]) != 0 {
		t.Fatal("a forged transaction under TT raised the pending spend")
	}
	valid := m1RPCTransfer(victim.addr, 2)
	victim.sign(t, &valid)
	if reply := m1TRAN(t, tcpip.TransactionTopic, valid); reply != "transaction sent" {
		t.Fatalf("a valid transaction under TT was answered %q", reply)
	}
	if !transactionsPool.PoolsTx.TransactionExists(valid.Hash.GetBytes()) {
		t.Fatal("a valid TRAN submission is not in the pool")
	}
}
