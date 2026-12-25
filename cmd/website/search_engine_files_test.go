package main

import (
	"encoding/xml"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The files a search engine reads are embedded and served, and name the public
// address the page declares as canonical.
func TestSearchEngineFilesServed(t *testing.T) {
	const home = "https://wallet.qwid.org/"
	sub, err := fs.Sub(staticFiles, "static")
	if err != nil {
		t.Fatal(err)
	}
	h := staticSecurityHeaders(pageWithNetworkTexts(http.FileServer(http.FS(sub))))
	get := func(path string) string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", path, rec.Code)
		}
		return rec.Body.String()
	}
	if !strings.Contains(get("/robots.txt"), "Sitemap: "+home+"sitemap.xml") {
		t.Error("robots.txt does not name the sitemap")
	}
	if !strings.Contains(get("/robots.txt"), "Disallow: /api/\n") {
		t.Error("robots.txt does not keep crawlers out of /api/")
	}
	var m struct {
		Locs []string `xml:"url>loc"`
	}
	if err := xml.Unmarshal([]byte(get("/sitemap.xml")), &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Locs) != 1 || m.Locs[0] != home {
		t.Errorf("sitemap lists %v, want only %s", m.Locs, home)
	}
	page := get("/")
	for _, want := range []string{`<link rel="canonical" href="` + home + `">`, `<meta name="description" content="`} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %s", want)
		}
	}
}
