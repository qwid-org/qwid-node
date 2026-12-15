package httpapi

import (
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

func TestAccountBalanceIsString(t *testing.T) {
	e := newEnv(t, Config{})
	e.f.AddBlock()
	a := addr(7)
	e.f.SetAccount(account.Account{Address: a.ByteValue, Balance: 9007199254740993, TransactionDelay: 12}) // above 2^53
	r := e.get("/v1/accounts/" + txtAddr(7))
	if r.Code != 200 || r.Body["address"] != txtAddr(7) || r.Body["balance"] != "9007199254740993" || r.Body["height"] != 1.0 {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	p := r.Body["policy"].(map[string]any)
	if p["escrowDelay"] != 12.0 || p["multisigThreshold"] != 0.0 || len(p["multisigSigners"].([]any)) != 0 {
		t.Fatalf("policy %v", p)
	}
	if _, ok := r.Body["pendingPolicy"]; ok {
		t.Fatal("pendingPolicy served with none pending")
	}
	if r.Body["sentCount"] != 0.0 || r.Body["receivedCount"] != 0.0 {
		t.Fatalf("%s", r.Raw)
	}
	// An address the chain never saw is an account with nothing.
	if r := e.get("/v1/accounts/" + txtAddr(99)); r.Code != 200 || r.Body["balance"] != "0" {
		t.Fatalf("unknown address: %d %s", r.Code, r.Raw)
	}
}

func TestAccountBadAddress400(t *testing.T) {
	e := newEnv(t, Config{})
	for _, a := range []string{"abc", txtAddr(1) + "00", "zz" + txtAddr(1)[2:], "0x" + txtAddr(1)[2:]} {
		for _, suffix := range []string{"", "/keys", "/transactions"} {
			if r := e.get("/v1/accounts/" + a + suffix); r.Code != 400 || r.errCode() != "bad_request" {
				t.Fatalf("%q%s: %d %s", a, suffix, r.Code, r.Raw)
			}
		}
	}
}

func TestAccountNodeDown(t *testing.T) {
	e := newEnv(t, Config{})
	e.f.FailNext("Account", node.ErrNoAnswer)
	if r := e.get("/v1/accounts/" + txtAddr(1)); r.Code != 503 || r.errCode() != "node_unavailable" {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
}

func TestAccountHeightReadAroundTheAccount(t *testing.T) {
	// The node keeps moving between the tip reads around the account read:
	// the balance is of no height for certain, so there is no answer.
	e := newEnv(t, Config{})
	e.f.OnTip = func(int) { e.f.BumpSeq(2) }
	if r := e.get("/v1/accounts/" + txtAddr(1)); r.Code != 503 || r.errCode() != "node_unavailable" {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
}

func TestPendingPolicyTakesForceAt(t *testing.T) {
	e := newEnv(t, Config{})
	signer := addr(31)
	e.f.SetAccount(account.Account{Address: addr(7).ByteValue, PendingMultiSignNumber: 1,
		PendingMultiSignAddresses: [][20]byte{signer.ByteValue}, PolicyPendingHeight: 100})
	r := e.get("/v1/accounts/" + txtAddr(7))
	p, _ := r.Body["pendingPolicy"].(map[string]any)
	if p == nil || p["multisigThreshold"] != 1.0 || p["multisigSigners"].([]any)[0] != txtAddr(31) ||
		p["takesForceAt"] != float64(100+common.RecoveryCommitMaturityBlocks-1) {
		t.Fatalf("%s", r.Raw)
	}
}

func TestKeys(t *testing.T) {
	e := newEnv(t, Config{})
	e.f.SetKeys(addr(7).ByteValue, wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true, SpareCommit: addr(40),
		Keys: []wallet.RegisteredKey{{Address: addr(41).ByteValue, Primary: true, Scheme: "Falcon-padded-512"}}, BoundElsewhere: [][20]byte{addr(50).ByteValue}})
	r := e.get("/v1/accounts/" + txtAddr(7) + "/keys?keyId=" + common.KeyIDText(addr(50).ByteValue) + "&keyId=0x" + hexAddr(51))
	if r.Code != 200 || r.Body["hasPrimary"] != true || r.Body["hasSecondary"] != false || r.Body["anyPrimary"] != true ||
		r.Body["spareCommit"] != common.KeyIDText(addr(40).ByteValue) || r.Body["spareCommitHex"] != hexAddr(40) || r.Body["recoveryCommit"] != "" || r.Body["sparePending"] != "" {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	k := r.Body["keys"].([]any)[0].(map[string]any)
	if k["keyId"] != common.KeyIDText(addr(41).ByteValue) || k["keyIdHex"] != hexAddr(41) || k["primary"] != true || k["scheme"] != "Falcon-padded-512" {
		t.Fatalf("%v", k)
	}
	if b := r.Body["boundElsewhere"].([]any); len(b) != 1 || b[0] != common.KeyIDText(addr(50).ByteValue) {
		t.Fatalf("%v", b)
	}
	if got := e.f.KeysAsked; len(got) != 2 || got[0] != addr(50).ByteValue || got[1] != addr(51).ByteValue {
		t.Fatalf("key ids passed to the node: %x", got)
	}
}

func TestKeysBadQuery(t *testing.T) {
	e := newEnv(t, Config{})
	if r := e.get("/v1/accounts/" + txtAddr(7) + "/keys?keyId=zz"); r.Code != 400 {
		t.Fatalf("bad key id: %d", r.Code)
	}
	q := ""
	for i := 0; i < 33; i++ {
		q += "&keyId=" + txtAddr(byte(i))
	}
	if r := e.get("/v1/accounts/" + txtAddr(7) + "/keys?" + q[1:]); r.Code != 400 {
		t.Fatalf("33 key ids: %d", r.Code)
	}
}

func TestKeysRegistryFault503(t *testing.T) {
	e := newEnv(t, Config{})
	e.f.FailNext("Keys", fmt.Errorf("node did not answer which keys are registered - try again"))
	if r := e.get("/v1/accounts/" + txtAddr(7) + "/keys"); r.Code != 503 || r.errCode() != "node_unavailable" {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
}

func TestHistoryDirectionAndPaging(t *testing.T) {
	e := newEnv(t, Config{})
	const me, other = 7, 8
	// Oldest first: received, sent, self, received, sent, received.
	plan := [][2]byte{{other, me}, {me, other}, {me, me}, {other, me}, {me, other}, {other, me}}
	var hashes []string
	for i, p := range plan {
		tx := mkTx(t, p[0], p[1], int64(i+1))
		hashes = append(hashes, hexOf(tx.Hash[:]))
		e.f.AddBlock(tx)
	}
	e.f.AddBlock(mkTx(t, other, 9, 50)) // not mine
	e.sync()
	wantDir := []string{"received", "sent", "self", "received", "sent", "received"}
	cursor, seen := "", 0
	for page := 0; page < 3; page++ {
		r := e.get("/v1/accounts/" + txtAddr(me) + "/transactions?limit=2&cursor=" + cursor)
		txs, _ := r.Body["transactions"].([]any)
		if r.Code != 200 || len(txs) != 2 || r.Body["indexedHeight"] != 7.0 {
			t.Fatalf("page %d: %d %s", page, r.Code, r.Raw)
		}
		for _, x := range txs {
			tx := x.(map[string]any)
			i := len(plan) - 1 - seen // newest first
			if tx["hash"] != hashes[i] || tx["direction"] != wantDir[i] || tx["amount"] != fmt.Sprint(i+1) ||
				tx["height"] != float64(i+1) || tx["kind"] != "transfer" || tx["state"] != "confirmed" || tx["fee"] != "210000" {
				t.Fatalf("entry %d: %v", seen, tx)
			}
			wantOther := txtAddr(other)
			if wantDir[i] == "self" {
				wantOther = txtAddr(me)
			}
			if tx["counterparty"] != wantOther {
				t.Fatalf("entry %d counterparty %v", seen, tx["counterparty"])
			}
			seen++
		}
		cursor, _ = r.Body["next"].(string)
		if (page < 2) != (cursor != "") {
			t.Fatalf("page %d: next %q", page, cursor)
		}
	}
	// A plain received transfer: credited at its block, 4 confirmations at 7.
	r := e.get("/v1/accounts/" + txtAddr(me) + "/transactions?limit=100")
	first := r.Body["transactions"].([]any)[2].(map[string]any) // height 4
	if first["creditHeight"] != 4.0 || first["confirmations"] != 4.0 || first["final"] != false {
		t.Fatalf("%v", first)
	}
}

func TestHistoryBadQuery(t *testing.T) {
	e := newEnv(t, Config{})
	for _, q := range []string{"limit=0", "limit=101", "limit=x", "cursor=abc", "cursor=-4"} {
		if r := e.get("/v1/accounts/" + txtAddr(7) + "/transactions?" + q); r.Code != 400 || r.errCode() != "bad_request" {
			t.Fatalf("%s: %d %s", q, r.Code, r.Raw)
		}
	}
	r := e.get("/v1/accounts/" + txtAddr(7) + "/transactions")
	if txs, ok := r.Body["transactions"].([]any); r.Code != 200 || !ok || len(txs) != 0 || r.Body["next"] != "" {
		t.Fatalf("empty history: %d %s", r.Code, r.Raw)
	}
}

func TestHistoryHeldHasNoCreditHeight(t *testing.T) {
	e := newEnv(t, Config{})
	e.f.SetAccount(account.Account{Address: addr(11).ByteValue, TransactionDelay: 50})
	tx := mkTx(t, 11, 7, 30)
	e.f.SetLocation(tx.Hash, node.LocConfEscrow)
	e.f.AddBlock(tx)
	e.f.AddBlock()
	e.sync()
	r := e.get("/v1/accounts/" + txtAddr(7) + "/transactions")
	got := r.Body["transactions"].([]any)[0].(map[string]any)
	if got["state"] != "held" || got["confirmations"] != 0.0 || got["final"] != false || got["height"] != 1.0 {
		t.Fatalf("%v", got)
	}
	if _, ok := got["creditHeight"]; ok {
		t.Fatal("a held transfer shows a credit height")
	}
}
