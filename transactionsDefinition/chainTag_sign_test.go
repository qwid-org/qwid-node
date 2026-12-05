package transactionsDefinition

import (
	"bytes"
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

// Stage 2A network binding: every chain signature signs
// SigningMessage(kind, hash), so a signature made for one network, or for one
// role, verifies nowhere else. Verification against the key registry is
// covered in blocks/chainTag_verify_test.go; here, what the signers sign.

var (
	tagA = [32]byte{0xA1, 0xA2}
	tagB = [32]byte{0xB1, 0xB2}
)

// signingWallet is a wallet with both key pairs and live signers, no file.
func signingWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("chain-tag-test")
	w.Iv = wallet.GenerateNewIv()
	acc, err := wallet.GenerateNewAccount(w, w.SigName)
	if err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	w.MainAddress = acc.Address
	acc.PublicKey.MainAddress = w.MainAddress
	w.Account1 = acc
	acc2, err := wallet.GenerateNewAccount(w, w.SigName2)
	if err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	acc2.PublicKey.MainAddress = w.MainAddress
	w.Account2 = acc2
	return &w
}

func plainTx(w *wallet.Wallet) Transaction {
	return Transaction{
		TxParam: TxParam{ChainID: common.GetChainID(), Sender: w.MainAddress, SendingTime: 1, Nonce: 1},
		TxData:  TxData{Recipient: common.GetDelegatedAccountAddress(600), Amount: 5},
		Height:  7, GasPrice: 1, GasUsage: 21000,
	}
}

// verifiesOver reports whether tx's signature verifies, against w's primary
// key, over msg.
func verifiesOver(w *wallet.Wallet, tx Transaction, msg []byte) bool {
	return wallet.Verify(msg, tx.Signature.GetBytes(), w.Account1.PublicKey.GetBytes(), common.SigName(), common.SigName2(), false, false)
}

func taggedMessage(t *testing.T, kind string, hash []byte) []byte {
	t.Helper()
	m, err := common.SigningMessage(kind, hash)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSignTxSignsTheTaggedTxMessage(t *testing.T) {
	w := signingWallet(t)
	common.SetChainTagForTest(t, tagA)
	tx := plainTx(w)
	if err := tx.SignTx(w, true); err != nil {
		t.Fatal(err)
	}
	h := tx.Hash.GetBytes()
	if !verifiesOver(w, tx, taggedMessage(t, common.KindTx, h)) {
		t.Fatal("SignTx does not sign SigningMessage(KindTx, hash)")
	}
	if verifiesOver(w, tx, h) {
		t.Fatal("SignTx signed the bare hash")
	}
	if verifiesOver(w, tx, taggedMessage(t, common.KindNonce, h)) {
		t.Fatal("a transaction signature verifies as a nonce message")
	}
	common.SetChainTagForTest(t, tagB)
	if verifiesOver(w, tx, taggedMessage(t, common.KindTx, h)) {
		t.Fatal("a transaction signed under tag A verifies under tag B")
	}
}

func TestSignNonceSignsTheTaggedNonceMessage(t *testing.T) {
	w := signingWallet(t)
	common.SetChainTagForTest(t, tagA)
	tx := canonicalNonce()
	tx.TxParam.Sender = w.MainAddress
	if err := tx.SignNonce(w, true); err != nil {
		t.Fatal(err)
	}
	h := tx.Hash.GetBytes()
	if !verifiesOver(w, tx, taggedMessage(t, common.KindNonce, h)) {
		t.Fatal("SignNonce does not sign SigningMessage(KindNonce, hash)")
	}
	if verifiesOver(w, tx, h) || verifiesOver(w, tx, taggedMessage(t, common.KindTx, h)) {
		t.Fatal("a nonce signature verifies over the bare hash or as a transaction")
	}
}

func TestSignGenesisLegacySignsTheBareHash(t *testing.T) {
	w := signingWallet(t)
	common.SetChainTagForTest(t, tagA)
	tx := plainTx(w)
	tx.Height = 0
	if err := tx.SignGenesisLegacy(w, true); err != nil {
		t.Fatal(err)
	}
	if !verifiesOver(w, tx, tx.Hash.GetBytes()) {
		t.Fatal("SignGenesisLegacy does not sign the bare hash")
	}
}

// With no tag set, signing for some network is refused, never done for a
// zero tag or over the bare hash.
func TestSignRefusedWhileTheTagIsUnset(t *testing.T) {
	w := signingWallet(t)
	common.ClearChainTagForTest(t)
	tx := plainTx(w)
	if err := tx.SignTx(w, true); !errors.Is(err, common.ErrChainTagUnset) {
		t.Fatalf("SignTx without a tag: err = %v, want ErrChainTagUnset", err)
	}
	n := canonicalNonce()
	if err := n.SignNonce(w, true); !errors.Is(err, common.ErrChainTagUnset) {
		t.Fatalf("SignNonce without a tag: err = %v, want ErrChainTagUnset", err)
	}
}

// The tag changes what is signed, never what is hashed: tx.Hash, the DB keys
// and the wire bytes other than the signature are the same on every network.
func TestTxHashUnchangedByTag(t *testing.T) {
	w := signingWallet(t)
	a := plainTx(w)
	b := plainTx(w)
	common.SetChainTagForTest(t, tagA)
	if err := a.SignTx(w, true); err != nil {
		t.Fatal(err)
	}
	common.SetChainTagForTest(t, tagB)
	if err := b.SignTx(w, true); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Hash.GetBytes(), b.Hash.GetBytes()) {
		t.Fatal("the transaction hash depends on the tag")
	}
	if bytes.Equal(a.Signature.GetBytes(), b.Signature.GetBytes()) {
		t.Fatal("the signatures under two tags are equal")
	}
	a.Signature, b.Signature = common.Signature{}, common.Signature{}
	if !bytes.Equal(a.GetBytes(), b.GetBytes()) {
		t.Fatal("the transaction bytes, signature aside, depend on the tag")
	}
}

// The second signature keeps its domain and gains the tag:
// H( LB(domain) || ChainTag || hash of the nonce with the field empty ).
func TestSecondSignatureBoundToTag(t *testing.T) {
	tx := canonicalNonce()
	tx.TxData.OptData = append(tx.TxData.OptData, common.BytesToLenAndBytes(nil)...)
	common.SetChainTagForTest(t, tagA)
	ma, err := NonceSecondSignatureMessage(tx)
	if err != nil {
		t.Fatal(err)
	}
	c := tx
	if err := c.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	pre := append(common.BytesToLenAndBytes([]byte(nonceSecondSignatureDomain)), tagA[:]...)
	want, err := common.CalcHashToByte(append(pre, c.Hash.GetBytes()...))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ma, want) {
		t.Fatal("the second-signature message is not H(LB(domain) || ChainTag || hash)")
	}
	common.SetChainTagForTest(t, tagB)
	mb, err := NonceSecondSignatureMessage(tx)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(ma, mb) {
		t.Fatal("the second-signature message does not depend on the tag")
	}
	common.ClearChainTagForTest(t)
	if _, err := NonceSecondSignatureMessage(tx); !errors.Is(err, common.ErrChainTagUnset) {
		t.Fatalf("second-signature message without a tag: err = %v, want ErrChainTagUnset", err)
	}
}
