package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// AUD-M6: TradeDex refuses an unusable amount or limit before the account is
// opened or anything is signed.
func TestTradeDexRefusesBadAmounts(t *testing.T) {
	wl := newOpeningTestWallet(t)
	savedDec := tokenDisplayFunc
	tokenDisplayFunc = func(common.Address) (uint8, string, error) { return 8, "TEST", nil }
	t.Cleanup(func() { tokenDisplayFunc = savedDec })
	tok := "0x00000000000000000000000000000000000000aa"
	cases := map[string]string{
		"limit rounds to 0": `"amount":1,"limit":0.000000004`,
		"limit huge":        `"amount":1,"limit":1e12`,
		"limit 1e11":        `"amount":1,"limit":1e11`,
		"limit negative":    `"amount":1,"limit":-1`,
		"amount negative":   `"amount":-5,"limit":0`,
		"amount huge":       `"amount":1e12`,
	}
	for name, body := range cases {
		req := httptest.NewRequest("POST", "/api/dex/trade",
			strings.NewReader(`{"tokenAddress":"`+tok+`","action":"buy",`+body+`}`))
		ctx := context.WithValue(req.Context(), sessionContextKey, &Session{Username: "m6@example.com", Wallet: wl})
		rec := httptest.NewRecorder()
		TradeDex(rec, req.WithContext(ctx))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d, want 400 (%s)", name, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "Token address") {
			t.Fatalf("%s: refused for the token address, not the amount: %s", name, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "not yet registered") {
			t.Fatalf("%s: reached the account-opening step: %s", name, rec.Body.String())
		}
	}
}
