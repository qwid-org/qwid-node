package handlers

import (
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/recoveryplan"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/wallet"
)

// recoveryNode answers the web UI's recovery requests: PUBA names the
// wallet's commitment c0, STAT a tip, RBND the epoch of c0 from block 1000
// and the binds in binds; TRAN is counted.
type recoveryNode struct {
	mu    sync.Mutex
	tip   int64
	c0    common.Address
	binds map[[32]byte]int64
	trans int
}

func startRecoveryNode(t *testing.T, c0 common.Address, tip int64) *recoveryNode {
	t.Helper()
	if statistics.GetStatsManager() == nil {
		statistics.InitStatsManager()
	}
	n := &recoveryNode{tip: tip, c0: c0, binds: map[[32]byte]int64{}}
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		for {
			var msg []byte
			select {
			case msg = <-clientrpc.InRPC:
			case <-stop:
				return
			}
			line, _, _ := common.BytesWithLenToBytes(msg)
			reply := []byte("Timeout")
			n.mu.Lock()
			switch op := string(line[:min(4, len(line))]); {
			case op == "PUBA":
				reply = []byte(fmt.Sprintf(`{"addresses":[],"recoveryCommit":"%x"}`, c0.GetBytes()))
			case op == "STAT":
				reply, _ = common.Marshal(map[string]int64{"height": n.tip}, common.StatDBPrefix)
			case op == "RBND" && len(line) >= 4+32+common.AddressLength:
				var key [32]byte
				copy(key[:], line[4:])
				exists, h := false, int64(0)
				if bh, ok := n.binds[key]; ok {
					exists, h = true, bh
				}
				end := int64(1000) + common.RecoveryBindWindowBlocks
				reply = []byte(fmt.Sprintf(`{"exists":%v,"height":%d,"readyAt":%d,"expiresAt":%d,"identity":"%x","commit":"%x","epochCommit":"%x",`+
					`"epochStart":1000,"windowEnd":%d,"nextEpochAt":%d,"inWindow":%v}`, exists, h, h+common.RecoveryBindDelayBlocks,
					h+common.RecoveryBindExpiryBlocks, line[4+32:4+32+common.AddressLength], c0.GetBytes(), c0.GetBytes(),
					end, end+common.RecoveryBindExpiryBlocks, exists && h >= 1000 && h < end))
			case op == "ACCT" && len(line) == 4+common.AddressLength:
				reply = account.Account{Address: [common.AddressLength]byte(line[4:]), Balance: 1 << 50}.ReplyBytes()
			case op == "TRAN":
				n.trans++
				reply = []byte("transaction sent")
			}
			n.mu.Unlock()
			select {
			case clientrpc.OutRPC <- reply:
			case <-stop:
				return
			}
		}
	}()
	return n
}

func (n *recoveryNode) sent() int { n.mu.Lock(); defer n.mu.Unlock(); return n.trans }

// KEYS-12, the web UI: once the window of the commitment's epoch closed, the
// Bind step sends nothing and points to cmd/recoverKey, which can hold the
// bind until a new epoch can start; the Reveal step signs nothing for a bind
// that lies outside its window, and signs and sends one whose bind counts.
func TestWebUIRecoveryFollowsTheBindWindow(t *testing.T) {
	wl := newIdentityTestWallet(t, true)
	useWallet(t, wl)
	c0, err := wl.RecoveryCommitmentAddress(0)
	if err != nil {
		t.Fatal(err)
	}
	first, err := recoveryplan.Make(wl, wallet.RegisteredKeys{RecoveryCommit: c0}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	end := 1000 + common.RecoveryBindWindowBlocks
	node := startRecoveryNode(t, c0, end+50)

	rec := call(RecoveryBind, "POST", "/api/recovery/bind", `{"payerWallet":1,"payerPassword":"x","maxBindSpend":"1"}`)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "recoverKey bind") || !strings.Contains(rec.Body.String(), hex.EncodeToString(first.BindData)) {
		t.Fatalf("bind after the window closed: %d %s", rec.Code, rec.Body.String())
	}

	// The bind landed outside the window and has matured.
	node.mu.Lock()
	node.binds[first.BindKey], node.tip = end, end+common.RecoveryBindDelayBlocks+5
	node.mu.Unlock()
	t.Cleanup(clearRecoverySubmission)
	rec = call(RecoveryReveal, "POST", "/api/recovery/reveal", "{}")
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "not signed") || node.sent() != 0 {
		t.Fatalf("reveal for a bind outside its window: %d %s, sent %d", rec.Code, rec.Body.String(), node.sent())
	}
	activeRecovery.Lock()
	signed := activeRecovery.submission.Hash != "" || len(activeRecovery.submission.Message) > 0
	activeRecovery.Unlock()
	if signed {
		t.Fatal("a reveal was signed for a bind outside its window")
	}

	// The same bind inside the window: the reveal is signed and sent.
	node.mu.Lock()
	node.binds[first.BindKey] = end - 1
	node.mu.Unlock()
	rec = call(RecoveryReveal, "POST", "/api/recovery/reveal", "{}")
	if rec.Code != 200 || node.sent() != 1 {
		t.Fatalf("reveal for a bind inside its window: %d %s, sent %d", rec.Code, rec.Body.String(), node.sent())
	}
}

// KEYS-12 point 3, the web UI: inside the window of the commitment's epoch the
// Bind step signs the bind's copies, sends the first, keeps sending on
// ?poll=1 and stops once the node shows the bind on chain. Review L1: nothing
// is signed or sent before the user has set a total and confirmed what the
// copies cost within it, and all copies together stay within that total.
func TestWebUIBindSentUntilOnChain(t *testing.T) {
	wl := newIdentityTestWallet(t, true)
	useWallet(t, wl)
	c0, err := wl.RecoveryCommitmentAddress(0)
	if err != nil {
		t.Fatal(err)
	}
	first, err := recoveryplan.Make(wl, wallet.RegisteredKeys{RecoveryCommit: c0}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	node := startRecoveryNode(t, c0, 1100)
	t.Cleanup(clearRecoverySubmission)
	body := fmt.Sprintf(`{"payerWallet":%d,"payerPassword":""}`, wl.WalletNumber)
	if rec := call(RecoveryBind, "POST", "/api/recovery/bind", body); rec.Code != 400 || node.sent() != 0 {
		t.Fatalf("bind without a total: %d %s, sent %d", rec.Code, rec.Body.String(), node.sent())
	}
	body = fmt.Sprintf(`{"payerWallet":%d,"payerPassword":"","maxBindSpend":"0.1"}`, wl.WalletNumber)
	rec := call(RecoveryBind, "POST", "/api/recovery/bind", body)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"confirm":true`) || !strings.Contains(rec.Body.String(), "costs at most") || node.sent() != 0 {
		t.Fatalf("bind before the user confirmed: %d %s, sent %d", rec.Code, rec.Body.String(), node.sent())
	}
	activeRecovery.Lock()
	signedEarly := activeRecovery.bind != nil
	activeRecovery.Unlock()
	if signedEarly {
		t.Fatal("copies were signed before the user confirmed")
	}
	body = fmt.Sprintf(`{"payerWallet":%d,"payerPassword":"","maxBindSpend":"0.1","confirm":true}`, wl.WalletNumber)
	rec = call(RecoveryBind, "POST", "/api/recovery/bind", body)
	activeRecovery.Lock()
	total, top, from := int64(0), int64(0), int64(0)
	if l := activeRecovery.bind; l != nil {
		for _, p := range l.Prices {
			total += p * l.Gas
		}
		top, from = l.Prices[len(l.Prices)-1], l.From
	}
	activeRecovery.Unlock()
	// Delta review M1: stamped at the next block, never at the tip.
	if from != 1101 {
		t.Fatalf("the copies are stamped at block %d; want 1101, the block after the tip", from)
	}
	// The payer holds 2^50: only the user's 0.1 QWD stops the ladder short.
	if top == 0 || top >= common.MaxGasPrice || total > 10_000_000 {
		t.Fatalf("the copies (top price %d) cost %d base units in total; the user allowed 0.1 QWD", top, total)
	}
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"pending":true`) || !strings.Contains(rec.Body.String(), "block 1230") || node.sent() != 1 {
		t.Fatalf("bind inside the window: %d %s, sent %d", rec.Code, rec.Body.String(), node.sent())
	}
	rec = call(RecoveryBind, "POST", "/api/recovery/bind?poll=1", "{}")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"pending":true`) || node.sent() != 2 {
		t.Fatalf("bind poll: %d %s, sent %d", rec.Code, rec.Body.String(), node.sent())
	}
	node.mu.Lock()
	node.binds[first.BindKey] = 1101
	node.mu.Unlock()
	rec = call(RecoveryBind, "POST", "/api/recovery/bind?poll=1", "{}")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"pending":false`) || node.sent() != 2 {
		t.Fatalf("bind on chain: %d %s, sent %d", rec.Code, rec.Body.String(), node.sent())
	}
	activeRecovery.Lock()
	left := activeRecovery.bind
	activeRecovery.Unlock()
	if left != nil {
		t.Fatal("the signed copies were kept after the bind was on chain")
	}
}
