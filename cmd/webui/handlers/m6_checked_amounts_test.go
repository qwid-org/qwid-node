package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/wallet"
)

// AUD-M6: TradeDex refuses an unusable amount or limit before it signs
// anything (no RPC is made for a refused request).
func TestTradeDexRefusesBadAmounts(t *testing.T) {
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("m6-test-password")
	acc, err := wallet.GenerateNewAccount(w, common.SigName())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account1 = acc
	acc2, err := wallet.GenerateNewAccount(w, common.SigName2())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account2 = acc2
	saved := currentWallet()
	mainWallet.Store(&w)
	t.Cleanup(func() { mainWallet.Store(saved) })

	rpcCalls := make(chan struct{}, 16)
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-clientrpc.InRPC:
				rpcCalls <- struct{}{}
				clientrpc.OutRPC <- []byte{}
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { stop <- struct{}{} })

	savedDec := tokenDisplayFunc
	tokenDisplayFunc = func(*wallet.Wallet, common.Address) (uint8, string, error) { return 8, "TEST", nil }
	t.Cleanup(func() { tokenDisplayFunc = savedDec })
	tok := "0x00000000000000000000000000000000000000aa"
	cases := map[string]string{
		"limit rounds to 0": `"amount":1,"limit":0.000000004`,
		"limit huge":        `"amount":1,"limit":1e12`,
		"limit 1e11":        `"amount":1,"limit":1e11`,
		"limit negative":    `"amount":1,"limit":-1`,
		"amount negative":   `"amount":-5,"limit":0`,
		"amount huge":       `"amount":1e12`,
		"amount letters":    `"amount":"abc"`,
		"amount empty":      `"amount":""`,
		"amount exponent":   `"amount":"1e3"`,
		"limit letters":     `"amount":"1","limit":"x"`,
	}
	for name, body := range cases {
		req := httptest.NewRequest("POST", "/api/dex/trade",
			strings.NewReader(`{"tokenAddress":"`+tok+`","action":"buy",`+body+`}`))
		rec := httptest.NewRecorder()
		TradeDex(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d, want 400 (%s)", name, rec.Code, rec.Body.String())
		}
	}
	select {
	case <-rpcCalls:
		t.Fatal("a refused order reached the node")
	default:
	}
}
