package transactionServices

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 2B, KEYS-09: a vouched registration whose proof of possession is
// missing or wrong is invalid in every state - an intrinsic failure, charged
// to the relaying peer like a bad signature. A good proof is not.
func TestBadProofIsIntrinsic(t *testing.T) {
	settledHeight(t)
	sender, x := m1NewKey(t), m1NewKey(t)
	m1Fund(t, []common.Address{sender.addr})
	sender.register(t)

	proofBy := func(k m1Key, identity common.Address) []byte {
		msg, err := common.KeyPossessionMessage(identity, x.addr)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := k.s.Sign(msg)
		if err != nil {
			t.Fatal(err)
		}
		return append([]byte{0}, raw...)
	}
	vouched := func(proof []byte, nonce int64) transactionsDefinition.Transaction {
		pk := x.enclosed(t, sender.addr)
		tx := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender.addr, SendingTime: 1, Nonce: nonce},
			TxData:  transactionsDefinition.TxData{Pubkey: pk},
			Height:  common.GetHeight(), GasPrice: 1,
		}
		tx.TxData.Recipient, tx.TxData.OptData = transactionsDefinition.VouchedRegistration(pk, proof)
		tx.GasUsage = tx.MinGasUsage()
		sender.sign(t, &tx)
		return tx
	}

	good := vouched(proofBy(x, sender.addr), 1)
	if !good.Verify(common.SigName(), common.SigName2(), false, false) {
		t.Fatal("the honest vouched registration does not verify")
	}
	if intrinsicVerifyFailure(good) {
		t.Fatal("a good proof of possession is judged an intrinsic failure")
	}
	for name, proof := range map[string][]byte{
		"no proof":            nil,
		"another key's proof": proofBy(m1NewKey(t), sender.addr),
		"another identity's":  proofBy(x, admitAddr(0x51)),
	} {
		if !intrinsicVerifyFailure(vouched(proof, 2)) {
			t.Errorf("a vouched registration with %s is not an intrinsic failure", name)
		}
	}
	tx := vouched(proofBy(x, admitAddr(0x51)), 3)
	wasSyncing := common.IsSyncing.Swap(true)
	defer common.IsSyncing.Store(wasSyncing)
	if intrinsicVerifyFailure(tx) || intrinsicBodyFailure(tx) {
		t.Fatal("scheme-dependent refusal attributed during sync")
	}
	common.IsSyncing.Store(false)
	common.ClearVerifiedAhead()
	t.Cleanup(common.ClearVerifiedAhead)
	h := common.GetHeight()
	now := common.VerifiedAheadNow()
	common.SetVerifiedAhead(now, h+2, now.Add(time.Minute))
	if intrinsicVerifyFailure(tx) || intrinsicBodyFailure(tx) {
		t.Fatal("scheme-dependent refusal attributed during sync")
	}

}

// Without the ChainTag no proof of possession can be judged: the message it
// signs cannot be formed. That is this node's state, not the source's fault,
// so the relaying peer is not charged - as on the signature path.
func TestProofWithoutTagIsNotIntrinsic(t *testing.T) {
	settledHeight(t)
	sender, x := m1NewKey(t), m1NewKey(t)
	m1Fund(t, []common.Address{sender.addr})
	sender.register(t)
	pk := x.enclosed(t, sender.addr)
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender.addr, SendingTime: 1, Nonce: 3},
		TxData:  transactionsDefinition.TxData{Pubkey: pk},
		Height:  common.GetHeight(), GasPrice: 1,
	}
	tx.TxData.Recipient, tx.TxData.OptData = transactionsDefinition.VouchedRegistration(pk, []byte{0, 1, 2, 3})
	tx.GasUsage = tx.MinGasUsage()
	sender.sign(t, &tx)
	common.ClearChainTagForTest(t)
	if intrinsicVerifyFailure(tx) {
		t.Fatal("a proof of possession was charged as an intrinsic failure while the ChainTag is unset")
	}
}
