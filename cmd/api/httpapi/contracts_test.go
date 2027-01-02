package httpapi

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/rpc/contractreply"
)

func readPath(b byte) string { return "/v1/contracts/" + txtAddr(b) + "/read" }

func TestContractRead(t *testing.T) {
	e := newEnv(t, Config{})
	revert := common.Hex2Bytes("08c379a0" + strings.Repeat("0", 62) + "20" + strings.Repeat("0", 62) + "02" + "6e6f" + strings.Repeat("0", 60))
	for _, c := range []struct {
		reply                  contractreply.Reply
		status, output, reason string
	}{
		{contractreply.Reply{Gas: 21, Height: 9, Data: []byte{0xab}}, "ok", "0xab", ""},
		{contractreply.Reply{Gas: 21, Height: 9}, "ok", "0x", ""},
		{contractreply.Reply{Status: contractreply.Reverted, Gas: 21, Height: 9, Data: revert}, "reverted", "0x" + hexOf(revert), "execution reverted: no"},
		{contractreply.Reply{Status: contractreply.Reverted, Gas: 21, Height: 9}, "reverted", "0x", "execution reverted"},
		{contractreply.Reply{Status: contractreply.Failed, Gas: 21, Height: 9, Data: []byte("out of gas")}, "failed", "0x", "out of gas"},
	} {
		e.f.OnRead = func(contract [20]byte, data []byte) (contractreply.Reply, error) {
			if contract != addr(1).ByteValue || string(data) != "\x01\x02" {
				t.Errorf("asked %x %x", contract, data)
			}
			return c.reply, nil
		}
		r := e.do("POST", readPath(1), `{"data":"0x0102"}`)
		if r.Code != 200 || r.Body["status"] != c.status || r.Body["output"] != c.output || r.Body["reason"] != c.reason ||
			r.Body["gasUsed"] != "21" || r.Body["height"] != 9.0 {
			t.Errorf("%+v: %d %s", c.reply, r.Code, r.Raw)
		}
	}
}

func TestContractReadRefusals(t *testing.T) {
	e := newEnv(t, Config{})
	calls := 0
	e.f.OnRead = func([20]byte, []byte) (contractreply.Reply, error) { calls++; return contractreply.Reply{}, nil }
	for i, c := range []struct {
		path, body string
		code       int
		err        string
	}{
		{readPath(1), `{}`, 400, "bad_request"},
		{readPath(1), `{"data":"0102"}`, 400, "bad_request"},
		{readPath(1), `{"data":"0x012"}`, 400, "bad_request"},
		{readPath(1), `{"data":"0xzz"}`, 400, "bad_request"},
		{readPath(1), `{"data":"0x"} {}`, 400, "bad_request"},
		{"/v1/contracts/" + hexAddr(1) + "/read", `{"data":"0x"}`, 400, "bad_request"},
		{readPath(1), `{"data":"0x` + strings.Repeat("00", contractreply.MaxCallData+1) + `"}`, 413, "body_too_large"},
		{readPath(1), `{"data":"0x` + strings.Repeat("00", contractreply.MaxCallData+1000) + `"}`, 413, "body_too_large"},
	} {
		if r := e.do("POST", c.path, c.body); r.Code != c.code || r.errCode() != c.err {
			t.Errorf("case %d: %d %.200s", i, r.Code, r.Raw)
		}
	}
	if calls != 0 {
		t.Fatalf("%d malformed requests reached the node", calls)
	}
	if r := e.do("POST", readPath(1), `{"data":"0x`+strings.Repeat("00", contractreply.MaxCallData)+`"}`); r.Code != 200 {
		t.Fatalf("the most calldata: %d %s", r.Code, r.Raw)
	}
	for err, want := range map[error]string{node.ErrBusy: "busy", fmt.Errorf("%w: x", node.ErrNoAnswer): "node_unavailable", errors.New("secret detail"): "node_unavailable"} {
		e.f.OnRead = func([20]byte, []byte) (contractreply.Reply, error) { return contractreply.Reply{}, err }
		if r := e.do("POST", readPath(1), `{"data":"0x"}`); r.Code != 503 || r.errCode() != want || strings.Contains(r.Raw, "secret") {
			t.Errorf("%v: %d %s", err, r.Code, r.Raw)
		}
	}
}

func TestContractReadsOff(t *testing.T) {
	e := newEnv(t, Config{NoContractReads: true})
	e.f.OnRead = func([20]byte, []byte) (contractreply.Reply, error) {
		t.Error("the node was asked")
		return contractreply.Reply{}, nil
	}
	if r := e.do("POST", readPath(1), `{"data":"0x"}`); r.Code != 404 || r.errCode() != "disabled" {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
}

// One contract call at a time; ordinary reads go on beside it, a panicking
// call gives the place back, and the class has a limit of its own.
func TestContractReadsOneAtATimeAndLimited(t *testing.T) {
	e := newEnv(t, Config{})
	entered, release := make(chan struct{}), make(chan struct{})
	e.f.OnRead = func([20]byte, []byte) (contractreply.Reply, error) {
		close(entered)
		<-release
		return contractreply.Reply{}, nil
	}
	done := make(chan reply)
	go func() { done <- e.do("POST", readPath(1), `{"data":"0x"}`) }()
	<-entered
	if r := e.do("POST", readPath(2), `{"data":"0x"}`); r.Code != 503 || r.errCode() != "busy" || r.Header.Get("Retry-After") == "" {
		t.Errorf("a second call: %d %s", r.Code, r.Raw)
	}
	if r := e.get("/v1/network"); r.Code != 200 {
		t.Errorf("an ordinary read beside a contract call: %d %s", r.Code, r.Raw)
	}
	close(release)
	if r := <-done; r.Code != 200 {
		t.Errorf("the first call: %d %s", r.Code, r.Raw)
	}
	e.f.OnRead = func([20]byte, []byte) (contractreply.Reply, error) { panic("x") }
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", readPath(1), strings.NewReader(`{"data":"0x"}`))
	r.RemoteAddr = "203.0.113.9:4000"
	if e.h.ServeHTTP(w, r); w.Code != 500 {
		t.Errorf("a panicking call: %d", w.Code)
	}
	e.f.OnRead = nil
	limited := 0
	for i := 0; i < contractLimit; i++ {
		if r := e.do("POST", readPath(1), `{"data":"0x"}`); r.Code == 429 {
			limited++
		} else if r.errCode() != "node_unavailable" {
			t.Fatalf("%d %s", r.Code, r.Raw)
		}
	}
	if limited != 3 {
		t.Errorf("%d of %d calls after 3 were limited, want 3", limited, contractLimit)
	}
	if r := e.get("/v1/network"); r.Code != 200 {
		t.Errorf("ordinary reads share the contract limit: %d", r.Code)
	}
}
