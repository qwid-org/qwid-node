package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The explorer passes on the API's figures field by field, asks at most once a
// minute, and shows nothing when the API fails or its index stands still.
func TestDailyStats(t *testing.T) {
	calls, status, body := 0, 200, ""
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v1/stats/daily" {
			t.Errorf("asked for %s", r.URL.Path)
		}
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	t.Cleanup(api.Close)
	saved := DailyStatsAPI
	DailyStatsAPI = api.URL
	t.Cleanup(func() { DailyStatsAPI, dailyAt, dailyLast = saved, time.Time{}, nil })
	get := func(fresh bool) (int, string) {
		if fresh {
			dailyAt = time.Time{}
		}
		w := httptest.NewRecorder()
		GetDailyStats(w, httptest.NewRequest("GET", "/api/stats/daily", nil))
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	at := func(d time.Duration) string {
		return fmt.Sprintf(`{"chainId":1,"height":9,"time":%d,"blocks":8,"transactions":38,"senders":5,"fees":"123","other":"<b>"}`, time.Now().Add(-d).Unix())
	}

	body = at(time.Minute)
	code, got := get(true)
	if code != 200 || !strings.Contains(got, `"transactions":38,"senders":5,"fees":"123"}`) || strings.Contains(got, "other") {
		t.Fatalf("%d %s", code, got)
	}
	status = 503
	if code, again := get(false); code != 200 || again != got || calls != 1 {
		t.Fatalf("within a minute: %d %s, %d calls", code, again, calls)
	}
	if code, _ := get(true); code != 503 {
		t.Fatalf("the API fails: %d", code)
	}
	if code, _ := get(false); code != 503 || calls != 2 {
		t.Fatalf("a failing API is asked again at once: %d, %d calls", code, calls)
	}
	status, body = 200, at(2*time.Hour)
	if code, _ := get(true); code != 503 {
		t.Fatalf("figures of two hours ago are shown: %d", code)
	}
	body = "not JSON"
	if code, _ := get(true); code != 503 {
		t.Fatalf("no JSON: %d", code)
	}
}
