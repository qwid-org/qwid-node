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

func gateTestWallet(t *testing.T) {
	t.Helper()
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("chain-tag-gate-password")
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
}

// Stage 2A: before the process has its node's ChainTag, a send answers an
// error naming the node and nothing is signed or sent to it - neither the
// transaction nor a signed request.
func TestSigningRefusedBeforeTagFetched(t *testing.T) {
	gateTestWallet(t)
	common.ClearChainTagForTest(t)
	ops := unreachableNode(t)

	body := `{"recipient":"0x` + strings.Repeat("ab", common.AddressLength) + `","amount":1,"usePrimaryEncryption":true}`
	req := httptest.NewRequest("POST", "/api/send", strings.NewReader(body))
	rec := httptest.NewRecorder()
	SendTransaction(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
	}
	var resp map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if !strings.Contains(resp["error"], "network tag not known yet: node unreachable") {
		t.Fatalf("error does not name the node: %q", resp["error"])
	}
	for _, op := range ops() {
		if op != "CHTG" {
			t.Fatalf("sent %q to the node before the tag was known (all: %q)", op, ops())
		}
	}
	if _, err := common.ChainTag(); err == nil {
		t.Fatal("a tag was set without a node answering")
	}
}
