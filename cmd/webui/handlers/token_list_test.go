package handlers

// R4-STATE-02 (audit 2026-12-09 plan 07): the token list view and the token
// lookups share one LTKN walk per block interval.

import (
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

func TestTokenListOneWalkPerInterval(t *testing.T) {
	tokenList.Reset()
	t.Cleanup(tokenList.Reset)
	listed := strings.Repeat("aa", 20)
	var pages, singles atomic.Int32
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case msg := <-clientrpc.InRPC:
				line := msg
				if l, _, err := common.BytesWithLenToBytes(msg); err == nil && len(l) >= 4 {
					line = l
				}
				if len(line) == 4+common.AddressLength {
					singles.Add(1)
				} else {
					pages.Add(1)
				}
				clientrpc.OutRPC <- []byte(`{"` + listed + `":{"decimals":2,"symbols":"TKN"}}`)
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { stop <- struct{}{} })

	var tok common.Address
	for i := range tok.ByteValue {
		tok.ByteValue[i] = 0xaa
	}
	for i := 0; i < 100; i++ {
		w := httptest.NewRecorder()
		GetTokens(w, httptest.NewRequest("GET", "/api/dex/tokens", nil))
		if !strings.Contains(w.Body.String(), `"TKN"`) {
			t.Fatalf("token list view %d: %d %s", i+1, w.Code, w.Body.String())
		}
		if d, s, err := tokenDisplayFunc(nil, tok); err != nil || d != 2 || s != "TKN" {
			t.Fatalf("token lookup %d: %d %q %v", i+1, d, s, err)
		}
	}
	if pages.Load() != 1 || singles.Load() != 0 {
		t.Fatalf("R4-STATE-02: 100 token list views and 100 token lookups in one block interval made %d LTKN pages and %d single lookups, want 1 and 0",
			pages.Load(), singles.Load())
	}
}
