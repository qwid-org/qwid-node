package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// stubViewNode answers GTBL with gtbl and every other request with an empty
// DEX account.
func stubViewNode(t *testing.T, gtbl []byte) {
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case m := <-clientrpc.InRPC:
				if bytes.Contains(m, []byte("GTBL")) {
					clientrpc.OutRPC <- gtbl
				} else {
					clientrpc.OutRPC <- account.EncodeDexView(account.DexView{})
				}
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { stop <- struct{}{} })
}

func dexInfoRequest(t *testing.T, username string) *http.Request {
	req := httptest.NewRequest("GET", "/api/dex/info?token=0x00000000000000000000000000000000000000aa", nil)
	sess := &Session{Username: username, Wallet: newOpeningTestWallet(t)}
	return req.WithContext(context.WithValue(req.Context(), sessionContextKey, sess))
}

// Audit 2026-12-05 WEB-05: every /api/dex/info call makes the node run a
// contract view; one session gets dexViewsPerMinute of them a minute, parallel
// requests included.
func TestDexInfoRateLimitedPerSession(t *testing.T) {
	savedDec := tokenDisplayFunc
	tokenDisplayFunc = func(common.Address) (uint8, string, error) { return 8, "TEST", nil }
	t.Cleanup(func() { tokenDisplayFunc = savedDec })
	stubViewNode(t, make([]byte, 32))
	handler := DexViewRateLimit(GetDexInfo)

	const user = "web05-sequential@example.com"
	for i := 1; i <= 30; i++ {
		rec := httptest.NewRecorder()
		handler(rec, dexInfoRequest(t, user))
		if rec.Code != http.StatusOK {
			t.Fatalf("call %d of the minute answered %d, want 200", i, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	handler(rec, dexInfoRequest(t, user))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("the 31st call of the minute answered %d, want 429", rec.Code)
	}

	// Parallel requests of another session: still 30, and the first
	// session's use does not count against it.
	const parallel = "web05-parallel@example.com"
	var wg sync.WaitGroup
	var mu sync.Mutex
	passed := 0
	for i := 0; i < 45; i++ {
		req := dexInfoRequest(t, parallel)
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			handler(rec, req)
			if rec.Code != http.StatusTooManyRequests {
				mu.Lock()
				passed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if passed != 30 {
		t.Fatalf("%d of 45 parallel calls passed, want 30", passed)
	}
}

// A refused view is shown as the node being busy, not as an empty balance.
func TestDexInfoReportsBusyNode(t *testing.T) {
	savedDec := tokenDisplayFunc
	tokenDisplayFunc = func(common.Address) (uint8, string, error) { return 8, "TEST", nil }
	t.Cleanup(func() { tokenDisplayFunc = savedDec })
	stubViewNode(t, []byte(common.RPCViewBusyReply))

	rec := httptest.NewRecorder()
	GetDexInfo(rec, dexInfoRequest(t, "web05-busy@example.com"))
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
