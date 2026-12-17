package nodeReport

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/nodereport"
)

func TestMain(m *testing.M) {
	if err := common.SetChainTag([32]byte{0x7E, 0x57, 0x01}); err != nil {
		panic(err)
	}
	m.Run()
}

func fixedReport() (nodereport.Report, bool) {
	return nodereport.Report{Account: 3, Name: "n3", Operator: strings.Repeat("ab", 20), Scheme: "Falcon-padded-512",
		PubKey: []byte{7}, Height: 50, TipHash: strings.Repeat("cd", 32), Version: "3G-2"}, true
}

func signWith(b byte) func([]byte) ([]byte, error) {
	return func(msg []byte) ([]byte, error) { return append([]byte{0, b}, msg[:4]...), nil }
}

func TestSendOnceDeliversASignedReport(t *testing.T) {
	var mu sync.Mutex
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, b)
		mu.Unlock()
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("request %s %q", r.Method, r.Header.Get("Content-Type"))
		}
	}))
	defer srv.Close()
	rep := newReporter(srv.URL, fixedReport, signWith(9))
	if err := rep.sendOnce(); err != nil {
		t.Fatal(err)
	}
	if err := rep.sendOnce(); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 2 {
		t.Fatalf("%d reports arrived, want 2", len(bodies))
	}
	first, msg, sig, err := nodereport.Open(bodies[0])
	if err != nil {
		t.Fatal(err)
	}
	if first.Account != 3 || first.Height != 50 || first.LatencyMs != -1 || first.SentMs <= 0 {
		t.Fatalf("first report: %+v", first)
	}
	if len(sig) != 6 || sig[1] != 9 || string(sig[2:]) != string(msg[:4]) {
		t.Fatal("the report is not signed over its own signing message")
	}
	second, _, _, _ := nodereport.Open(bodies[1])
	if second.LatencyMs < 0 || second.SentMs < first.SentMs {
		t.Fatalf("second report carries no round-trip time of the first: %+v", second)
	}
}

// The node must not notice an explorer that is down, refuses or hangs.
func TestSendOnceNeverHangs(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := "http://" + l.Addr().String()
	l.Close()
	rep := newReporter(closed, fixedReport, signWith(1))
	if rep.sendOnce() == nil {
		t.Fatal("sending to a closed port reported success")
	}

	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "operator mismatch", http.StatusForbidden)
	}))
	defer refusing.Close()
	rep = newReporter(refusing.URL, fixedReport, signWith(1))
	if err := rep.sendOnce(); err == nil || !strings.Contains(err.Error(), "operator mismatch") {
		t.Fatalf("a refusal must be reported with the explorer's reason, got %v", err)
	}
	if rep.latencyMs != -1 {
		t.Fatal("a refused report gave a latency")
	}

	release := make(chan struct{})
	hanging := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer hanging.Close()
	defer close(release)
	rep = newReporter(hanging.URL, fixedReport, signWith(1))
	rep.client.Timeout = 200 * time.Millisecond
	start := time.Now()
	if rep.sendOnce() == nil {
		t.Fatal("a hanging explorer reported success")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("a hanging explorer held the reporter for %s", d)
	}
}

// A node with no key the explorer could check sends nothing.
func TestNothingIsSentWithoutAReport(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer srv.Close()
	rep := newReporter(srv.URL, func() (nodereport.Report, bool) { return nodereport.Report{}, false }, signWith(1))
	if err := rep.sendOnce(); err != nil || hit {
		t.Fatalf("err=%v, request sent=%v", err, hit)
	}
}

func TestTipWatchRecordsWhenTheHeightChanged(t *testing.T) {
	w := &tipWatch{}
	t0 := time.UnixMilli(1_000_000)
	if h, at := w.observe(10, t0); h != 10 || at != 0 {
		t.Fatalf("the first sighting is no arrival: %d at %d", h, at)
	}
	w.observe(10, t0.Add(time.Second))
	if _, at := w.observe(11, t0.Add(2*time.Second)); at != t0.Add(2*time.Second).UnixMilli() {
		t.Fatalf("height 11 applied at %d", at)
	}
	if h, at := w.observe(11, t0.Add(5*time.Second)); h != 11 || at != t0.Add(2*time.Second).UnixMilli() {
		t.Fatalf("an unchanged height moved its time: %d at %d", h, at)
	}
	// A rewind is a change too.
	if _, at := w.observe(9, t0.Add(6*time.Second)); at != t0.Add(6*time.Second).UnixMilli() {
		t.Fatalf("a rewind kept the old time: %d", at)
	}
}

func TestConfigFromEnv(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if c, err := configFromEnv(env(nil)); err != nil || c.url != "" {
		t.Fatalf("no STATS_URL must mean no reports and no error: %+v %v", c, err)
	}
	if _, err := configFromEnv(env(map[string]string{"STATS_URL": "http://explorer.example.org/x"})); err == nil {
		t.Fatal("plain http to a public host accepted")
	}
	c, err := configFromEnv(env(map[string]string{"STATS_URL": " https://explorer.example.org/api/node-report ", "STATS_NAME": "  tokyo <1>  "}))
	if err != nil || c.url != "https://explorer.example.org/api/node-report" {
		t.Fatalf("%+v %v", c, err)
	}
	if c.name != "tokyo 1" {
		t.Fatalf("name %q, want the characters a page gives meaning to removed", c.name)
	}
	long, _ := configFromEnv(env(map[string]string{"STATS_URL": "https://e.example.org/", "STATS_NAME": strings.Repeat("x", 100)}))
	if len(long.name) != nodereport.MaxNameBytes {
		t.Fatalf("name of %d bytes", len(long.name))
	}
}

// Whatever goes wrong while the report is put together, the node goes on.
func TestAPanicWhileCollectingIsOnlyAFailedRound(t *testing.T) {
	rep := newReporter("http://127.0.0.1:1/", func() (nodereport.Report, bool) { panic("registry read") }, signWith(1))
	if err := rep.sendOnce(); err == nil || !strings.Contains(err.Error(), "registry read") {
		t.Fatalf("got %v", err)
	}
}

// A proxy named in the environment must not see reports.
func TestReportsBypassEnvironmentProxies(t *testing.T) {
	tr, ok := newReporter("https://e.example.org/", fixedReport, signWith(1)).client.Transport.(*http.Transport)
	if !ok || tr.Proxy != nil {
		t.Fatal("the reporter's client would use a proxy from the environment")
	}
}

// Without STATS_NAME the node is named by its delegated account number.
func TestNameDefaultsToTheAccountNumber(t *testing.T) {
	if got := nameOr("", 7); got != "7" {
		t.Fatalf("default name %q, want the account number", got)
	}
	if got := nameOr("tokyo-1", 7); got != "tokyo-1" {
		t.Fatalf("a set name was replaced: %q", got)
	}
}
