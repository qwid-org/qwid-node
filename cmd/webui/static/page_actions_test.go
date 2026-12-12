package static

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The page carries no inline handler (WEBUI-CSP): an element names the
// function it runs in data-click, data-change or data-enter, and wallet.js
// binds it at load through window[name]. A name that is not a top-level
// function of wallet.js stops the script at load; an id the script looks up
// that the page lacks breaks that action at its first use. No browser runs
// here: this pins the page's wiring.

var (
	pageAction  = regexp.MustCompile(`\sdata-(click|change|enter)="([^"]*)"`)
	elementByID = regexp.MustCompile(`getElementById\(\s*['"]([^'"]+)['"]\s*\)`)
)

func readPage(t *testing.T) (page, script string) {
	t.Helper()
	p, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	s, err := os.ReadFile("wallet.js")
	if err != nil {
		t.Fatal(err)
	}
	return string(p), string(s)
}

func TestPageActionsAreTopLevelFunctions(t *testing.T) {
	page, script := readPage(t)
	// Top level is the indentation of the script's first line.
	indent := script[:len(script)-len(strings.TrimLeft(script, " "))]
	actions := pageAction.FindAllStringSubmatch(page, -1)
	if len(actions) == 0 {
		t.Fatal("index.html names no page action")
	}
	for _, a := range actions {
		decl := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(indent) + `(async )?function ` + regexp.QuoteMeta(a[2]) + `\(`)
		if !decl.MatchString(script) {
			t.Errorf("index.html data-%s=%q: wallet.js declares no top-level function %s", a[1], a[2], a[2])
		}
	}
}

func TestElementsTheScriptLooksUpExist(t *testing.T) {
	page, script := readPage(t)
	ids := elementByID.FindAllStringSubmatch(script, -1)
	if len(ids) == 0 {
		t.Fatal("wallet.js looks up no element by id")
	}
	for _, m := range ids {
		if !regexp.MustCompile(`\sid=["']` + regexp.QuoteMeta(m[1]) + `["']`).MatchString(page) {
			t.Errorf("wallet.js looks up id %q, which index.html lacks", m[1])
		}
	}
}
