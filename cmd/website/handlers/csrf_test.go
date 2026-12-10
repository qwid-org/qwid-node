package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestIsSameOriginRequest verifies the WH-C4 CSRF check accepts same-origin
// requests and rejects cross-origin or origin-less state-changing requests.
func TestIsSameOriginRequest(t *testing.T) {
	cases := []struct {
		name   string
		host   string
		origin string
		refer  string
		want   bool
	}{
		{"matching origin", "wallet.example:8080", "http://wallet.example:8080", "", true},
		{"cross origin", "wallet.example:8080", "http://evil.example", "", false},
		{"no origin or referer", "wallet.example:8080", "", "", false},
		{"referer fallback match", "wallet.example:8080", "", "http://wallet.example:8080/page", true},
		{"referer cross origin", "wallet.example:8080", "", "http://evil.example/x", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, _ := http.NewRequest("POST", "http://"+c.host+"/api/send", nil)
			r.Host = c.host
			if c.origin != "" {
				r.Header.Set("Origin", c.origin)
			}
			if c.refer != "" {
				r.Header.Set("Referer", c.refer)
			}
			if got := isSameOriginRequest(r); got != c.want {
				t.Fatalf("isSameOriginRequest = %v, want %v", got, c.want)
			}
		})
	}
}

// WEB-09 (adopted from TestResearchWeb09_CSRFCheckIgnoresScheme, inverted): a
// plain-HTTP page of the same host does not pass the CSRF check of the HTTPS
// site.
func TestResearchWeb09_CSRFCheckIgnoresScheme(t *testing.T) {
	saved := publicURLFunc
	t.Cleanup(func() { publicURLFunc = saved })
	publicURLFunc = func() string { return "" }
	hit := false
	h := CorsMiddleware(func(w http.ResponseWriter, r *http.Request) { hit = true })
	r := httptest.NewRequest("POST", "https://wallet.example.test/api/send", strings.NewReader(`{}`))
	r.Host = "wallet.example.test"
	r.Header.Set("Origin", "http://wallet.example.test") // plain-HTTP origin of the same host
	w := httptest.NewRecorder()
	h(w, r)
	if hit || w.Code != http.StatusForbidden {
		t.Fatalf("WEB-09: a plain-HTTP origin passed the CSRF check of the HTTPS site (%d)", w.Code)
	}
}

// WEB-09: the origin compared is WEBSITE_PUBLIC_URL's when set, otherwise the
// request's own scheme (https only on TLS) and Host.
func TestSameOriginComparesSchemeAndPublicURL(t *testing.T) {
	saved := publicURLFunc
	t.Cleanup(func() { publicURLFunc = saved })
	cases := []struct {
		name, public, url, origin, refer string
		want                             bool
	}{
		{"tls, https origin", "", "https://wallet.example/x", "https://wallet.example", "", true},
		{"tls, http origin", "", "https://wallet.example/x", "http://wallet.example", "", false},
		{"plain, https origin (TLS proxy, no public URL: fails closed)", "", "http://wallet.example/x", "https://wallet.example", "", false},
		{"tls, http referer", "", "https://wallet.example/x", "", "http://wallet.example/page", false},
		{"public URL, its origin", "https://Wallet.Example/", "http://wallet.example/x", "https://wallet.example", "", true},
		{"public URL, its origin by referer", "https://wallet.example", "http://127.0.0.1:9090/x", "", "https://wallet.example/#dex", true},
		{"public URL, http origin", "https://wallet.example", "http://wallet.example/x", "http://wallet.example", "", false},
		{"public URL, host-matching origin", "https://wallet.example", "http://127.0.0.1:9090/x", "http://127.0.0.1:9090", "", false},
		{"public URL, other host", "https://wallet.example", "https://evil.example/x", "https://evil.example", "", false},
	}
	for _, c := range cases {
		publicURLFunc = func() string { return c.public }
		r := httptest.NewRequest("POST", c.url, nil)
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		if c.refer != "" {
			r.Header.Set("Referer", c.refer)
		}
		if got := isSameOriginRequest(r); got != c.want {
			t.Errorf("%s: isSameOriginRequest = %v, want %v", c.name, got, c.want)
		}
	}
}
