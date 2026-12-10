package main

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// TestQWID27_StaticSecurityHeaders verifies the website static handler now sends
// a Content-Security-Policy and the companion hardening headers (QWID-2026-27).
// The policy keeps 'unsafe-inline' only for script/style (the inline SPA needs
// it) but locks down fetch/img/object/frame to blunt XSS exfiltration and
// clickjacking.
func TestQWID27_StaticSecurityHeaders(t *testing.T) {
	handler := staticSecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	csp := rec.Header().Get("Content-Security-Policy")
	if csp == "" {
		t.Fatal("static handler set no Content-Security-Policy")
	}
	for _, want := range []string{
		"default-src 'self'",
		"connect-src 'self'",
		"img-src 'self' data:",
		"object-src 'none'",
		"base-uri 'none'",
		"frame-ancestors 'none'",
	} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP missing %q; got %q", want, csp)
		}
	}
	// script-src/style-src must allow inline (the SPA is inline), but the fetch
	// surface must not — connect-src stays 'self' with no 'unsafe' token.
	if strings.Contains(csp, "connect-src 'self' 'unsafe") {
		t.Error("connect-src must not be relaxed")
	}
	// SALE-8: the Buy QWD view loads vendor/ethers.umd.min.js and sale.js
	// from this origin (script-src 'self'); its wallet is the injected
	// provider, which needs no connect-src. It added no unsafe source.
	if d := cspDirective(csp, "script-src"); !strings.Contains(d, "'self'") {
		t.Errorf("script-src %q does not allow the site's own scripts", d)
	}
	if strings.Contains(csp, "'unsafe-eval'") || strings.Contains(csp, "'unsafe-hashes'") ||
		strings.Contains(csp, "'wasm-unsafe-eval'") || strings.Contains(csp, "*") ||
		strings.Contains(csp, "http:") || strings.Contains(csp, "https:") {
		t.Errorf("CSP gained an unsafe or remote source: %q", csp)
	}
	if d := cspDirective(csp, "connect-src"); d != "connect-src 'self'" {
		t.Errorf("connect-src = %q, want only 'self'", d)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("X-Frame-Options = %q, want DENY", got)
	}
}

func cspDirective(csp, name string) string {
	for _, d := range strings.Split(csp, ";") {
		d = strings.TrimSpace(d)
		if d == name || strings.HasPrefix(d, name+" ") {
			return d
		}
	}
	return ""
}

// TestSalePageAssets: the Buy QWD view's scripts are embedded, ethers is
// loaded from vendor/ with its pinned integrity hash, and sale.js needs no
// inline handler (it attaches its own listeners).
func TestSalePageAssets(t *testing.T) {
	page, err := staticFiles.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
	if !strings.Contains(html, `<script src="vendor/ethers.umd.min.js" integrity="sha384-NRAZj94DQk3dgtsOZzVYHbYVV1DFkF5QhL5RRxF0ILZLi6OQ7CsMlun748D42JbO"></script>`) {
		t.Error("ethers is not loaded from vendor/ with its pinned integrity hash")
	}
	if !strings.Contains(html, `<script src="sale.js"></script>`) || !strings.Contains(html, `id="panel-buy"`) {
		t.Error("the Buy QWD view or sale.js is missing")
	}
	start := strings.Index(html, `id="panel-buy"`)
	end := strings.Index(html[start:], "<!-- ")
	if end < 0 {
		end = len(html) - start
	}
	if m := regexp.MustCompile(`(?i)\son[a-z]+\s*=`).FindString(html[start : start+end]); m != "" {
		t.Errorf("the Buy QWD view carries an inline handler %q", m)
	}
	for _, f := range []string{"static/sale.js", "static/vendor/ethers.umd.min.js"} {
		if _, err := staticFiles.ReadFile(f); err != nil {
			t.Errorf("%s is not embedded: %v", f, err)
		}
	}
}

// TestSalePanelSaysNoUSDT: the Buy QWD panel states that only ETH and USDC
// are accepted (final review M4), and the payment selector offers nothing else.
func TestSalePanelSaysNoUSDT(t *testing.T) {
	page, err := staticFiles.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
	start := strings.Index(html, `id="panel-buy"`)
	if start < 0 {
		t.Fatal("no Buy QWD panel")
	}
	panel := html[start:]
	if end := strings.Index(panel, "<!-- "); end >= 0 {
		panel = panel[:end]
	}
	if !strings.Contains(panel, "USDT is not supported") {
		t.Error("the Buy QWD panel does not say USDT is not supported")
	}
	if strings.Contains(panel, `value="USDT"`) {
		t.Error("the payment selector offers USDT")
	}
}

// TestSaleConfirmedLookupHasFallback: the Confirmed-event lookup (a log query
// from block 0, which public RPCs often refuse) is guarded, and a failure
// falls back to the plain "Delivered" text (final review M2).
func TestSaleConfirmedLookupHasFallback(t *testing.T) {
	js, err := staticFiles.ReadFile("static/sale.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(js)
	i := strings.Index(src, "sale.filters.Confirmed(")
	if i < 0 {
		t.Fatal("no Confirmed lookup in sale.js")
	}
	before := src[:i]
	if t0 := strings.LastIndex(before, "try {"); t0 < 0 || strings.LastIndex(before, "} else if (status === 3)") > t0 {
		t.Error("the Confirmed lookup is not inside a try block")
	}
	after := src[i:]
	c := strings.Index(after, "catch")
	if c < 0 || !strings.Contains(after[c:], "Delivered on the QWID chain") {
		t.Error("no catch falling back to the Delivered text")
	}
}

// LEDGER-11: Strict-Transport-Security on the page when WEBSITE_PUBLIC_URL is
// https, never otherwise.
func TestStaticHSTSFollowsPublicURL(t *testing.T) {
	handler := staticSecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for public, want := range map[string]string{
		"https://wallet.example": "max-age=31536000",
		"http://wallet.example":  "",
		"":                       "",
	} {
		t.Setenv("WEBSITE_PUBLIC_URL", public)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if got := rec.Header().Get("Strict-Transport-Security"); got != want {
			t.Errorf("WEBSITE_PUBLIC_URL %q: Strict-Transport-Security %q, want %q", public, got, want)
		}
	}
	for host, want := range map[string]bool{"127.0.0.1": true, "::1": true, "localhost": true, "": false, "0.0.0.0": false, "192.0.2.1": false} {
		if loopbackBind(host) != want {
			t.Errorf("loopbackBind(%q) != %v", host, want)
		}
	}
}

// LEDGER-24: the website listens on loopback unless BIND_ADDRESS says
// otherwise.
func TestDefaultBindIsLoopback(t *testing.T) {
	t.Setenv("BIND_ADDRESS", "")
	if h := websiteBindHost(); h != "127.0.0.1" || !loopbackBind(h) {
		t.Fatalf("default bind host %q", h)
	}
	t.Setenv("BIND_ADDRESS", "0.0.0.0")
	if h := websiteBindHost(); h != "0.0.0.0" {
		t.Fatalf("BIND_ADDRESS=0.0.0.0 gave %q", h)
	}
}
