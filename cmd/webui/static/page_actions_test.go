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

// The binder itself: without it every page action is dead, and no test above
// would notice. It pins the wiring the actions rely on - each element bound,
// the function called with its data-arg or nothing, Enter judged on keyup.
func TestScriptBindsThePageActions(t *testing.T) {
	_, script := readPage(t)
	for _, want := range []string{
		`document.querySelectorAll('[data-click],[data-change],[data-enter]').forEach(el => {`,
		`const fn = window[name];`,
		`if (typeof fn !== 'function') throw new Error('page action ' + name + ' is not a function');`,
		`if (arg === null) fn(); else fn(arg);`,
		`bind('data-click', 'click', () => true);`,
		`bind('data-change', 'change', () => true);`,
		`bind('data-enter', 'keyup', event => event.key === 'Enter');`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("wallet.js lacks %s", want)
		}
	}
}
