package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/statistics"
)

// Audit 2026-12-15 S6: a quote changes nothing, and a removal that only
// this node performs is shown as such before it is done.

// cancelStub answers DETS with location, CNCL as the node does for that
// location, and records the operations it was asked.
func cancelStub(t *testing.T, location string) func() []string {
	t.Helper()
	if statistics.GetStatsManager() == nil {
		statistics.InitStatsManager()
	}
	st := *statistics.GetStatsManager().Stats
	st.Height = 10
	statBytes, err := common.Marshal(st, common.StatDBPrefix)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var ops []string
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case msg := <-clientrpc.InRPC:
				line, _, _ := common.BytesWithLenToBytes(msg)
				op := ""
				if len(line) >= 4 {
					op = string(line[:4])
				}
				mu.Lock()
				ops = append(ops, op)
				mu.Unlock()
				var reply []byte
				switch op {
				case "DETS":
					reply = []byte("TX")
					if location != "" {
						reply = append(append(reply, byte(len(location))), location...)
						reply = append(reply, 1, 2, 3)
					}
				case "CNCL":
					if strings.HasSuffix(location, "escrow") {
						reply = []byte("escrow cancellation transaction required")
					} else {
						reply = []byte("transaction cancelled locally")
					}
				case "STAT":
					reply = statBytes
				case "TRAN":
					reply = []byte("transaction sent")
				default:
					reply = []byte("x")
				}
				select {
				case clientrpc.OutRPC <- reply:
				case <-stop:
					return
				}
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { stop <- struct{}{} })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), ops...)
	}
}

func cancelCall(t *testing.T, cookies []*http.Cookie, extra string) (int, map[string]any) {
	t.Helper()
	body := `{"txHash":"` + strings.Repeat("ab", common.HashLength) + `"` + extra + `}`
	r := httptest.NewRequest("POST", "/api/cancel", bytes.NewBufferString(body))
	for _, c := range cookies {
		r.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	RequireAuth(CancelTransaction)(rec, r)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("reply %q: %v", rec.Body.String(), err)
	}
	return rec.Code, out
}

func has(ops []string, op string) bool {
	for _, o := range ops {
		if o == op {
			return true
		}
	}
	return false
}

func TestCancelQuoteChangesNothing(t *testing.T) {
	for _, loc := range []string{"memory_main", "memory_escrow", "confirmed_db+escrow"} {
		t.Run(loc, func(t *testing.T) {
			resetWalletState(t)
			testInstallWallet(newTestWallet(t, 1))
			ops := cancelStub(t, loc)
			code, out := cancelCall(t, sessionCookies(), `,"quote":true`)
			if code != 200 {
				t.Fatalf("%d %v", code, out)
			}
			if got := ops(); has(got, "CNCL") || has(got, "TRAN") {
				t.Fatalf("a quote reached the node with %v", got)
			}
			if loc == "memory_main" {
				w, _ := out["warning"].(string)
				if out["localOnly"] != true || !strings.Contains(w, "another node") || !strings.Contains(w, "this node") {
					t.Fatalf("no warning that the removal is local: %v", out)
				}
			} else if out["quote"] != true || out["fee"] == nil {
				t.Fatalf("no fee quote for an escrow cancellation: %v", out)
			}
		})
	}
}

func TestLocalRemovalNeedsItsWarningConfirmed(t *testing.T) {
	resetWalletState(t)
	testInstallWallet(newTestWallet(t, 1))
	ops := cancelStub(t, "memory_main")
	cookies := sessionCookies()

	code, out := cancelCall(t, cookies, ``)
	if code != http.StatusConflict || out["localOnly"] != true || has(ops(), "CNCL") {
		t.Fatalf("an unconfirmed local removal: %d %v, node asked %v", code, out, ops())
	}
	code, out = cancelCall(t, cookies, `,"confirmLocal":true`)
	msg, _ := out["message"].(string)
	if code != 200 || !has(ops(), "CNCL") {
		t.Fatalf("a confirmed local removal: %d %v, node asked %v", code, out, ops())
	}
	if l := strings.ToLower(msg); !strings.Contains(l, "this node") || !strings.Contains(l, "another node") {
		t.Fatalf("the result does not say the removal is local: %q", msg)
	}
}

// An escrow cancellation is a transaction of its own: its rules are as
// before, and it needs no local-removal confirmation.
func TestEscrowCancellationStillSent(t *testing.T) {
	for _, loc := range []string{"memory_escrow", "confirmed_db+escrow"} {
		t.Run(loc, func(t *testing.T) {
			resetWalletState(t)
			testInstallWallet(newTestWallet(t, 1))
			ops := cancelStub(t, loc)
			code, out := cancelCall(t, sessionCookies(), ``)
			if code != 200 || out["txHash"] == nil || !has(ops(), "TRAN") {
				t.Fatalf("%d %v, node asked %v", code, out, ops())
			}
		})
	}
}

func TestCancelOfATransactionNotPendingHere(t *testing.T) {
	resetWalletState(t)
	testInstallWallet(newTestWallet(t, 1))
	ops := cancelStub(t, "confirmed_db")
	code, out := cancelCall(t, sessionCookies(), `,"quote":true`)
	if code == 200 || out["error"] == nil || has(ops(), "CNCL") {
		t.Fatalf("%d %v, node asked %v", code, out, ops())
	}
}
