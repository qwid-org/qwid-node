package handlers

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

// A send names its recipient as a person reads an address: the text form
// (either case) or 0x and 40 hex digits build the same transaction; bare hex,
// a typo and a key id are refused with what is wrong and nothing is sent.
func TestWebsiteSendAcceptsTextAndRefusesBareHex(t *testing.T) {
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, pubaJSON(map[string]bool{wl.Account1.Address.GetHex(): true, wl.Account2.Address.GetHex(): false}, ""))
	var to [20]byte
	for i := range to {
		to[i] = 0xab
	}
	text, hx := common.AddressText(to), hex.EncodeToString(to[:])
	send := func(recipient string) (int, string) {
		rec := postAs(wl, "/api/send", `{"recipient":"`+recipient+`","amount":"1"}`, SendTransaction)
		return rec.Code, rec.Body.String()
	}
	for i, in := range []string{text, strings.ToUpper(text), "0x" + hx, " " + text + " "} {
		if code, body := send(in); code != 200 {
			t.Fatalf("%q: %d %s", in, code, body)
		}
		sent := node.sent()
		if len(sent) != i+1 || sent[i].TxData.Recipient.ByteValue != to {
			t.Fatalf("%q: sent to %x, want %x", in, sent[len(sent)-1].TxData.Recipient.ByteValue, to)
		}
	}
	typo := text[:41] + "q"
	if typo == text {
		typo = text[:41] + "p"
	}
	for in, say := range map[string]string{hx: "0x", typo: "checksum", common.KeyIDText(to): "key id", text[:30]: "qwd2"} {
		code, body := send(in)
		if code != 400 || !strings.Contains(body, say) {
			t.Errorf("%q: %d %s, want 400 saying %q", in, code, body, say)
		}
	}
	if n := len(node.sent()); n != 4 {
		t.Fatalf("%d transactions sent, want 4: a refused recipient was sent", n)
	}
}

// The wallet view shows the address as text and keeps the hex beside it.
func TestWebsiteShowsAddressText(t *testing.T) {
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	rec := getAs(wl, "/api/wallet", GetWalletInfo)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if out["address"] != wl.MainAddress.Text() || out["addressHex"] != wl.MainAddress.GetHex() {
		t.Fatalf("address %v / addressHex %v, want %s / %s", out["address"], out["addressHex"], wl.MainAddress.Text(), wl.MainAddress.GetHex())
	}
}

// Review focus 6: the recipient of a QWD purchase typed as text names the
// same 20 bytes the contract and the signed challenge get as hex.
func TestSaleRecipientBytesUnchanged(t *testing.T) {
	var to [20]byte
	for i := range to {
		to[i] = byte(0x30 + i)
	}
	hx := hex.EncodeToString(to[:])
	saved := Users
	Users = &UserRegistry{users: map[string]*UserEntry{}}
	t.Cleanup(func() { Users = saved })
	for _, in := range []string{common.AddressText(to), strings.ToUpper(common.AddressText(to)), "0x" + hx} {
		got, ok := externalRecipient(in)
		if !ok || got != hx {
			t.Errorf("externalRecipient(%q) = %q, %v; want %q", in, got, ok, hx)
		}
	}
	for _, in := range []string{hx, common.KeyIDText(to), "0x" + strings.Repeat("0", 40), common.AddressText([20]byte{})} {
		if got, ok := externalRecipient(in); ok {
			t.Errorf("externalRecipient(%q) accepted as %q", in, got)
		}
	}
}

func getAs(w *wallet.Wallet, path string, h http.HandlerFunc) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", path, nil)
	req = req.WithContext(contextWithSession(req.Context(), &Session{Username: "alice", Wallet: w}))
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}
