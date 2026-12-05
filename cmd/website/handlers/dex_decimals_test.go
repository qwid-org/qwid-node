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

func stubDexNode(t *testing.T, dex account.DexAccount) chan struct{} {
	calls := make(chan struct{}, 32)
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-clientrpc.InRPC:
				calls <- struct{}{}
				clientrpc.OutRPC <- dex.Marshal()
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { close(stop) })
	return calls
}

// DEX token amounts are shown in the token's own decimals.
func TestDexInfoShowsTokenPoolInTokenDecimals(t *testing.T) {
	savedDec := tokenDecimalsFunc
	tokenDecimalsFunc = func(common.Address) (uint8, error) { return 2, nil }
	t.Cleanup(func() { tokenDecimalsFunc = savedDec })
	stubDexNode(t, account.DexAccount{TokenPool: 12345, CoinPool: 300000000})

	rec := httptest.NewRecorder()
	GetDexInfo(rec, httptest.NewRequest("GET", "/api/dex/info?token=00000000000000000000000000000000000000aa", nil))
	var resp struct {
		Pool          map[string]float64 `json:"pool"`
		TokenDecimals uint8              `json:"tokenDecimals"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad response %s: %v", rec.Body.String(), err)
	}
	if resp.Pool["tokenPool"] != 123.45 || resp.Pool["coinPool"] != 3 || resp.TokenDecimals != 2 {
		t.Fatalf("pool %v decimals %d, want tokenPool 123.45 coinPool 3 decimals 2", resp.Pool, resp.TokenDecimals)
	}
}

// A token whose decimals the node does not list is neither shown at a
// guessed scale nor traded; the refusal comes before the account is opened.
func TestDexRefusesTokenWithUnknownDecimals(t *testing.T) {
	savedDec := tokenDecimalsFunc
	tokenDecimalsFunc = func(common.Address) (uint8, error) {
		return 0, errors.New("token is not registered for the DEX")
	}
	t.Cleanup(func() { tokenDecimalsFunc = savedDec })
	calls := stubDexNode(t, account.DexAccount{TokenPool: 12345, CoinPool: 300000000})

	rec := httptest.NewRecorder()
	GetDexInfo(rec, httptest.NewRequest("GET", "/api/dex/info?token=00000000000000000000000000000000000000aa", nil))
	if strings.Contains(rec.Body.String(), "tokenPool") || !strings.Contains(rec.Body.String(), "tokenError") {
		t.Fatalf("token pool shown at a guessed scale: %s", rec.Body.String())
	}
	for len(calls) > 0 {
		<-calls
	}

	wl := newOpeningTestWallet(t)
	req := httptest.NewRequest("POST", "/api/dex/trade", strings.NewReader(
		`{"tokenAddress":"00000000000000000000000000000000000000aa","action":"buy","amount":1}`))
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
