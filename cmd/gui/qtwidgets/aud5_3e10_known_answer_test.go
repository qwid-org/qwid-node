package qtwidgets

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// encrReplyOf is the node's ENCR answer naming primary and spare.
func encrReplyOf(t *testing.T, primary, spare string, sparePaused bool) []byte {
	t.Helper()
	var out []byte
	for _, s := range []struct {
		name   string
		paused bool
	}{{primary, false}, {spare, sparePaused}} {
		c, err := oqs.GenerateEncConfig(s.name)
		if err != nil {
			t.Skipf("liboqs has no %s: %v", s.name, err)
		}
		b, err := oqs.GenerateBytesFromParams(s.name, c.PubKeyLength, c.PrivateKeyLength, c.SignatureLength, s.paused)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, common.BytesToLenAndBytes(b)...)
	}
	return append(out, common.ChainParamsBytes()...)
}

// Stage 3E section 6, fix round 1 (IMPORTANT 1): a node naming a scheme this
// liboqs fails the known answer of does not stop the Qt wallet (nor
// sendingTransaction, which shares its refresh). Neither scheme
// is installed, every signing path refuses with the operator's step until a
// restart, the read-only views keep answering, and a later request is
// refused from the memo, not verified again.
func TestKnownAnswerFailureRefusesSigningKeepsViews(t *testing.T) {
	const failing = "ML-DSA-44"
	if common.SigName() == "Falcon-padded-1024" || common.SigName2() == failing {
		t.Skip("the test network already runs the schemes of this test")
	}
	p, pl, ppriv, psig, pp := common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), common.IsPaused()
	s, sl, spriv, ssig, sp := common.SigName2(), common.PubKeyLength2(), common.PrivateKeyLength2(), common.SignatureLength2(), common.IsPaused2()
	t.Cleanup(func() {
		common.SetEncryption(p, pl, ppriv, psig, pp, true)
		common.SetEncryption(s, sl, spriv, ssig, sp, false)
	})
	t.Cleanup(oqs.FailKnownAnswerForTest(failing))
	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57, 0x0A})

	// A wallet that could sign, to show the refusal reaches wallet.Sign too.
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("kat-test-password")
	acc, err := wallet.GenerateNewAccount(w, common.SigName())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account1 = acc

	reply := encrReplyOf(t, "Falcon-padded-1024", failing, true)
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-clientrpc.InRPC:
				clientrpc.OutRPC <- reply
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { close(stop) })

	want := "this liboqs does not implement " + failing + " as the pinned release does - install liboqs 0.13.0 and restart"
	if _, _, err := SetCurrentEncryptions(); err == nil || err.Error() != want {
		t.Fatalf("SetCurrentEncryptions: %v", err)
	}
	if common.SigName() != p || common.SigName2() != s {
		t.Fatalf("a scheme was installed: %s / %s", common.SigName(), common.SigName2())
	}

	tx := transactionsDefinition.Transaction{}
	saved := MainWallet
	MainWallet = &w
	t.Cleanup(func() { MainWallet = saved })
	if err := signTxForNode(&tx, true); err == nil || err.Error() != want {
		t.Fatalf("Qt signing after the failure: %v", err)
	}
	if err := tx.SignTx(&w, true); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("wallet signing after the failure: %v", err)
	}

	// A later refresh (sendingTransaction calls it every cycle and logs the
	// result) is refused from the memo, nothing installed, nothing verified.
	verified := oqs.KnownAnswerVerificationsForTest()
	if _, _, err := SetCurrentEncryptions(); err == nil || err.Error() != want {
		t.Fatalf("a later refresh: %v", err)
	}
	if common.SigName() != p || common.SigName2() != s {
		t.Fatal("a later refresh installed a scheme")
	}
	if err := signTxForNode(&tx, true); err == nil {
		t.Fatal("a later signing went on")
	}
	if got := oqs.KnownAnswerVerificationsForTest() - verified; got != 0 {
		t.Fatalf("the later requests verified %d vectors again", got)
	}
}

// Fix round 2 (minor 1): the Qt wallet load shows the operator step after a
// known-answer failure, not "error with retrieving current encryption".
func TestQtLoadShowsKnownAnswerRefusal(t *testing.T) {
	oqs.ResetKnownAnswersForTest()
	t.Cleanup(oqs.ResetKnownAnswersForTest)
	if encryptionErrorText(nil) != "error with retrieving current encryption" {
		t.Fatal("the generic text changed")
	}
	t.Cleanup(oqs.FailKnownAnswerForTest("ML-DSA-44"))
	if err := oqs.EnsureSchemesInForce("ML-DSA-44"); err == nil {
		t.Fatal("setup: the failing vector passed")
	}
	if got := encryptionErrorText(nil); !strings.Contains(got, "install liboqs 0.13.0 and restart") {
		t.Fatalf("Qt load text %q", got)
	}
}
