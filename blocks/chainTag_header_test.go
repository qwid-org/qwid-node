package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

// Stage 2A: a block header signs SigningMessage(KindHeader, H(header bytes)).
// The genesis header is no exception - the config digest blanks the
// top-level signature, the header's, so it can sign over the tag.

var (
	headerTagA = [32]byte{0xA1, 0x0A}
	headerTagB = [32]byte{0xB1, 0x0B}
)

func verifyHeaderNow(bh BaseHeader) bool {
	return bh.Verify(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2())
}

func TestHeaderSignedUnderTagADoesNotVerifyUnderTagB(t *testing.T) {
	k, parent := headerTestSetup(t)
	common.SetChainTagForTest(t, headerTagA)
	bl := signedTestBlock(t, k, 10, parent, common.Hash{})
	if !verifyHeaderNow(bl.BaseBlock.BaseHeader) {
		t.Fatal("a header does not verify under the tag it was signed with")
	}
	common.SetChainTagForTest(t, headerTagB)
	if verifyHeaderNow(bl.BaseBlock.BaseHeader) {
		t.Fatal("a header signed under tag A verifies under tag B")
	}
	common.ClearChainTagForTest(t)
	if verifyHeaderNow(bl.BaseBlock.BaseHeader) {
		t.Fatal("a header verifies while the tag is unset")
	}
}

// A header signed over the bare hash of its bytes - what every header signed
// before stage 2A - does not verify.
func TestHeaderOverTheBareHashDoesNotVerify(t *testing.T) {
	k, parent := headerTestSetup(t)
	bl := signedTestBlock(t, k, 10, parent, common.Hash{})
	digest, err := common.CalcHashToByte(bl.BaseBlock.BaseHeader.GetBytesWithoutSignature())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := k.s.Sign(digest)
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.BaseHeader.Signature, _ = common.GetSignatureFromBytes(append([]byte{0}, raw...), k.addr)
	if verifyHeaderNow(bl.BaseBlock.BaseHeader) {
		t.Fatal("a header signed over the bare hash verifies")
	}
}

// The genesis header (height 0) signs the tagged message like every other.
func TestGenesisHeaderSignsTaggedMessage(t *testing.T) {
	k, _ := headerTestSetup(t)
	common.SetChainTagForTest(t, headerTagA)
	bh := BaseHeader{Height: 0, Difficulty: 1, DelegatedAccount: common.GetDelegatedAccountAddress(1), OperatorAccount: k.addr}
	bh.SignatureMessage = bh.GetBytesWithoutSignature()
	msg, err := bh.HeaderSigningMessage()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := k.s.Sign(msg)
	if err != nil {
		t.Fatal(err)
	}
	bh.Signature, _ = common.GetSignatureFromBytes(append([]byte{0}, raw...), k.addr)
	if !verifyHeaderNow(bh) {
		t.Fatal("a genesis header signed over the tagged message does not verify")
	}
	common.SetChainTagForTest(t, headerTagB)
	if verifyHeaderNow(bh) {
		t.Fatal("a genesis header signed under tag A verifies under tag B")
	}
}

// BaseHeader.Sign (the producer's signer) signs the tagged message, and
// refuses while the tag is unset.
func TestBaseHeaderSignSignsTaggedMessage(t *testing.T) {
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("header-tag-test")
	w.Iv = wallet.GenerateNewIv()
	acc, err := wallet.GenerateNewAccount(w, w.SigName)
	if err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	w.MainAddress = acc.Address
	w.Account1 = acc
	saved := wallet.GetActiveWallet()
	wallet.SetActiveWallet(&w)
	t.Cleanup(func() { wallet.SetActiveWallet(saved) })

	common.SetChainTagForTest(t, headerTagA)
	bh := BaseHeader{Height: 3, Difficulty: 1, DelegatedAccount: common.GetDelegatedAccountAddress(1), OperatorAccount: w.MainAddress}
	sig, _, err := bh.Sign(true)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := bh.HeaderSigningMessage()
	if err != nil {
		t.Fatal(err)
	}
	if !wallet.Verify(msg, sig.GetBytes(), acc.PublicKey.GetBytes(), common.SigName(), common.SigName2(), false, false) {
		t.Fatal("BaseHeader.Sign does not sign the tagged header message")
	}
	common.ClearChainTagForTest(t)
	if _, _, err := bh.Sign(true); err == nil {
		t.Fatal("BaseHeader.Sign signed while the tag is unset")
	}
}
