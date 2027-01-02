package httpapi

import "testing"

func TestDailyStats(t *testing.T) {
	e := newEnv(t, Config{})
	if r := e.get("/v1/stats/daily"); r.Code != 404 || r.errCode() != "not_found" {
		t.Fatalf("empty index: %d %s", r.Code, r.Raw)
	}
	h := e.f.AddBlock()
	e.sync()
	r := e.get("/v1/stats/daily")
	if r.Code != 200 || r.Body["height"] != float64(h) || r.Body["transactions"] != 0.0 || r.Body["senders"] != 0.0 || r.Body["fees"] != "0" {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	e.f.AddBlock()
	e.sync()
	if r := e.get("/v1/stats/daily"); r.Body["height"] != float64(h) {
		t.Errorf("read again within a minute: %s", r.Raw)
	}
}
