package handlers

import (
	"strings"
	"testing"
)

// R2-WEB-05: the send handler takes the typed amount text and parses it
// exactly - "0.1" (string or JSON number) is 10,000,000 base units; an
// exponent, letters or an empty amount are refused before anything is sent.
func TestSendAmountIsTheTypedText(t *testing.T) {
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, pubaJSON(map[string]bool{wl.Account1.Address.GetHex(): true, wl.Account2.Address.GetHex(): false}, ""))
	to := `"recipient":"0x` + strings.Repeat("ab", 20) + `"`
	// A JSON number is kept as its text: 67108864.00000002 used to arrive
	// as 6710886400000001 through the float64 field (R2-WEB-04).
	for i, amount := range []string{`67108864.00000002`, `"0.1"`, `0.1`} {
		rec := postAs(wl, "/api/send", `{`+to+`,"amount":`+amount+`}`, SendTransaction)
		if rec.Code != 200 {
			t.Fatalf("amount %s: status %d %s", amount, rec.Code, rec.Body.String())
		}
		sent := node.sent()
		want := []int64{6710886400000002, 10000000, 10000000}[i]
		if len(sent) != i+1 || sent[i].TxData.Amount != want {
			t.Fatalf("amount %s: sent %d transactions, last amount %d, want %d", amount, len(sent), sent[len(sent)-1].TxData.Amount, want)
		}
	}
	for _, amount := range []string{`"abc"`, `"1e3"`, `1e3`, `""`, `"-1"`, `"0.000000001"`, `"1,5"`} {
		rec := postAs(wl, "/api/send", `{`+to+`,"amount":`+amount+`}`, SendTransaction)
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "Amount") {
			t.Fatalf("amount %s: status %d %s, want 400", amount, rec.Code, rec.Body.String())
		}
	}
	if n := len(node.sent()); n != 3 {
		t.Fatalf("%d transactions sent, want 3: a refused amount was sent", n)
	}
}
