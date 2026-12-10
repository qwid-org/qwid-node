package transactionServices

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Audit 2026-12-04 M1: pool admission must verify the sender's signature.
// The shared decoder skipped Verify for items filed under the topic keys NN
// and SS - a key the SENDER chooses - and admitToPool never verified, so a
// forged transaction under NN reached the pending spend, the pool and D0.

type m1Key struct {
	s    oqs.Signature
	pub  []byte
	addr common.Address
}

func m1NewKey(t *testing.T) m1Key {
	t.Helper()
	var k m1Key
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

// enclosed is k's public key naming identity, as a registration carries it.
func (k m1Key) enclosed(t *testing.T, identity common.Address) common.PubKey {
	t.Helper()
	var pk common.PubKey
	if err := pk.Init(k.pub, identity); err != nil {
		t.Fatal(err)
	}
	pk.Primary = true
	pk.Address = k.addr
	pk.MainAddress = identity
	return pk
}

// register stores k as the primary key of its own identity.
func (k m1Key) register(t *testing.T) {
	t.Helper()
	pk := k.enclosed(t, k.addr)
	if err := blocks.StorePubKey(pk); err != nil {
		t.Fatal(err)
	}
	if err := blocks.StorePubKeyInPatriciaTrie(pk, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
}

func (k m1Key) sign(t *testing.T, tx *transactionsDefinition.Transaction) {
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
	sig, err := common.GetSignatureFromBytes(append([]byte{0}, raw...), k.addr)
	if err != nil {
		t.Fatal(err)
	}
	tx.Signature = sig
}

// m1Fund puts the given accounts in state, each funded and - unless it is
// listed in bare - with a spare commitment, so the spare rule lets it send.
func m1Fund(t *testing.T, covered []common.Address, bare ...common.Address) {
	t.Helper()
	balances := map[common.Address]int64{}
	for _, a := range append(append([]common.Address{}, covered...), bare...) {
		balances[a] = 1_000_000_000_000
	}
	withAdmissionState(t, balances)

	for _, a := range covered {
		acc := account.GetAccount(a.ByteValue, 0)
		acc.SpareCommit = admitAddr(0xEE).ByteValue
		account.SetAccountForTest(acc)
	}
}

func m1Transfer(sender common.Address, amount, nonce int64) transactionsDefinition.Transaction {
	return transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: admitAddr(0x42), Amount: amount},
		Height:  common.GetHeight(), GasPrice: 1, GasUsage: 100_000,
	}
}

// m1Forged is a transfer from victim signed by forger's key.
func m1Forged(t *testing.T, victim, forger m1Key) transactionsDefinition.Transaction {
	t.Helper()
	tx := m1Transfer(victim.addr, 5_000_000, 9)
	forger.sign(t, &tx)
	tx.Signature, _ = common.GetSignatureFromBytes(tx.Signature.GetBytes(), victim.addr)
	return tx
}

func m1Gossip(t *testing.T, topic [2]byte, txs ...transactionsDefinition.Transaction) []byte {
	t.Helper()
	items := [][]byte{}
	for _, tx := range txs {
		items = append(items, tx.GetBytes())
	}
	m := message.TransactionsMessage{
		BaseMessage:       message.BaseMessage{Head: []byte("tx"), ChainID: common.GetChainID()},
		TransactionsBytes: map[[2]byte][][]byte{topic: items},
	}
	return m.GetBytes()
}

func m1Pooled(tx transactionsDefinition.Transaction) bool {
	return transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()) ||
		transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], tx.Hash.GetBytes())
}

func assertNotAdmitted(t *testing.T, how string, tx transactionsDefinition.Transaction) {
	t.Helper()
	if got := transactionsPool.PoolsTx.PendingSpend(tx.TxParam.Sender.ByteValue[:]); got != 0 {
		t.Errorf("%s: a forged transaction raised the victim's pending spend to %d", how, got)
	}
	if transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()) {
		t.Errorf("%s: a forged transaction entered the pool", how)
	}
	if transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], tx.Hash.GetBytes()) {
		t.Errorf("%s: a forged transaction was written to D0", how)
	}
}

func TestM1ForgedTransactionUnderNNTopicIsNotAdmittedByGossip(t *testing.T) {
	victim, forger := m1NewKey(t), m1NewKey(t)
	m1Fund(t, []common.Address{victim.addr})
	victim.register(t)
	for _, topic := range [][2]byte{tcpip.NonceTopic, tcpip.SelfNonceTopic} {
		tx := m1Forged(t, victim, forger)
		peer := [4]byte{10, 77, 1, topic[0]}
		OnMessage(peer, m1Gossip(t, topic, tx))
		assertNotAdmitted(t, "gossip under "+string(topic[:]), tx)
		if !tcpip.IsIPBanned(peer) {
			t.Errorf("a gossip frame carrying the %s topic went unpenalised", topic[:])
		}
	}
}

func TestM1ForgedTransactionUnderTTTopicIsStillRefused(t *testing.T) {
	victim, forger := m1NewKey(t), m1NewKey(t)
	m1Fund(t, []common.Address{victim.addr})
	victim.register(t)
	tx := m1Forged(t, victim, forger)
	OnMessage([4]byte{10, 77, 2, 1}, m1Gossip(t, tcpip.TransactionTopic, tx))
	assertNotAdmitted(t, "gossip under TT", tx)
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{tx}); err == nil {
		t.Error("local admission accepted a forged transaction")
	}
	assertNotAdmitted(t, "local admission", tx)
}

func TestM1ValidTransferIsAdmittedByGossip(t *testing.T) {
	k := m1NewKey(t)
	m1Fund(t, []common.Address{k.addr})
	k.register(t)
	tx := m1Transfer(k.addr, 5_000_000, 1)
	k.sign(t, &tx)
	OnMessage([4]byte{10, 77, 3, 1}, m1Gossip(t, tcpip.TransactionTopic, tx))
	if !m1Pooled(tx) {
		t.Fatal("a validly signed transfer was not admitted")
	}
	if transactionsPool.PoolsTx.PendingSpend(k.addr.GetBytes()) == 0 {
		t.Fatal("an admitted transfer left no pending spend")
	}
}

// The account-opening registration: one of the two keys the address commits
// to (stage 2B, common.IdentityAddress), carried by the transaction and signed
// by it, naming the other as its partner, sent while nothing of the identity
// is registered and it has no spare cover.
func TestM1OpeningKeyRegistrationIsAdmitted(t *testing.T) {
	k, spare := m1NewKey(t), m1NewKey(t)
	id := common.IdentityAddress(k.addr, spare.addr)
	m1Fund(t, nil, id)
	recipient, opt := transactionsDefinition.CommitmentRegistration(spare.addr, nil)
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: id, SendingTime: 1, Nonce: 1},
		TxData:  transactionsDefinition.TxData{Recipient: recipient, OptData: opt, Pubkey: k.enclosed(t, id)},
		Height:  common.GetHeight(), GasPrice: 1, GasUsage: 1_000_000,
	}
	k.sign(t, &tx)
	OnMessage([4]byte{10, 77, 4, 1}, m1Gossip(t, tcpip.TransactionTopic, tx))
	if !m1Pooled(tx) {
		t.Fatal("an opening key registration was not admitted by gossip")
	}
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{tx}); err != nil {
		t.Fatalf("an opening key registration was refused locally: %v", err)
	}
}

// A recovery reveal is signed by the NEW key, which nothing has registered
// yet: admission must verify it the way Verify does, not by the sender's
// registered key.
func TestM1RecoveryRevealIsAdmitted(t *testing.T) {
	defer account.TakeWriterForTest()()

	previousHeight := common.GetHeight()
	common.SetHeight(max(previousHeight, common.RecoveryBindDelayBlocks))
	t.Cleanup(func() { common.SetHeight(previousHeight) })
	owner, newKey := m1NewKey(t), m1NewKey(t)
	m1Fund(t, []common.Address{owner.addr})
	owner.register(t)
	secret := bytes.Repeat([]byte{1}, common.RecoverySecretLength)
	next, _ := common.RecoveryCommitment(bytes.Repeat([]byte{2}, common.RecoverySecretLength))
	c, err := common.RecoveryCommitment(secret)
	if err != nil {
		t.Fatal(err)
	}

	acc := account.GetAccount(owner.addr.ByteValue, 0)
	acc.RecoveryCommit = c.ByteValue
	account.SetAccountForTest(acc)

	tag, _ := common.RecoveryTag(secret)
	payload, _ := common.RecoveryPayload(owner.addr, newKey.addr, next, secret)
	bindKey := common.RecoveryBindKey(owner.addr, tag, payload)
	bindHeight := common.GetHeight() + 1 - common.RecoveryBindDelayBlocks
	account.AddRecoveryBind(bindKey, account.RecoveryBind{Identity: owner.addr.ByteValue, Payload: payload, Height: bindHeight})
	// As bind apply: the bind starts its commitment's epoch (KEYS-12).
	if err := account.NoteRecoveryEpoch(owner.addr.ByteValue, tag, bindHeight); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		defer account.TakeWriterForTest()()
		account.DeleteRecoveryBind(bindKey)
	})

	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: owner.addr, SendingTime: 1, Nonce: 11},
		TxData: transactionsDefinition.TxData{
			Recipient: common.RecoveryRevealAddress,
			OptData:   transactionsDefinition.BuildRecoveryRevealOptData(secret, next),
			Pubkey:    newKey.enclosed(t, owner.addr),
		},
		Height: common.GetHeight(), GasPrice: 1, GasUsage: 1_000_000,
	}
	newKey.sign(t, &tx)
	OnMessage([4]byte{10, 77, 5, 1}, m1Gossip(t, tcpip.TransactionTopic, tx))
	if !m1Pooled(tx) {
		t.Fatal("a recovery reveal was not admitted by gossip")
	}
}
