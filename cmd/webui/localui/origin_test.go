package localui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/cmd/webui/static"
)

// WEB-07 (adopted from TestResearchWeb07_OtherLoopbackPortPassesCrossSiteCheck,
// inverted): a page on another loopback port, a POST without Origin or
// Referer and a rebound Host are refused; the UI's own origin passes. The
// table runs over both gates - the predicate and the middleware - which must
// agree.
func TestResearchWeb07_OtherLoopbackPortPassesCrossSiteCheck(t *testing.T) {
	cases := []struct {
		name, method, host, origin, referer string
		want                                bool
	}{
		{"same origin", "POST", "localhost:8080", "http://localhost:8080", "", true},
		{"same origin 127.0.0.1", "POST", "127.0.0.1:8080", "http://127.0.0.1:8080", "", true},
		{"same origin ::1", "POST", "[::1]:8080", "http://[::1]:8080", "", true},
		{"referer of the same origin", "POST", "127.0.0.1:8080", "", "http://127.0.0.1:8080/#send", true},
		{"GET without headers", "GET", "127.0.0.1:8080", "", "", true},
		{"other loopback port", "POST", "localhost:8080", "http://localhost:3000", "", false},
		{"other loopback port 127.0.0.1", "POST", "127.0.0.1:8080", "http://127.0.0.1:8888", "", false},
		{"other loopback name", "POST", "127.0.0.1:8080", "http://localhost:5173", "", false},
		{"referer of another port", "POST", "127.0.0.1:8080", "", "http://127.0.0.1:8888/", false},
		{"GET with a foreign referer", "GET", "127.0.0.1:8080", "", "https://attacker.example/", false},
		{"POST without Origin or Referer", "POST", "127.0.0.1:8080", "", "", false},
		{"null origin", "POST", "localhost:8080", "null", "", false},
		{"https origin", "POST", "localhost:8080", "https://localhost:8080", "", false},
		{"foreign origin", "POST", "localhost:8080", "https://attacker.example", "", false},
		{"rebound host", "POST", "evil.example:8080", "http://evil.example:8080", "", false},
		{"rebound host GET", "GET", "evil.example", "", "", false},
		{"other loopback address", "POST", "127.0.0.2:8080", "http://127.0.0.2:8080", "", false},
	}
	reached := false
	h := corsMiddleware(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	})
	for _, c := range cases {
		r := httptest.NewRequest(c.method, "http://"+c.host+"/api/send",
			strings.NewReader(`{"recipient":"0000000000000000000000000000000000000001","amount":1000}`))
		r.Host = c.host
		r.Header.Set("Content-Type", "text/plain;charset=UTF-8") // a CORS simple request: no preflight
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		if c.referer != "" {
			r.Header.Set("Referer", c.referer)
		}
		if got := sameOrigin(r); got != c.want {
			t.Errorf("%s: sameOrigin = %v, want %v", c.name, got, c.want)
		}
		reached = false
		w := httptest.NewRecorder()
		h(w, r)
		if reached != c.want || (c.want && w.Code != http.StatusOK) || (!c.want && w.Code != http.StatusForbidden) {
			t.Errorf("WEB-07: %s: middleware %d, reached handler %v, want %v", c.name, w.Code, reached, c.want)
		}
		if acao := w.Header().Get("Access-Control-Allow-Origin"); acao != "" {
			t.Errorf("%s: Access-Control-Allow-Origin %q", c.name, acao)
		}
	}
}

// LEDGER-11: the web UI's page carries the security headers.
func TestStaticPageSecurityHeaders(t *testing.T) {
	h := staticSecurityHeaders(http.FileServer(http.FS(static.Files)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:8080/", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /: %d", w.Code)
	}
	for k, v := range map[string]string{
		"Content-Security-Policy": "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'",
		"X-Frame-Options":         "DENY",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "same-origin",
	} {
		if got := w.Header().Get(k); got != v {
			t.Errorf("%s: %q, want %q", k, got, v)
		}
	}
}
