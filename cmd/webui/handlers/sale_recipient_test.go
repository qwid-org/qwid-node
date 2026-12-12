package handlers

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/salerecipient"
)

func TestLocalRecipientApproval(t *testing.T) {
	gateTestWallet(t)
	wl := currentWallet()
	wl.MainAddress = common.IdentityAddress(wl.Account1.Address, wl.Account2.Address)
	tag := [32]byte{1}
	common.SetChainTagForTest(t, tag)
	origin := "http://127.0.0.1:8080"
	c := salerecipient.Challenge{Recipient: wl.MainAddress.GetHex(), Buyer: strings.Repeat("12", 20), Contract: strings.Repeat("34", 20), ChainID: 11155111, ChainTag: hex.EncodeToString(tag[:]), Nonce: strings.Repeat("56", 32), Expires: time.Now().Add(time.Minute).Unix()}
	send := func(from string, status int) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", origin+"/api/sale/sign-recipient", bytes.NewReader(body))
		r.Header.Set("Origin", from)
		w := httptest.NewRecorder()
		SignSaleRecipient(w, r)
		if w.Code != status {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		return w
	}
	send("https://wallet.qwid.org", 403)
	w := send(origin, 200)
	var proof salerecipient.Proof
	if err := json.Unmarshal(w.Body.Bytes(), &proof); err != nil || !c.VerifySignatures(proof) {
		t.Fatalf("invalid proof: %v", err)
	}
	c.Recipient = c.Buyer
	send(origin, 400)
	c.ChainTag = c.Nonce
	send(origin, 409)
	c.Expires = 0
	send(origin, 400)
}

func TestOneTimeSaleSignatureLeavesWalletAvailable(t *testing.T) {
	endSession()
	saved := testCurrentWallet()
	testInstallWallet(nil)
	t.Cleanup(func() { endSession(); testInstallWallet(saved) })
	t.Setenv("HOME", t.TempDir())
	wl := identityTestWallet(t)
	defer wl.Wipe()
	if err := wl.StoreNewJSON(); err != nil {
		t.Fatal(err)
	}
	node := startKeyNodeStub(t, "")
	reply := encrReplyOf(t, common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2())
	node.mu.Lock()
	node.encr = reply
	node.mu.Unlock()
	tag, err := common.ChainTag()
	if err != nil {
		t.Fatal(err)
	}
	c := salerecipient.Challenge{Recipient: wl.MainAddress.GetHex(), Buyer: strings.Repeat("12", 20), Contract: strings.Repeat("34", 20), ChainID: 11155111, ChainTag: hex.EncodeToString(tag[:]), Nonce: strings.Repeat("56", 32), Expires: time.Now().Add(time.Minute).Unix()}
	origin := "http://127.0.0.1:8080"
	for _, recipient := range []string{c.Recipient, c.Buyer} {
		c.Recipient = recipient
		body, err := json.Marshal(map[string]any{"password": "register-key-test-password", "walletNumber": 0, "challenge": c})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", origin+"/api/sale/sign-recipient-once", bytes.NewReader(body))
		r.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		SignSaleRecipientOnce(rec, r)
		if recipient == wl.MainAddress.GetHex() {
			var proof salerecipient.Proof
			if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &proof) != nil || !c.VerifySignatures(proof) {
				t.Fatalf("invalid signature response: %d %s", rec.Code, rec.Body.String())
			}
		} else if rec.Code != 400 {
			t.Fatalf("wrong recipient: %d %s", rec.Code, rec.Body.String())
		}
		if sessionActive() || currentWallet() != nil || len(rec.Result().Cookies()) != 0 {
			t.Fatal("one-time signing retained a session or published a wallet")
		}
	}
	rec := httptest.NewRecorder()
	LoadWallet(rec, httptest.NewRequest("POST", "/api/wallet/load", strings.NewReader(`{"walletNumber":0,"password":"register-key-test-password"}`)))
	if rec.Code != 200 || !sessionActive() {
		t.Fatalf("GUI login after signing: %d %s", rec.Code, rec.Body.String())
	}
	currentWallet().Wipe()

}
