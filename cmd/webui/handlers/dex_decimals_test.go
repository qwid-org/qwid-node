package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/wallet"
)

// DEX token amounts are shown in the token's own decimals: a pool of 12345
// base units of a 2-decimal token is 123.45 tokens, not 0.00012345.
func TestDexInfoShowsTokenPoolInTokenDecimals(t *testing.T) {
	savedDec := tokenDisplayFunc
	tokenDisplayFunc = func(*wallet.Wallet, common.Address) (uint8, string, error) { return 2, "TEST", nil }
	t.Cleanup(func() { tokenDisplayFunc = savedDec })

	dex := account.DexView{TokenPool: 12345, CoinPool: 300000000, SpotPrice: 300000000 * 100 / 12345}
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-clientrpc.InRPC:
				clientrpc.OutRPC <- account.EncodeDexView(dex)
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { stop <- struct{}{} })

	rec := httptest.NewRecorder()
	GetDexInfo(rec, httptest.NewRequest("GET", "/api/dex/info?token=0x00000000000000000000000000000000000000aa", nil))
	var resp struct {
		Pool     map[string]float64 `json:"pool"`
		Holdings struct {
			ShareLine string `json:"shareLine"`
		} `json:"holdings"`
		TokenDecimals uint8  `json:"tokenDecimals"`
		SpotPriceLine string `json:"spotPriceLine"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad response %s: %v", rec.Body.String(), err)
	}
	if resp.SpotPriceLine != "0.02430133 QWD / TEST" {
		t.Fatalf("unexpected pool price %q", resp.SpotPriceLine)
	}
	if !strings.Contains(resp.Holdings.ShareLine, " TEST now") {
		t.Fatalf("share valuation omitted the registered symbol: %q", resp.Holdings.ShareLine)
	}
	if resp.Pool["tokenPool"] != 123.45 || resp.Pool["coinPool"] != 3 || resp.TokenDecimals != 2 {
		t.Fatalf("pool %v decimals %d, want tokenPool 123.45 coinPool 3 decimals 2", resp.Pool, resp.TokenDecimals)
	}
}

// With the token's decimals unknown, no token amount is shown at a guessed
// scale and no order is signed.
func TestDexRefusesTokenWithUnknownDecimals(t *testing.T) {
	savedDec := tokenDisplayFunc
	tokenDisplayFunc = func(*wallet.Wallet, common.Address) (uint8, string, error) {
		return 0, "", errors.New("token is not registered for the DEX")
	}
	t.Cleanup(func() { tokenDisplayFunc = savedDec })

	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("dexdec-test-password")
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
	dex := account.DexView{TokenPool: 12345, CoinPool: 300000000}
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-clientrpc.InRPC:
				rpcCalls <- struct{}{}
				clientrpc.OutRPC <- account.EncodeDexView(dex)
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { stop <- struct{}{} })

	rec := httptest.NewRecorder()
	GetDexInfo(rec, httptest.NewRequest("GET", "/api/dex/info?token=0x00000000000000000000000000000000000000aa", nil))
	if strings.Contains(rec.Body.String(), "tokenPool") || !strings.Contains(rec.Body.String(), "tokenError") {
		t.Fatalf("token pool shown at a guessed scale: %s", rec.Body.String())
	}
	for len(rpcCalls) > 0 {
		<-rpcCalls
	}

	for _, c := range []struct{ path, body string }{
		{"/api/dex/trade", `{"tokenAddress":"0x00000000000000000000000000000000000000aa","action":"buy","amount":1}`},
		{"/api/dex/execute", `{"tokenAddress":"0x00000000000000000000000000000000000000aa","operation":"addLiquidity","tokenAmount":1,"qwdAmount":1}`},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", c.path, strings.NewReader(c.body))
		if c.path == "/api/dex/trade" {
			TradeDex(rec, req)
		} else {
			ExecuteDex(rec, req)
		}
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not registered") {
			t.Fatalf("%s: status %d %s, want 400 not registered", c.path, rec.Code, rec.Body.String())
		}
	}
	select {
	case <-rpcCalls:
		t.Fatal("an order for a token of unknown decimals reached the node")
	default:
	}
}

func TestWebUIWithdrawBuildsOperation5(t *testing.T) {
	const body = `{"operation":"withdrawShares","shares":"9007199254740993","tokenAddress":"0x00000000000000000000000000000000000000aa"}`
	wl := identityTestWallet(t)
	useWallet(t, wl)
	node := startKeyNodeStub(t, pubaWith(wl.Account1.Address.GetBytes(), wl.Account2.Address.GetBytes(), nil))
	reply := encrReplyOf(t, common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2())
	node.mu.Lock()
	node.encr = reply
	node.mu.Unlock()
	rec := call(ExecuteDex, "POST", "/api/dex/execute", body)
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

func TestDexSignsWithLiveKey(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	prevPrimary, prevSecondary := common.IsPaused(), common.IsPaused2()
	defer common.SetIsPaused(prevPrimary, true)
	defer common.SetIsPaused(prevSecondary, false)
	saved := tokenDisplayFunc
	tokenDisplayFunc = func(*wallet.Wallet, common.Address) (uint8, string, error) { return 2, "TEST", nil }
	defer func() { tokenDisplayFunc = saved }()
	node := startKeyNodeStub(t, pubaWith(wl.Account1.Address.GetBytes(), wl.Account2.Address.GetBytes(), nil))
	for _, primary := range []bool{true, false} {
		reply := encrReplyOf(t, common.SigName(), common.SigName2(), !primary, primary)
		node.mu.Lock()
		node.encr = reply
		if primary {
			node.puba = pubaWith(wl.Account1.Address.GetBytes(), nil, wl.Account2.Address.GetBytes())
		} else {
			node.puba = pubaWith(wl.Account1.Address.GetBytes(), wl.Account2.Address.GetBytes(), nil)
		}
		node.mu.Unlock()
		for _, order := range []struct {
			path, body string
			handler    http.HandlerFunc
		}{
			{"/api/dex/execute", `{"operation":"addLiquidity","qwdAmount":"1","tokenAmount":"2","tokenAddress":"0x00000000000000000000000000000000000000aa"}`, ExecuteDex},
			{"/api/dex/trade", `{"action":"buy","amount":"2","tokenAddress":"0x00000000000000000000000000000000000000aa"}`, TradeDex},
		} {
			before := len(node.sent())
			rec := call(order.handler, "POST", order.path, order.body)
			sent := node.sent()
			if rec.Code != 200 || len(sent) != before+1 {
				t.Fatalf("%s: %d %s", order.path, rec.Code, rec.Body.String())
			}
			tx := sent[before]
			if order.path == "/api/dex/trade" && tx.TxData.Amount != 0 {
				t.Fatalf("a trade commits %d coins", tx.TxData.Amount)
			}
			hash := tx.Hash
			if err := tx.CalcHashAndSet(); err != nil || tx.Hash != hash {
				t.Fatal("wire transaction hash mismatch")
			}
			msg, err := common.SigningMessage(common.KindTx, hash.GetBytes())
			pk := wl.Account1.PublicKey
			if !primary {
				pk = wl.Account2.PublicKey
			}
			if err != nil || !wallet.Verify(msg, tx.Signature.GetBytes(), pk.GetBytes(), common.SigName(), common.SigName2(), !primary, primary) {
				t.Fatalf("%s: signature did not verify with the live key (primary=%v)", order.path, primary)
			}
		}
	}
}
