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
