package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

func stubDexNode(t *testing.T, dex account.DexView) chan struct{} {
	calls := make(chan struct{}, 32)
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-clientrpc.InRPC:
				calls <- struct{}{}
				clientrpc.OutRPC <- account.EncodeDexView(dex)
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { stop <- struct{}{} })
	return calls
}

// DEX token amounts are shown in the token's own decimals.
func TestDexInfoShowsTokenPoolInTokenDecimals(t *testing.T) {
	savedDec := tokenDisplayFunc
	tokenDisplayFunc = func(common.Address) (uint8, string, error) { return 2, "TEST", nil }
	t.Cleanup(func() { tokenDisplayFunc = savedDec })
	stubDexNode(t, account.DexView{TokenPool: 12345, CoinPool: 300000000})

	rec := httptest.NewRecorder()
	GetDexInfo(rec, httptest.NewRequest("GET", "/api/dex/info?token=0x00000000000000000000000000000000000000aa", nil))
	var resp struct {
		Pool     map[string]float64 `json:"pool"`
		Holdings struct {
			ShareLine string `json:"shareLine"`
		} `json:"holdings"`
		TokenDecimals uint8 `json:"tokenDecimals"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad response %s: %v", rec.Body.String(), err)
	}
	if !strings.Contains(resp.Holdings.ShareLine, " TEST now") {
		t.Fatalf("share valuation omitted the registered symbol: %q", resp.Holdings.ShareLine)
	}
	if resp.Pool["tokenPool"] != 123.45 || resp.Pool["coinPool"] != 3 || resp.TokenDecimals != 2 {
		t.Fatalf("pool %v decimals %d, want tokenPool 123.45 coinPool 3 decimals 2", resp.Pool, resp.TokenDecimals)
	}
}

// A token whose decimals the node does not list is neither shown at a
// guessed scale nor traded; the refusal comes before the account is opened.
func TestDexRefusesTokenWithUnknownDecimals(t *testing.T) {
	savedDec := tokenDisplayFunc
	tokenDisplayFunc = func(common.Address) (uint8, string, error) {
		return 0, "", errors.New("token is not registered for the DEX")
	}
	t.Cleanup(func() { tokenDisplayFunc = savedDec })
	calls := stubDexNode(t, account.DexView{TokenPool: 12345, CoinPool: 300000000})

	rec := httptest.NewRecorder()
	GetDexInfo(rec, httptest.NewRequest("GET", "/api/dex/info?token=0x00000000000000000000000000000000000000aa", nil))
	if strings.Contains(rec.Body.String(), "tokenPool") || !strings.Contains(rec.Body.String(), "tokenError") {
		t.Fatalf("token pool shown at a guessed scale: %s", rec.Body.String())
	}
	for len(calls) > 0 {
		<-calls
	}

	wl := newOpeningTestWallet(t)
	req := httptest.NewRequest("POST", "/api/dex/trade", strings.NewReader(
		`{"tokenAddress":"0x00000000000000000000000000000000000000aa","action":"buy","amount":1}`))
	ctx := context.WithValue(req.Context(), sessionContextKey, &Session{Username: "dec@example.com", Wallet: wl})
	rec = httptest.NewRecorder()
	TradeDex(rec, req.WithContext(ctx))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not registered") {
		t.Fatalf("status %d %s, want 400 not registered", rec.Code, rec.Body.String())
	}
	select {
	case <-calls:
		t.Fatal("an order for a token of unknown decimals reached the node")
	default:
	}
}

func TestWebsiteWithdrawBuildsOperation5(t *testing.T) {
	const body = `{"operation":"withdrawShares","shares":"9007199254740993","tokenAddress":"0x00000000000000000000000000000000000000aa","usePrimaryEncryption":true}`
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, pubaJSON(map[string]bool{wl.Account1.Address.GetHex(): true, wl.Account2.Address.GetHex(): false}, ""))
	rec := postAs(wl, "/api/dex/execute", body, ExecuteDex)
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	sent := node.sent()
	if len(sent) != 1 {
		t.Fatalf("sent %d orders", len(sent))
	}
	tx := sent[0]
	if tx.TxData.Recipient != common.GetDelegatedAccountAddress(517) || tx.TxData.Amount != 0 || len(tx.TxData.OptData) != 8 || common.GetInt64FromByte(tx.TxData.OptData) != 9007199254740993 {
		t.Fatalf("wrong withdrawal fields %+v", tx.TxData)
	}
}
