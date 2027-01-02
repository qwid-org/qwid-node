package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/wallet"
)

// unreachableNode serves the RPC channel like a node that answers nothing
// (every reply "Timeout") and records the operation of every request.
func unreachableNode(t *testing.T) func() []string {
	t.Helper()
	var mu sync.Mutex
	var ops []string
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case msg := <-clientrpc.InRPC:
				line, _, _ := common.BytesWithLenToBytes(msg)
				mu.Lock()
				if len(line) >= 4 {
					ops = append(ops, string(line[:4]))
				} else {
					ops = append(ops, string(msg))
				}
				mu.Unlock()
				clientrpc.OutRPC <- []byte("Timeout")
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { stop <- struct{}{} })
	return func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), ops...) }
}

// Stage 2A: before the process has its node's ChainTag, a send - and the
// key registration a send may start with - answers an error naming the node,
// and nothing is signed or sent to it.
func TestSigningRefusedBeforeTagFetched(t *testing.T) {
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("chain-tag-gate-password")
	acc, err := wallet.GenerateNewAccount(w, common.SigName())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account1 = acc
	common.ClearChainTagForTest(t)
	ops := unreachableNode(t)

	for name, c := range map[string]struct {
		body string
		h    http.HandlerFunc
	}{
		"send":         {`{"recipient":"0x` + strings.Repeat("ab", common.AddressLength) + `","amount":1}`, SendTransaction},
		"register key": {`{}`, RegisterKey},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/api/send", strings.NewReader(c.body))
			req = req.WithContext(contextWithSession(req.Context(), &Session{Username: "alice", Wallet: &w}))
			rec := httptest.NewRecorder()
			c.h(rec, req)

			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
			}
			var resp map[string]string
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			if !strings.Contains(resp["error"], "network tag not known yet: node unreachable") {
				t.Fatalf("error does not name the node: %q", resp["error"])
			}
		})
	}
	for _, op := range ops() {
		if op != "CHTG" {
			t.Fatalf("sent %q to the node before the tag was known (all: %q)", op, ops())
		}
	}
}
