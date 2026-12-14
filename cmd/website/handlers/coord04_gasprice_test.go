package handlers

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func gasPrices(txs []transactionsDefinition.Transaction) []int64 {
	var p []int64
	for _, tx := range txs {
		p = append(p, tx.GasPrice)
	}
	return p
}

// COORD-04 (fix plan 07): a send is signed at the gas price the user set
// (empty: keyactions.DefaultGasPrice), a quote signs and sends nothing, an
// automatic opening goes at the request's price, and a resend is offered only
// after a definite refusal.
func TestWebsiteSendAtUserGasPrice(t *testing.T) {
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	both := pubaJSON(map[string]bool{
		hex.EncodeToString(wl.Account1.Address.GetBytes()): true,
		hex.EncodeToString(wl.Account2.Address.GetBytes()): false}, "")
	node := startKeyNode(t, both)
	to := `"recipient":"0x` + strings.Repeat("ab", 20) + `","amount":"1"`
	send := func(extra string) (int, map[string]interface{}) {
		rec := postAs(wl, "/api/send", `{`+to+extra+`}`, SendTransaction)
		var out map[string]interface{}
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	if code, out := send(`,"gasPrice":"500"`); code != http.StatusOK {
		t.Fatalf("send at 500: %d %v", code, out)
	}
	if code, out := send(``); code != http.StatusOK {
		t.Fatalf("send at the default: %d %v", code, out)
	}
	sent := node.sent()
	if len(sent) != 2 || sent[0].GasPrice != 500 || sent[1].GasPrice != keyactions.DefaultGasPrice {
		t.Fatalf("signed at %v, want 500 then %d", gasPrices(sent), keyactions.DefaultGasPrice)
	}
	for _, bad := range []string{"0", "100001", "1e3", "-1"} {
		if code, out := send(`,"gasPrice":"` + bad + `"`); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "Gas price") {
			t.Fatalf("gas price %s: %d %v, want 400", bad, code, out)
		}
	}

	code, q := send(`,"gasPrice":"500","quote":true`)
	gas, _ := q["gasUsage"].(float64)
	if code != http.StatusOK || q["quote"] != true || q["gasPrice"].(float64) != 500 || gas <= 0 ||
		q["feeBaseUnits"].(float64) != 500*gas {
		t.Fatalf("quote: %d %v", code, q)
	}
	if n := len(node.sent()); n != 2 {
		t.Fatalf("a refused request or a quote was sent: %d transactions", n)
	}

	node.mu.Lock()
	node.tranReply = []byte("Timeout")
	node.mu.Unlock()
	code, out := send(``)
	if code != http.StatusBadGateway || out["resend"] != false || !strings.Contains(out["error"].(string), "Pending") {
		t.Fatalf("after Timeout: %d %v, want no resend and a pointer to Pending", code, out)
	}
	node.mu.Lock()
	node.tranReply = []byte("transaction rejected: the transaction pool is full and the transaction's gas price does not outbid the cheapest pooled one; raise the gas price or try again later")
	node.mu.Unlock()
	code, out = send(``)
	if code != http.StatusBadGateway || out["resend"] != true || !strings.Contains(out["error"].(string), "raise the gas price") {
		t.Fatalf("after a refusal: %d %v, want a resend offer", code, out)
	}
}

// The opening a send triggers is signed at that send's gas price, and a quote
// on an account that still needs opening answers the opening's fee, sending
// nothing and leaving no in-flight record, on every form.
func TestWebsiteOpeningAtRequestGasPrice(t *testing.T) {
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	aliceHolds(t, wl)
	node := startKeyNode(t, pubaJSON(nil, ""))
	savedDec := tokenDisplayFunc
	tokenDisplayFunc = func(common.Address) (uint8, string, error) { return 8, "TEST", nil }
	t.Cleanup(func() { tokenDisplayFunc = savedDec })
	tok := `"tokenAddress":"0x` + strings.Repeat("00", 19) + `aa"`
	for _, c := range []struct {
		path, body string
		h          http.HandlerFunc
	}{
		{"/api/send", `"recipient":"0x` + strings.Repeat("ab", 20) + `","amount":"1"`, SendTransaction},
		{"/api/staking/execute", `"action":"stake","delegatedAccount":"1","amount":"1000"`, ExecuteStaking},
		{"/api/dex/trade", tok + `,"action":"buy","amount":"1"`, TradeDex},
		{"/api/dex/execute", tok + `,"operation":"addLiquidity","tokenAmount":"1","qwdAmount":"1"`, ExecuteDex},
		{"/api/token/create", `"name":"Gas Test","symbol":"GT"`, CreateToken},
	} {
		rec := postAs(wl, c.path, `{`+c.body+`,"gasPrice":"700","quote":true}`, c.h)
		var q map[string]interface{}
		json.Unmarshal(rec.Body.Bytes(), &q)
		if rec.Code != http.StatusOK || q["quote"] != true || q["opening"] != true || q["gasPrice"] != float64(700) {
			t.Fatalf("%s quote on an unopened account: %d %s, want the opening's quote at 700", c.path, rec.Code, rec.Body.String())
		}
	}
	if n := len(node.sent()); n != 0 {
		t.Fatalf("a quote sent %d transactions", n)
	}
	rec := postAs(wl, "/api/send", `{"recipient":"0x`+strings.Repeat("ab", 20)+`","amount":"1","gasPrice":"700"}`, SendTransaction)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	sent := node.sent()
	if len(sent) != 1 || !sent[0].IsCommitmentRegistration() || sent[0].GasPrice != 700 {
		t.Fatalf("sent %v, want the opening at gas price 700", gasPrices(sent))
	}
}

// The welcome payment carries WELCOME_GAS_PRICE, and the paying wallet's
// check counts its fee at that price.
func TestWelcomeCarriesWelcomeGasPrice(t *testing.T) {
	saved := welcomeGasPrice
	t.Cleanup(func() { welcomeGasPrice = saved })
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	startKeyNode(t, pubaJSON(nil, ""))
	if err := SetWelcomeGasPrice("250"); err != nil {
		t.Fatal(err)
	}
	var to common.Address
	for i := range to.ByteValue {
		to.ByteValue[i] = 0xab // an ordinary address: a plain transfer
	}
	tx, err := buildWelcomeTransaction(to)
	if err != nil {
		t.Fatal(err)
	}
	if tx.GasPrice != 250 || welcomeMaxFee() != 250*tx.GasUsage {
		t.Fatalf("welcome at gas price %d, fee counted %d; want 250 and %d", tx.GasPrice, welcomeMaxFee(), 250*tx.GasUsage)
	}
	if err := SetWelcomeGasPrice("0"); err == nil || welcomeGasPrice != 250 {
		t.Fatalf("WELCOME_GAS_PRICE=0 accepted (%v) or changed the price to %d", err, welcomeGasPrice)
	}
	if err := SetWelcomeGasPrice(""); err != nil || welcomeGasPrice != keyactions.DefaultGasPrice {
		t.Fatalf("empty WELCOME_GAS_PRICE: %v, price %d", err, welcomeGasPrice)
	}
}
