package handlers

import (
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// A send names its recipient as a person reads an address: the text form
// (either case) or 0x and 40 hex digits build the same transaction; bare hex,
// a typo and a key id are refused with what is wrong and nothing is sent.
func TestWebUISendAcceptsTextAndRefusesBareHex(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	node := startKeyNodeStub(t, pubaWith(wl.Account1.Address.GetBytes(), wl.Account2.Address.GetBytes(), nil))
	var to [20]byte
	for i := range to {
		to[i] = 0xab
	}
	text, hx := common.AddressText(to), hex.EncodeToString(to[:])
	send := func(recipient string) (int, string) {
		rec := httptest.NewRecorder()
		b, _ := json.Marshal(map[string]string{"recipient": recipient, "amount": "0.1"})
		SendTransaction(rec, httptest.NewRequest("POST", "/api/send", strings.NewReader(string(b))))
		return rec.Code, rec.Body.String()
	}
	for i, in := range []string{text, strings.ToUpper(text), "0x" + hx, " " + text + " "} {
		if code, body := send(in); code != 200 {
			t.Fatalf("%q: %d %s", in, code, body)
		}
		sent := node.sent()
		if len(sent) != i+1 || sent[i].TxData.Recipient.ByteValue != to {
			t.Fatalf("%q: %d sent, last to %x, want %x", in, len(sent), sent[len(sent)-1].TxData.Recipient.ByteValue, to)
		}
	}
	typo := []byte(text)
	if typo[20] == 'q' {
		typo[20] = 'p'
	} else {
		typo[20] = 'q'
	}
	for in, say := range map[string]string{hx: "0x", string(typo): "checksum", common.KeyIDText(to): "key id", text[:30]: "qwd2"} {
		code, body := send(in)
		if code != 400 || !strings.Contains(body, say) {
			t.Errorf("%q: %d %s, want 400 saying %q", in, code, body, say)
		}
	}
	if n := len(node.sent()); n != 4 {
		t.Fatalf("%d transactions sent, want 4: a refused recipient was sent", n)
	}
}

// What the page shows is the text form; the hex stays beside it.
func TestWebUIShowsAddressText(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)

	rec := call(GetWalletInfo, "GET", "/api/wallet", "")
	var info map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil || rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if info["address"] != wl.MainAddress.Text() || info["addressHex"] != wl.MainAddress.GetHex() {
		t.Fatalf("wallet info address %v / %v", info["address"], info["addressHex"])
	}

	// Key info: key ids are qwdkey2…, never an address form.
	k1 := hex.EncodeToString(wl.Account1.Address.GetBytes())
	nodeAnswers(t, func(op string, _ []byte) []byte {
		switch op {
		case "PUBA":
			return []byte(`{"hasPrimary":true,"hasSecondary":false,"addresses":[{"address":"` + k1 + `","primary":true}]}`)
		case "PEND":
			a, b := strings.Repeat("ab", 20), strings.Repeat("cd", 20)
			return []byte(`[{"hash":"` + strings.Repeat("11", 32) + `","sender":"` + a + `","recipient":"` + b + `","amount":1.5,"height":7,"pool":"main"}]`)
		}
		return nil
	})
	rec = call(GetPubKeyInfo, "GET", "/api/pubkey-info", "")
	var keys struct {
		Addresses []struct{ Address, AddressHex string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &keys); err != nil || rec.Code != 200 || len(keys.Addresses) != 1 {
		t.Fatalf("key info: %d %s", rec.Code, rec.Body.String())
	}
	if keys.Addresses[0].Address != common.KeyIDText(wl.Account1.Address.ByteValue) || keys.Addresses[0].AddressHex != k1 {
		t.Fatalf("key id shown as %q / %q", keys.Addresses[0].Address, keys.Addresses[0].AddressHex)
	}

	rec = call(GetPendingTransactions, "GET", "/api/pending", "")
	if rec.Code != 200 {
		t.Fatalf("pending: %d %s", rec.Code, rec.Body.String())
	}
	var ab, cd [20]byte
	for i := range ab {
		ab[i], cd[i] = 0xab, 0xcd
	}
	for _, want := range []string{`"sender":"` + common.AddressText(ab) + `"`, `"senderHex":"` + strings.Repeat("ab", 20) + `"`,
		`"recipient":"` + common.AddressText(cd) + `"`, `"recipientHex":"` + strings.Repeat("cd", 20) + `"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("pending list lacks %s: %s", want, rec.Body.String())
		}
	}
}
