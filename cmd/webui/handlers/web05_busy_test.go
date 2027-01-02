package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/wallet"
)

// Audit 2026-12-05 WEB-05: a token balance view the node refused as busy is
// shown as such, not as an empty balance.
func TestDexInfoReportsBusyNode(t *testing.T) {
	savedDec := tokenDisplayFunc
	tokenDisplayFunc = func(*wallet.Wallet, common.Address) (uint8, string, error) { return 8, "TEST", nil }
	t.Cleanup(func() { tokenDisplayFunc = savedDec })

	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("web05-test-password")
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
	saved := testCurrentWallet()
	testReplaceWallet(&w)
	t.Cleanup(func() { testInstallWallet(saved) })

	stop := make(chan struct{})
	go func() {
		for {
			select {
			case msg := <-clientrpc.InRPC:
				line, _, _ := common.BytesWithLenToBytes(msg)
				if len(line) >= 4 && string(line[:4]) == "GTBL" {
					clientrpc.OutRPC <- []byte(common.RPCViewBusyReply)
				} else {
					clientrpc.OutRPC <- account.EncodeDexView(account.DexView{})
				}
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { stop <- struct{}{} })

	req := httptest.NewRequest("GET", "/api/dex/info?token=0x00000000000000000000000000000000000000aa", nil)
	sessionMu.RLock()
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: sessionToken})
	sessionMu.RUnlock()
	rec := httptest.NewRecorder()
	GetDexInfo(rec, req)
	var resp struct {
		Holdings map[string]interface{} `json:"holdings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad response %s: %v", rec.Body.String(), err)
	}
	if _, ok := resp.Holdings["tokenBalance"]; ok {
		t.Fatalf("a refused view was shown as a balance: %s", rec.Body.String())
	}
	if resp.Holdings["tokenBalanceError"] != common.RPCViewBusyReply {
		t.Fatalf("a refused view was not reported as the node being busy: %s", rec.Body.String())
	}
}
