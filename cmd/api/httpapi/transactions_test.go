package httpapi

import (
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func rawOf(tx transactionsDefinition.Transaction) map[string]string {
	return map[string]string{"raw": hex.EncodeToString(tx.GetBytes())}
}

func TestSubmitAccepted202(t *testing.T) {
	e := newEnv(t, Config{})
	tx := mkTx(t, 1, 2, 5)
	r := e.do("POST", "/v1/transactions", rawOf(tx))
	if r.Code != 202 || r.Body["hash"] != hexOf(tx.Hash[:]) || r.Body["state"] != "pending" || r.Body["executionStatus"] != "unknown" {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	if len(e.f.Submitted) != 1 || hex.EncodeToString(e.f.Submitted[0]) != rawOf(tx)["raw"] {
		t.Fatal("the node did not get exactly the submitted bytes")
	}
}

func TestSubmitMalformedSendsNothing(t *testing.T) {
	e := newEnv(t, Config{})
	a, b := mkTx(t, 1, 2, 5), mkTx(t, 1, 2, 6)
	good := hex.EncodeToString(a.GetBytes())
	mismatch := a
	mismatch.TxData.Amount = 6 // under the hash of amount 5
	bodies := map[string]any{
		"two transactions": map[string]string{"raw": good + hex.EncodeToString(b.GetBytes())},
		"trailing byte":    map[string]string{"raw": good + "00"},
		"hash mismatch":    rawOf(mismatch),
		"odd-length hex":   map[string]string{"raw": good[:len(good)-1]},
		"not hex":          map[string]string{"raw": "zz" + good},
		"empty":            map[string]string{"raw": ""},
		"no raw field":     map[string]string{"tx": good},
		"not JSON":         "raw=" + good,
		"two JSON values":  `{"raw":"` + good + `"}{"raw":"` + good + `"}`,
		"truncated":        map[string]string{"raw": good[:len(good)/2]},
	}
	for name, body := range bodies {
		r := e.do("POST", "/v1/transactions", body, "RemoteAddr", "203.0.113."+name[:1]+":1")
		if r.Code != 400 || r.errCode() != "bad_request" {
			t.Fatalf("%s: %d %s", name, r.Code, r.Raw)
		}
	}
	if len(e.f.Submitted) != 0 {
		t.Fatalf("%d malformed submission(s) reached the node", len(e.f.Submitted))
	}
}

func TestSubmitBodyTooLarge(t *testing.T) {
	e := newEnv(t, Config{})
	r := e.do("POST", "/v1/transactions", `{"raw":"`+strings.Repeat("ab", 1<<20+40)+`"}`)
	if r.Code != 413 || r.errCode() != "body_too_large" {
		t.Fatalf("%d %.200s", r.Code, r.Raw)
	}
	if len(e.f.Submitted) != 0 {
		t.Fatal("sent")
	}
}

func TestSubmitRejected422Resend(t *testing.T) {
	cases := map[string]string{
		"transaction rejected: the transaction pool is full and the transaction's gas price does not outbid the cheapest pooled one; raise the gas price or try again later":           "pool_full",
		"transaction rejected: sender has insufficient funds (fee+amount, including its transactions already pooled)":                                                                  "insufficient_funds",
		"transaction rejected: transaction does not verify: bad signature or hash, a key not registered, or a transaction the sender may not send yet (the node log names the reason)": "not_verified",
		"transaction rejected: this node has banned the transaction (it made a block fail, or was refused too often); it is not pooled here":                                           "banned",
		"transaction rejected: transaction height is outside the admission window (stamp it with the node's current height)":                                                           "height_window",
		"transaction rejected: something new": "refused",
	}
	for text, reason := range cases {
		e := newEnv(t, Config{})
		e.f.SubmitErr = errors.New(text)
		r := e.do("POST", "/v1/transactions", rawOf(mkTx(t, 1, 2, 5)))
		er, _ := r.Body["error"].(map[string]any)
		if r.Code != 422 || r.errCode() != "tx_rejected" || er["resend"] != true || er["reason"] != reason || er["message"] == "" {
			t.Fatalf("%q: %d %s", text, r.Code, r.Raw)
		}
	}
}

func TestSubmitTimeout504NoResend(t *testing.T) {
	for _, err := range []error{errors.New("Timeout"), errors.New("node gave no answer"), node.ErrNoAnswer} {
		e := newEnv(t, Config{})
		e.f.SubmitErr = err
		r := e.do("POST", "/v1/transactions", rawOf(mkTx(t, 1, 2, 5)))
		er, _ := r.Body["error"].(map[string]any)
		if r.Code != 504 || r.errCode() != "outcome_unknown" || er["resend"] != false ||
			!strings.Contains(er["message"].(string), "would pay twice") {
			t.Fatalf("%v: %d %s", err, r.Code, r.Raw)
		}
	}
}

// failOnce fails the first Submit and would accept the second.
type failOnce struct {
	*node.Fake
	calls int
}

func (f *failOnce) Submit(raw []byte) error {
	if f.calls++; f.calls == 1 {
		return errors.New("Timeout")
	}
	return f.Fake.Submit(raw)
}

func TestSubmitNeverRetries(t *testing.T) {
	e := newEnv(t, Config{})
	fo := &failOnce{Fake: e.f}
	e.h = New(fo, e.s, e.ix, e.cfg)
	if r := e.do("POST", "/v1/transactions", rawOf(mkTx(t, 1, 2, 5))); r.Code != 504 {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	if fo.calls != 1 {
		t.Fatalf("%d Submit calls for one request", fo.calls)
	}
}

func TestSubmitDoesNotLeakNodeText(t *testing.T) {
	for _, text := range []string{
		"transaction rejected: stake into DELEGATED_ACCOUNT=7 of /home/op/.qwid refused",
		"dial tcp 10.1.2.7:19009: DELEGATED_ACCOUNT=7 connection refused",
	} {
		e := newEnv(t, Config{})
		e.f.SubmitErr = errors.New(text)
		r := e.do("POST", "/v1/transactions", rawOf(mkTx(t, 1, 2, 5)))
		for _, leak := range []string{"7", "DELEGATED", "/home", "10.1"} {
			if strings.Contains(r.Raw, leak) {
				t.Fatalf("the reply repeats the node's text (%q): %s", leak, r.Raw)
			}
		}
	}
}

func TestSubmitLimitedSeparately(t *testing.T) {
	e := newEnv(t, Config{})
	for i := 0; i < submitLimit; i++ {
		if r := e.do("POST", "/v1/transactions", rawOf(mkTx(t, 1, 2, 5))); r.Code != 202 {
			t.Fatalf("submission %d: %d", i+1, r.Code)
		}
	}
	if r := e.do("POST", "/v1/transactions", rawOf(mkTx(t, 1, 2, 5))); r.Code != 429 {
		t.Fatalf("submission %d: %d", submitLimit+1, r.Code)
	}
	if len(e.f.Submitted) != submitLimit {
		t.Fatal("a limited submission reached the node")
	}
	if r := e.get("/v1/health"); r.Code != 200 {
		t.Fatal("the submission limit spent the read limit")
	}
}

func TestStatusFromIndex(t *testing.T) {
	e := newEnv(t, Config{})
	tx := mkTx(t, 1, 2, 5)
	e.f.AddBlock(tx)
	e.f.AddBlock()
	e.sync()
	r := e.get("/v1/transactions/" + hexOf(tx.Hash[:]))
	if r.Code != 200 || r.Body["state"] != "confirmed" || r.Body["height"] != 1.0 || r.Body["creditHeight"] != 1.0 ||
		r.Body["confirmations"] != 2.0 || r.Body["final"] != false || r.Body["amount"] != "5" ||
		r.Body["sender"] != txtAddr(1) || r.Body["recipient"] != txtAddr(2) || r.Body["kind"] != "transfer" || r.Body["executionStatus"] != "unknown" {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	if _, ok := r.Body["direction"]; ok {
		t.Fatal("direction without a viewer")
	}
}

func TestStatusHeldFromIndex(t *testing.T) {
	e := newEnv(t, Config{})
	e.f.SetAccount(account.Account{Address: addr(11).ByteValue, TransactionDelay: 50})
	tx := mkTx(t, 11, 2, 5)
	e.f.SetLocation(tx.Hash, node.LocConfEscrow)
	e.f.AddBlock(tx)
	e.sync()
	r := e.get("/v1/transactions/" + hexOf(tx.Hash[:]))
	if r.Body["state"] != "held" || r.Body["confirmations"] != 0.0 {
		t.Fatalf("%s", r.Raw)
	}
}

func TestStatusPendingFromNode(t *testing.T) {
	e := newEnv(t, Config{})
	tx := mkTx(t, 1, 2, 5)
	e.do("POST", "/v1/transactions", rawOf(tx))
	r := e.get("/v1/transactions/" + hexOf(tx.Hash[:]))
	if r.Code != 200 || r.Body["state"] != "pending" || r.Body["amount"] != "5" || r.Body["fee"] != "210000" ||
		r.Body["kind"] != "transfer" || r.Body["confirmations"] != 0.0 || r.Body["final"] != false {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	for _, k := range []string{"height", "creditHeight", "indexing"} {
		if _, ok := r.Body[k]; ok {
			t.Fatalf("a pooled transaction carries %s: %s", k, r.Raw)
		}
	}
}

func TestStatusSeqChanged503(t *testing.T) {
	e := newEnv(t, Config{})
	tx := mkTx(t, 1, 2, 5)
	e.do("POST", "/v1/transactions", rawOf(tx))
	e.f.OnTip = func(call int) {
		if call%2 == 0 {
			e.f.BumpSeq(2)
		}
	}
	if r := e.get("/v1/transactions/" + hexOf(tx.Hash[:])); r.Code != 503 || r.errCode() != "node_unavailable" {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	e.f.OnTip = nil
	e.f.FailNext("Tx", node.ErrNoAnswer)
	if r := e.get("/v1/transactions/" + hexOf(tx.Hash[:])); r.Code != 503 {
		t.Fatalf("no answer: %d %s", r.Code, r.Raw)
	}
}

func TestStatusConfirmedButUnindexed(t *testing.T) {
	e := newEnv(t, Config{})
	tx := mkTx(t, 1, 2, 5)
	e.f.AddBlock(tx) // the index has not followed
	r := e.get("/v1/transactions/" + hexOf(tx.Hash[:]))
	if r.Code != 200 || r.Body["state"] != "pending" || r.Body["indexing"] != true {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	if _, ok := r.Body["creditHeight"]; ok {
		t.Fatal("a credit height from outside the index")
	}
}

func TestStatusUnknown404(t *testing.T) {
	e := newEnv(t, Config{})
	if r := e.get("/v1/transactions/" + strings.Repeat("ab", 32)); r.Code != 404 || r.errCode() != "not_found" {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	for _, h := range []string{"abc", strings.Repeat("ab", 33), strings.Repeat("zz", 32)} {
		if r := e.get("/v1/transactions/" + h); r.Code != 400 {
			t.Fatalf("%q: %d", h, r.Code)
		}
	}
}

func TestContractExecutionStatus(t *testing.T) {
	for _, want := range []string{"completed", "failed", "unknown"} {
		t.Run(want, func(t *testing.T) {
			e := newEnv(t, Config{})
			tx := mkTx(t, 1, 2, 5)
			tx.TxData.OptData = []byte{1, 2, 3, 4}
			if err := tx.CalcHashAndSet(); err != nil {
				t.Fatal(err)
			}
			switch want {
			case "completed":
				tx.RecordExecution("private trace", nil)
			case "failed":
				tx.RecordExecution("private trace", errors.New("execution reverted: no funds"))
			case "unknown":
				tx.OutputLogs = []byte("legacy trace")
			}
			e.f.AddBlock(tx)
			path := "/v1/transactions/" + hexOf(tx.Hash[:])
			if r := e.get(path); r.Code != 200 || r.Body["executionStatus"] != "unknown" || r.Body["indexing"] != true {
				t.Fatalf("before indexing: %s", r.Raw)
			}
			e.sync()
			r := e.get(path)
			h := e.get("/v1/accounts/" + txtAddr(1) + "/transactions")
			if r.Code != 200 || h.Code != 200 || strings.Contains(r.Raw+h.Raw, "private") {
				t.Fatalf("detail %s history %s", r.Raw, h.Raw)
			}
			row := h.Body["transactions"].([]any)[0].(map[string]any)
			for _, x := range []map[string]any{r.Body, row} {
				if x["kind"] != "contract" || x["state"] != "confirmed" || x["executionStatus"] != want {
					t.Fatalf("want %s, got %v", want, x)
				}
				if reason, ok := x["executionReason"]; ok != (want == "failed") || ok && reason != "execution reverted: no funds" {
					t.Fatalf("executionReason of a %s call: %v", want, x)
				}
				if _, ok := x["contractAddress"]; ok {
					t.Fatalf("a call shows a deployed contract: %v", x)
				}
			}
		})
	}
}

// Only a deployment that completed names its contract.
func TestDeploymentContractAddress(t *testing.T) {
	for _, fail := range []error{nil, errors.New("execution reverted")} {
		e := newEnv(t, Config{})
		tx := mkTx(t, 1, 2, 0)
		tx.TxData.Recipient = common.EmptyAddress()
		tx.TxData.OptData = []byte{1, 2, 3, 4}
		if err := tx.CalcHashAndSet(); err != nil {
			t.Fatal(err)
		}
		tx.ContractAddress.ByteValue = [20]byte{7}
		tx.RecordExecution("", fail)
		e.f.AddBlock(tx)
		e.sync()
		r := e.get("/v1/transactions/" + hexOf(tx.Hash[:]))
		row := e.get("/v1/accounts/" + txtAddr(1) + "/transactions").Body["transactions"].([]any)[0].(map[string]any)
		for _, x := range []map[string]any{r.Body, row} {
			got, ok := x["contractAddress"]
			if ok != (fail == nil) || ok && (got != common.AddressText([20]byte{7}) || x["contractAddressHex"] != hexOf([]byte{7, 19: 0})) {
				t.Fatalf("outcome %v: %v", fail, x)
			}
		}
	}
}
