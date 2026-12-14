package handlers

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/keyactions"
)

// COORD-04 (fix plan 07): the web UI signs at the gas price the user set
// (empty: keyactions.DefaultGasPrice), a quote signs and sends nothing, the
// key actions take the price from their body, and a resend is offered only
// after a definite refusal.
func TestWebUISendAtUserGasPrice(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	node := startKeyNodeStub(t, pubaWith(wl.Account1.Address.GetBytes(), wl.Account2.Address.GetBytes(), nil))
	to := `"recipient":"0x` + strings.Repeat("ab", 20) + `","amount":"0.1"`
	send := func(extra string) (int, map[string]interface{}) {
		rec := httptest.NewRecorder()
		SendTransaction(rec, httptest.NewRequest("POST", "/api/send", strings.NewReader(`{`+to+extra+`}`)))
		var out map[string]interface{}
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	if code, out := send(`,"gasPrice":"500"`); code != 200 {
		t.Fatalf("send at 500: %d %v", code, out)
	}
	if code, out := send(``); code != 200 {
		t.Fatalf("send at the default: %d %v", code, out)
	}
	sent := node.sent()
	if len(sent) != 2 || sent[0].GasPrice != 500 || sent[1].GasPrice != keyactions.DefaultGasPrice {
		t.Fatalf("signed %d transactions, want 500 then %d: %+v", len(sent), keyactions.DefaultGasPrice, sent)
	}
	for _, bad := range []string{"0", "100001", "1e3"} {
		if code, out := send(`,"gasPrice":"` + bad + `"`); code != 400 || !strings.Contains(out["error"].(string), "Gas price") {
			t.Fatalf("gas price %s: %d %v, want 400", bad, code, out)
		}
	}
	code, q := send(`,"gasPrice":"500","quote":true`)
	gas, _ := q["gasUsage"].(float64)
	if code != 200 || q["quote"] != true || q["gasPrice"].(float64) != 500 || gas <= 0 || q["feeBaseUnits"].(float64) != 500*gas {
		t.Fatalf("quote: %d %v", code, q)
	}
	if n := len(node.sent()); n != 2 {
		t.Fatalf("a refused request or a quote was sent: %d transactions", n)
	}

	node.mu.Lock()
	node.tranReply = []byte("Timeout")
	node.mu.Unlock()
	if code, out := send(``); code != 502 || out["resend"] != false || !strings.Contains(out["error"].(string), "Pending") {
		t.Fatalf("after Timeout: %d %v, want no resend and a pointer to Pending", code, out)
	}
	node.mu.Lock()
	node.tranReply = []byte("transaction rejected: sender has insufficient funds")
	node.mu.Unlock()
	if code, out := send(``); code != 502 || out["resend"] != true {
		t.Fatalf("after a refusal: %d %v, want a resend offer", code, out)
	}
}

// "Register key" takes the gas price of its body.
func TestWebUIKeyActionAtBodyGasPrice(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	node := startKeyNodeStub(t, pubaWith(nil, nil, nil))
	rec := httptest.NewRecorder()
	RegisterKey(rec, httptest.NewRequest("POST", "/api/register-key", strings.NewReader(`{"gasPrice":"700","quote":true}`)))
	var q map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &q)
	if rec.Code != 200 || q["quote"] != true || q["gasPrice"] != float64(700) || len(node.sent()) != 0 {
		t.Fatalf("quote: %d %s, %d sent; want a quote at 700 and nothing sent", rec.Code, rec.Body.String(), len(node.sent()))
	}
	rec = httptest.NewRecorder()
	RegisterKey(rec, httptest.NewRequest("POST", "/api/register-key", strings.NewReader(`{"gasPrice":"700"}`)))
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if sent := node.sent(); len(sent) != 1 || sent[0].GasPrice != 700 {
		t.Fatalf("sent %+v, want one registration at gas price 700", sent)
	}
	rec = httptest.NewRecorder()
	RegisterKey(rec, httptest.NewRequest("POST", "/api/register-key", strings.NewReader(`{"gasPrice":"0"}`)))
	if rec.Code != 400 || len(node.sent()) != 1 {
		t.Fatalf("gas price 0: %d %s, %d sent", rec.Code, rec.Body.String(), len(node.sent()))
	}
}
