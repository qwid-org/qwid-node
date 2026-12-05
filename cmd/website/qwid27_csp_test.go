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
// Scripts run only from files served here (SALE-8: no 'unsafe-inline' or
// 'unsafe-eval' in script-src); fetch/img/object/frame are locked down to blunt
// XSS exfiltration and clickjacking.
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
	// The fetch surface stays 'self' with no 'unsafe' token: the injected
	// Ethereum wallet needs no connect-src.
	if strings.Contains(csp, "connect-src 'self' 'unsafe") {
		t.Error("connect-src must not be relaxed")
	}
	// SALE-8: the page now runs a wallet flow (Buy QWD signs Ethereum
	// transactions), so scripts come only from files served here: no inline
	// script and no eval anywhere.
	if strings.Contains(csp, "'unsafe-eval'") {
		t.Errorf("CSP allows eval: %q", csp)
	}
	scriptSrc := cspDirective(csp, "script-src")
	if scriptSrc != "script-src 'self'" {
		t.Errorf("script-src = %q, want exactly \"script-src 'self'\"", scriptSrc)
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

// TestStaticPageHasNoInlineScript: with script-src 'self' an inline <script>
// or on*= handler would silently not run, so the page must have none, and the
// vendored ethers is loaded with its pinned integrity hash.
func TestStaticPageHasNoInlineScript(t *testing.T) {
	page, err := staticFiles.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
	if regexp.MustCompile(`(?i)<script(\s[^>]*)?>\s*[^<\s]`).MatchString(html) {
		t.Error("index.html carries an inline <script>")
	}
	for _, tag := range regexp.MustCompile(`(?i)<script[^>]*>`).FindAllString(html, -1) {
		if !strings.Contains(tag, "src=") {
			t.Errorf("script tag without src: %s", tag)
		}
	}
	if m := regexp.MustCompile(`(?i)\son[a-z]+\s*=`).FindString(html); m != "" {
		t.Errorf("index.html carries an inline event handler %q", m)
	}
	if !strings.Contains(html, `src="vendor/ethers.umd.min.js" integrity="sha384-`) {
		t.Error("ethers is not loaded from vendor/ with an integrity hash")
	}
	for _, f := range []string{"static/app.js", "static/sale.js", "static/vendor/ethers.umd.min.js"} {
		if _, err := staticFiles.ReadFile(f); err != nil {
			t.Errorf("%s is not embedded: %v", f, err)
		}
	}
}
