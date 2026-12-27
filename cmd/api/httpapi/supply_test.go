package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/cmd/api/node"
)

const qwd = 100_000_000

// supplyEnv: 1,000 QWD exist; the project's account 1 holds 300 liquid, 200
// staked, 5 settled and 1 accrued rewards; account 2 was never seen.
func supplyEnv(t *testing.T) *env {
	e := newEnv(t, Config{Genesis: &GenesisInfo{BlockInterval: 10, MaxSupply: 2_300_000_000 * qwd},
		NonCirculating: []NonCirculating{{addr(1).ByteValue, "Treasury"}, {addr(2).ByteValue, "Team"}}})
	e.f.SetSupply(e.f.AddBlock(), 1000*qwd+7)
	e.f.SetAccount(account.Account{Address: addr(1).ByteValue, Balance: 300 * qwd})
	e.f.SetPositions(addr(1).ByteValue, []account.StakingPosition{
		{ID: 3, Entry: account.StakingEntry{Stake: 200 * qwd, Rewards: 5 * qwd}, Accrued: qwd, Locked: 200 * qwd}})
	return e
}

func (e *env) text(path string) (int, string, http.Header) {
	r := httptest.NewRequest("GET", path, nil)
	r.RemoteAddr = "203.0.113.9:4000"
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w.Code, w.Body.String(), w.Header()
}

func TestSupply(t *testing.T) {
	e := supplyEnv(t)
	r := e.get("/v1/supply", "Origin", "https://tracker.example")
	list := r.Body["nonCirculating"].([]any)
	first := list[0].(map[string]any)
	if r.Code != 200 || r.Body["height"] != 1.0 || r.Body["total"] != "100000000007" || r.Body["circulating"] != "49400000007" ||
		r.Body["max"] != "230000000000000000" || len(list) != 2 || first["label"] != "Treasury" ||
		first["balance"] != "30000000000" || first["staked"] != "20600000000" || first["addressHex"] != hexAddr(1) ||
		r.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	for figure, want := range map[string]string{"total": "1000.00000007", "circulating": "494.00000007", "max": "2300000000.00000000"} {
		code, body, h := e.text("/v1/supply/" + figure)
		if code != 200 || body != want || h.Get("Content-Type") != "text/plain; charset=utf-8" || h.Get("Access-Control-Allow-Origin") != "*" {
			t.Errorf("%s: %d %q %v", figure, code, body, h)
		}
	}
	if e.f.PositionsCalls != 2 {
		t.Errorf("%d position reads for four requests in one block interval, want 2", e.f.PositionsCalls)
	}
	if r := e.get("/v1/supply/burned"); r.Code != 404 {
		t.Errorf("%d %s", r.Code, r.Raw)
	}
}

// What is not known is absent or 404, never the total under another name.
func TestSupplyWithoutTheOperatorsList(t *testing.T) {
	e := newEnv(t, Config{})
	e.f.SetSupply(0, 5*qwd)
	r := e.get("/v1/supply")
	if _, has := r.Body["circulating"]; r.Code != 200 || has || r.Body["max"] != nil || r.Body["total"] != "500000000" {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	for _, figure := range []string{"circulating", "max"} {
		if r := e.get("/v1/supply/" + figure); r.Code != 404 || r.errCode() != "not_found" {
			t.Errorf("%s: %d %s", figure, r.Code, r.Raw)
		}
	}
}

func TestSupplyIsNeverPartial(t *testing.T) {
	for _, method := range []string{"Tip", "Block", "Account", "Positions"} {
		e := supplyEnv(t)
		e.f.FailNext(method, node.ErrNoAnswer)
		if r := e.get("/v1/supply/circulating"); r.Code != 503 {
			t.Errorf("%s failed: %d %s", method, r.Code, r.Raw)
		}
	}
	e := supplyEnv(t) // more coins with the project than exist
	e.f.SetAccount(account.Account{Address: addr(2).ByteValue, Balance: 1000 * qwd})
	if r := e.get("/v1/supply"); r.Code != 503 {
		t.Errorf("%d %s", r.Code, r.Raw)
	}
}

// A block that lands between the reads starts them again.
func TestSupplyIsOfOneBlock(t *testing.T) {
	e := supplyEnv(t)
	moved := false
	e.f.OnPositions = func() {
		if !moved {
			moved = true
			e.f.SetSupply(e.f.AddBlock(), 1041*qwd)
			e.f.SetAccount(account.Account{Address: addr(1).ByteValue, Balance: 341 * qwd})
		}
	}
	if r := e.get("/v1/supply"); r.Body["height"] != 2.0 || r.Body["circulating"] != "49400000000" {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
}
