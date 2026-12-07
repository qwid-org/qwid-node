package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/statistics"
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
// liboqs fails the known answer of does not stop the website - one user's request
// must not stop it for everyone. Neither scheme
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

	reply := encrReplyOf(t, "Falcon-padded-1024", failing, true)
	stat, err := common.Marshal(&statistics.Stats{Height: 7}, common.StatDBPrefix)
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case msg := <-clientrpc.InRPC:
				line, _, _ := common.BytesWithLenToBytes(msg)
				if len(line) >= 4 && string(line[:4]) == "STAT" {
					clientrpc.OutRPC <- stat
				} else {
					clientrpc.OutRPC <- reply
				}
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

	// A later refresh (handlers call it and ignore the result) is refused
	// from the memo; the read-only view still answers.
	verified := oqs.KnownAnswerVerificationsForTest()
	if _, _, err := SetCurrentEncryptions(); err == nil {
		t.Fatal("a later refresh installed the schemes")
	}
	statistics.InitStatsManager()
	rec = httptest.NewRecorder()
	GetStats(rec, httptest.NewRequest("GET", "/api/stats", nil))
	var stats map[string]interface{}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &stats) != nil || stats["height"] != float64(7) {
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

// Fix round 2 (I3): in the refusing state a user cannot log in or register -
// both load or create a wallet under the schemes - and gets the operator
// text; nothing is loaded or written.
func TestLoginAndRegisterRefusedAfterKnownAnswerFailure(t *testing.T) {
	oqs.ResetKnownAnswersForTest()
	t.Cleanup(oqs.ResetKnownAnswersForTest)
	t.Cleanup(oqs.FailKnownAnswerForTest("ML-DSA-44"))
	if err := oqs.EnsureSchemesInForce("ML-DSA-44"); err == nil {
		t.Fatal("setup: the failing vector passed")
	}
	want := "this liboqs does not implement ML-DSA-44 as the pinned release does - install liboqs 0.13.0 and restart"
	for name, h := range map[string]func(http.ResponseWriter, *http.Request){"login": Login, "register": Register} {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest("POST", "/api/"+name, strings.NewReader(`{"username":"a@b.c","password":"longenough1"}`)))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("%s in the refusing state: %d %s", name, rec.Code, rec.Body.String())
		}
	}
}
