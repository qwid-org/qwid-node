package handlers

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// encrReplyOf is the node's ENCR answer naming primary and spare.
func encrReplyOf(t *testing.T, primary, spare string, primaryPaused, sparePaused bool) []byte {
	t.Helper()
	var out []byte
	for _, s := range []struct {
		name   string
		paused bool
	}{{primary, primaryPaused}, {spare, sparePaused}} {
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
// liboqs fails the known answer of does not stop the web UI. Neither scheme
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

	// A wallet that could sign, to show the refusal reaches wallet.Sign too.
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("kat-test-password")
	acc, err := wallet.GenerateNewAccount(w, common.SigName())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account1 = acc

	reply := encrReplyOf(t, "Falcon-padded-1024", failing, false, true)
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
	t.Cleanup(func() { stop <- struct{}{} })

	want := "this liboqs does not implement " + failing + " as the pinned release does - install liboqs 0.13.0 and restart"
	if _, _, err := SetCurrentEncryptions(); err == nil || err.Error() != want {
		t.Fatalf("SetCurrentEncryptions: %v", err)
	}
	if common.SigName() != p || common.SigName2() != s {
		t.Fatalf("a scheme was installed: %s / %s", common.SigName(), common.SigName2())
	}

	rec := httptest.NewRecorder()
	if chainTagReady(rec) {
		t.Fatal("a signing handler went on after the known-answer failure")
	}
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), want) {
		t.Fatalf("refusal %d %s", rec.Code, rec.Body.String())
	}
	tx := transactionsDefinition.Transaction{}
	if err := tx.SignTx(&w, true); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("wallet signing after the failure: %v", err)
	}

	// The read-only view (it refreshes the schemes and ignores the result)
	// still answers, with the schemes in force unchanged.
	verified := oqs.KnownAnswerVerificationsForTest()
	rec = httptest.NewRecorder()
	GetEncryptionStatus(rec, httptest.NewRequest("GET", "/api/encryption-status", nil))
	var status map[string]interface{}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &status) != nil || status["primaryName"] != p {
		t.Fatalf("read-only view: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	if chainTagReady(rec) {
		t.Fatal("a later signing request went on")
	}
	if got := oqs.KnownAnswerVerificationsForTest() - verified; got != 0 {
		t.Fatalf("the later requests verified %d vectors again", got)
	}
}

// Fix round 2 (minor 1): loading a wallet in the refusing state answers the
// operator text, not "Error retrieving encryption".
func TestLoadWalletAnswersKnownAnswerRefusal(t *testing.T) {
	oqs.ResetKnownAnswersForTest()
	t.Cleanup(oqs.ResetKnownAnswersForTest)
	t.Cleanup(oqs.FailKnownAnswerForTest("ML-DSA-44"))
	reply := encrReplyOf(t, "Falcon-padded-1024", "ML-DSA-44", false, true)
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
	t.Cleanup(func() { stop <- struct{}{} })
	saved := testCurrentWallet()
	testInstallWallet(nil)
	t.Cleanup(func() { testInstallWallet(saved) })
	want := "this liboqs does not implement ML-DSA-44 as the pinned release does - install liboqs 0.13.0 and restart"
	rec := httptest.NewRecorder()
	LoadWallet(rec, httptest.NewRequest("POST", "/api/wallet/load", strings.NewReader(`{"walletNumber":9,"password":"longenough1"}`)))
	if !strings.Contains(rec.Body.String(), want) {
		t.Fatalf("wallet load in the refusing state: %d %s", rec.Code, rec.Body.String())
	}
}
