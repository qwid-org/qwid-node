package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/recoveryplan"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// TestRecoveryRevealResumesAfterResign (fix plan 02, review F4): the web UI
// keeps the submission Poll signed again - stored price, hash and body
// advance - the page resumes with the new hash, the old hash is refused, and
// the session's end drops the re-signer and wipes the body.
func TestRecoveryRevealResumesAfterResign(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	var mu sync.Mutex
	var trans []string
	stop := make(chan struct{})
	t.Cleanup(func() { stop <- struct{}{} })
	go func() {
		for {
			var msg []byte
			select {
			case msg = <-clientrpc.InRPC:
			case <-stop:
				return
			}
			line, _, _ := common.BytesWithLenToBytes(msg)
			op := ""
			if len(line) >= 4 {
				op = string(line[:4])
			}
			reply := []byte("Timeout")
			switch op {
			case "PUBA":
				reply = []byte(`{"addresses":[]}`)
			case "STAT":
				reply, _ = common.Marshal(map[string]int64{"height": 104}, common.StatDBPrefix)
			case "RBND":
				reply = []byte(fmt.Sprintf(`{"exists":true,"readyAt":1,"expiresAt":100000,"identity":"%x"}`, wl.MainAddress.GetBytes()))
			case "ACCT":
				reply = account.Account{Address: wl.MainAddress.ByteValue, Balance: 1 << 50}.ReplyBytes()
			case "TRAN":
				mu.Lock()
				trans = append(trans, string(line[4:]))
				mu.Unlock()
				reply = []byte("transaction sent")
			}
			select {
			case clientrpc.OutRPC <- reply:
			case <-stop:
				return
			}
		}
	}()
	resigns := 0
	activeRecovery.Lock()
	activeRecovery.submission = recoveryplan.Submission{Identity: wl.MainAddress, Primary: true, Height: 100, Hash: "h0",
		Message: []byte("body100"), Price: 100, GasUsage: 1000, MaxPrice: common.MaxGasPrice, PricedAt: 101,
		Resign: func(price, height int64) (string, []byte, error) {
			resigns++
			return fmt.Sprintf("h%d", price), []byte(fmt.Sprintf("body%d", price)), nil
		}}
	activeRecovery.submission.Key.ByteValue[0] = 9
	activeRecovery.Unlock()
	t.Cleanup(clearRecoverySubmission)

	reveal := func(hash string, wantCode int) map[string]interface{} {
		t.Helper()
		rec := call(RecoveryReveal, "POST", "/api/recovery/reveal?hash="+hash, "{}")
		if rec.Code != wantCode {
			t.Fatalf("hash %s: status %d, want %d: %s", hash, rec.Code, wantCode, rec.Body.String())
		}
		var out map[string]interface{}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	lastSent := func() string { mu.Lock(); defer mu.Unlock(); return trans[len(trans)-1] }

	// Block 105, four blocks after the price was first sent: doubled.
	if out := reveal("h0", http.StatusOK); out["txHash"] != "h200" || out["pending"] != true {
		t.Fatalf("after the re-sign the page got %v, want txHash h200", out)
	}
	activeRecovery.Lock()
	s := activeRecovery.submission
	activeRecovery.Unlock()
	if resigns != 1 || s.Price != 200 || s.Hash != "h200" || string(s.Message) != "body200" || lastSent() != "body200" {
		t.Fatalf("stored price %d hash %q body %q after %d re-signs, last sent %q", s.Price, s.Hash, s.Message, resigns, lastSent())
	}
	// The page resumes with the new hash: the stored body is sent again.
	if out := reveal("h200", http.StatusOK); out["txHash"] != "h200" || resigns != 1 || lastSent() != "body200" {
		t.Fatalf("resume with the new hash: %v, %d re-signs, last sent %q", out, resigns, lastSent())
	}
	reveal("h0", http.StatusConflict)

	activeRecovery.Lock()
	body := activeRecovery.submission.Message
	activeRecovery.Unlock()
	clearRecoverySubmission()
	if activeRecovery.submission.Resign != nil || string(body) != "\x00\x00\x00\x00\x00\x00\x00" {
		t.Fatalf("session end left the re-signer %v or the body %q", activeRecovery.submission.Resign != nil, body)
	}
}
