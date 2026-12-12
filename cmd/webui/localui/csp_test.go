package localui

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path"
	"regexp"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/cmd/webui/static"
)

// WEBUI-CSP: the page may run script only from files this UI serves. Under
// such a policy a browser silently ignores an inline <script>, an on<event>=
// attribute (also one in markup the script builds) and a javascript: URL -
// the control just does nothing - so the files are held to that here.
var (
	scriptElement = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script\s*>`)
	handlerAttr   = regexp.MustCompile(`(?i)<[^<>]*\son[a-z]+\s*=`)
	javascriptURL = regexp.MustCompile(`(?i)javascript:`)
	// In script: an on<event>= attribute inside a string of markup, or one
	// set by name; a property such as el.onclick = fn is no attribute.
	scriptHandlerAttr = regexp.MustCompile("\\son[a-z]+\\s*=\\s*\\\\?[\"'`]|setAttribute\\(\\s*[\"'`]on")
	scriptSource      = regexp.MustCompile(`\ssrc="([^"]*)"`)
)

// directive returns the source list of one CSP directive, and whether the
// policy names it.
func directive(csp, name string) ([]string, bool) {
	for _, d := range strings.Split(csp, ";") {
		f := strings.Fields(d)
		if len(f) > 0 && strings.EqualFold(f[0], name) {
			return f[1:], true
		}
	}
	return nil, false
}

func TestPageAllowsNoInlineScript(t *testing.T) {
	h := staticSecurityHeaders(http.FileServer(http.FS(static.Files)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:8080/", nil))
	csp := w.Header().Get("Content-Security-Policy")
	script, ok := directive(csp, "script-src")
	if !ok {
		script, _ = directive(csp, "default-src")
	}
	if strings.Join(script, " ") != "'self'" {
		t.Errorf("WEBUI-CSP: the page's script sources are %q, want only 'self' (CSP %q)", script, csp)
	}
	for _, d := range []string{"script-src-elem", "script-src-attr"} {
		if _, ok := directive(csp, d); ok {
			t.Errorf("WEBUI-CSP: %s overrides script-src (CSP %q)", d, csp)
		}
	}
}

func TestServedFilesCarryNoInlineScript(t *testing.T) {
	err := fs.WalkDir(static.Files, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		ext := path.Ext(p)
		if ext != ".html" && ext != ".js" && ext != ".css" {
			return nil
		}
		b, err := fs.ReadFile(static.Files, p)
		if err != nil {
			return err
		}
		s := string(b)
		if ext == ".html" {
			for _, m := range scriptElement.FindAllStringSubmatch(s, -1) {
				if strings.TrimSpace(m[2]) != "" {
					t.Errorf("WEBUI-CSP: %s: an inline <script> of %d bytes", p, len(m[2]))
				}
			}
		}
		if ext == ".js" {
			if ms := scriptHandlerAttr.FindAllString(s, -1); len(ms) > 0 {
				t.Errorf("WEBUI-CSP: %s: %d on<event>= attributes in strings, the first %q", p, len(ms), ms[0])
			}
		}
		if ms := handlerAttr.FindAllString(s, -1); len(ms) > 0 {
			t.Errorf("WEBUI-CSP: %s: %d on<event>= attributes, the first %q", p, len(ms), ms[0])
		}
		if javascriptURL.MatchString(s) {
			t.Errorf("WEBUI-CSP: %s: a javascript: URL", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The page's one script is wallet.js, served as JavaScript: under nosniff a
// browser runs no script served as another type.
func TestPageLoadsItsScriptFromWalletJS(t *testing.T) {
	page, err := fs.ReadFile(static.Files, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	scripts := scriptElement.FindAllStringSubmatch(string(page), -1)
	if len(scripts) != 1 {
		t.Fatalf("WEBUI-CSP: index.html has %d <script> elements, want one", len(scripts))
	}
	src := scriptSource.FindStringSubmatch(scripts[0][1])
	if src == nil || src[1] != "/wallet.js" {
		t.Fatalf("WEBUI-CSP: index.html's script is %q, want src=\"/wallet.js\"", scripts[0][1])
	}
	h := staticSecurityHeaders(http.FileServer(http.FS(static.Files)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:8080/wallet.js", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("WEBUI-CSP: GET /wallet.js: %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Errorf("WEBUI-CSP: /wallet.js served as %q", ct)
	}
}
