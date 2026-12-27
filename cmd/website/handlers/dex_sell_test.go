package handlers

import (
	"net/http"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// A user with 1 QWD and 5,000 tokens sells 1,000 of them: the page is told
// what the sale pays, and the order sent commits no QWD (the token amount in
// that place made the node refuse it for insufficient funds). A sale beyond
// the token balance is refused in tokens, before anything is signed.
func TestSellTokensWithFewCoins(t *testing.T) {
	w := newOpeningTestWallet(t)
	useNodeWallet(t, w)
	saved := tokenDisplayFunc
	tokenDisplayFunc = func(common.Address) (uint8, string, error) { return 2, "TST", nil }
	t.Cleanup(func() { tokenDisplayFunc = saved })
	n := startKeyNode(t, pubaJSON(map[string]bool{
		w.Account1.Address.GetHex(): true, w.Account2.Address.GetHex(): false}, ""))
	n.mu.Lock()
	n.acct = account.Account{Address: w.MainAddress.ByteValue, Balance: 100_000_000}.ReplyBytes()
	n.mu.Unlock()
	body := func(amount, quote string) string {
		return `{"tokenAddress":"0x00000000000000000000000000000000000000aa","action":"sell","amount":"` + amount + `","quote":` + quote + `}`
	}

	rec := postAs(w, "/api/dex/trade", body("1000", "true"), TradeDex)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Sell 1000.00 TST for about 90.90909090 QWD.") {
		t.Fatalf("quote: %d %s", rec.Code, rec.Body.String())
	}
	rec = postAs(w, "/api/dex/trade", body("5000.01", "false"), TradeDex)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not enough tokens: you have 5000.00 TST") {
		t.Fatalf("sale beyond the balance: %d %s", rec.Code, rec.Body.String())
	}
	if sent := n.sent(); len(sent) != 0 {
		t.Fatalf("%d transactions sent before the sale", len(sent))
	}
	rec = postAs(w, "/api/dex/trade", body("1000", "false"), TradeDex)
	sent := n.sent()
	if rec.Code != http.StatusOK || len(sent) != 1 {
		t.Fatalf("sale: %d %s, %d sent", rec.Code, rec.Body.String(), len(sent))
	}
	d := sent[0].TxData
	if d.Amount != 0 || common.GetInt64FromByte(d.OptData) != 100_000 || d.Recipient != common.GetDelegatedAccountAddress(512+4) {
		t.Fatalf("the order commits %d coins and sells %x", d.Amount, d.OptData)
	}
}
