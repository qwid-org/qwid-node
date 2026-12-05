package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 2A: Verify, VerifyNonce and VerifyGenesis check the message of their
// role - SigningMessage(KindTx|KindNonce, hash), and the bare hash for a
// genesis transaction only. A signature made under one tag, or for one role,
// verifies under no other.

var (
	verifyTagA = [32]byte{0xA1, 0xC0}
	verifyTagB = [32]byte{0xB1, 0xC0}
)

// signOver signs tx with k's primary key over SigningMessage(kind, hash), or
// over the bare hash when kind is "".
func (k stageBKey) signOver(t *testing.T, tx *transactionsDefinition.Transaction, kind string) {
	t.Helper()
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	msg := tx.Hash.GetBytes()
	if kind != "" {
		var err error
		if msg, err = common.SigningMessage(kind, msg); err != nil {
			t.Fatal(err)
		}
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

func tagTestTransfer(k stageBKey, height int64) transactionsDefinition.Transaction {
	return transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: 1},
		TxData:  transactionsDefinition.TxData{Recipient: testAddress(0x7E), Amount: 1},
		Height:  height, GasPrice: 1, GasUsage: 1_000_000,
	}
}

func tagTestNonce(k stageBKey, height int64) transactionsDefinition.Transaction {
	tx := *nonceTxFor(1, height, 0, 0)
	tx.TxParam = transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1}
	tx.TxData.OptData = append(tx.TxData.OptData, common.BytesToLenAndBytes(nil)...)
	tx.TxData.OptData = append(tx.TxData.OptData, common.BytesToLenAndBytes(nil)...)
	return tx
}

func verifyNonceNow(tx transactionsDefinition.Transaction) bool {
	return tx.VerifyNonce(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2())
}

func verifyGenesisNow(tx transactionsDefinition.Transaction) bool {
	return tx.VerifyGenesis(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2())
}

func TestTxSignedUnderTagADoesNotVerifyUnderTagB(t *testing.T) {
	k := registeredStageBKey(t)
	common.SetChainTagForTest(t, verifyTagA)
	tx := tagTestTransfer(k, 5)
	k.signOver(t, &tx, common.KindTx)
	if !verifyNow(tx) {
		t.Fatal("a transaction does not verify under the tag it was signed with")
	}
	common.SetChainTagForTest(t, verifyTagB)
	if verifyNow(tx) {
		t.Fatal("a transaction signed under tag A verifies under tag B")
	}
	common.ClearChainTagForTest(t)
	if verifyNow(tx) {
		t.Fatal("a transaction verifies while the tag is unset")
	}
}

func TestNonceSignedUnderTagADoesNotVerifyUnderTagB(t *testing.T) {
	k := registeredStageBKey(t)
	common.SetChainTagForTest(t, verifyTagA)
	tx := tagTestNonce(k, 100)
	k.signOver(t, &tx, common.KindNonce)
	if !verifyNonceNow(tx) {
		t.Fatal("a nonce does not verify under the tag it was signed with")
	}
	common.SetChainTagForTest(t, verifyTagB)
	if verifyNonceNow(tx) {
		t.Fatal("a nonce signed under tag A verifies under tag B")
	}
	common.ClearChainTagForTest(t)
	if verifyNonceNow(tx) {
		t.Fatal("a nonce verifies while the tag is unset")
	}
}

// Kinds are not interchangeable: the role comes from the caller.
func TestTxSignatureDoesNotVerifyAsNonce(t *testing.T) {
	k := registeredStageBKey(t)
	common.SetChainTagForTest(t, verifyTagA)
	tx := tagTestNonce(k, 100)
	k.signOver(t, &tx, common.KindTx)
	if verifyNonceNow(tx) {
		t.Fatal("a nonce-shaped message signed as a transaction verifies as a nonce")
	}
}

func TestNonceSignatureDoesNotVerifyAsTx(t *testing.T) {
	k := registeredStageBKey(t)
	common.SetChainTagForTest(t, verifyTagA)
	tx := tagTestTransfer(k, 5)
	k.signOver(t, &tx, common.KindNonce)
	if verifyNow(tx) {
		t.Fatal("a transaction signed as a nonce verifies as a transaction")
	}
}

// Genesis transactions sign the bare hash (their signatures are inside the
// config digest the tag comes from); only VerifyGenesis accepts that, and it
// accepts nothing else.
func TestGenesisTransactionVerifiesLegacyOnlyThroughVerifyGenesis(t *testing.T) {
	k := registeredStageBKey(t)
	common.SetChainTagForTest(t, verifyTagA)

	legacy := tagTestTransfer(k, 0)
	k.signOver(t, &legacy, "")
	if !verifyGenesisNow(legacy) {
		t.Fatal("a legacy-signed genesis transaction fails VerifyGenesis")
	}
	if verifyNow(legacy) {
		t.Fatal("a bare-hash signature verifies through Verify")
	}
	tagged := tagTestTransfer(k, 0)
	k.signOver(t, &tagged, common.KindTx)
	if !verifyNow(tagged) {
		t.Fatal("control: the tagged transaction does not verify through Verify")
	}
	if verifyGenesisNow(tagged) {
		t.Fatal("a tagged signature verifies through VerifyGenesis")
	}

	legacyNonce := tagTestNonce(k, 0)
	k.signOver(t, &legacyNonce, "")
	if verifyNonceNow(legacyNonce) {
		t.Fatal("a bare-hash signature verifies through VerifyNonce")
	}
	taggedNonce := tagTestNonce(k, 0)
	k.signOver(t, &taggedNonce, common.KindNonce)
	if !verifyNonceNow(taggedNonce) {
		t.Fatal("control: the tagged nonce does not verify through VerifyNonce")
	}
}
