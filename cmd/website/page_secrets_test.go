package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The page keeps no password once it no longer needs it: login, registration
// and wallet completion take the password out of its field when they read it,
// and every password field is emptied on logout and on any HTTP 401. No
// browser runs here: this pins the page's wiring.

var (
	passwordInput = regexp.MustCompile(`<input type="password" id="([^"]+)"`)
	quotedName    = regexp.MustCompile(`'([A-Za-z0-9-]+)'`)
)

// functionBody returns the body of the top-level function declared by decl:
// the text up to the first line that closes it at the declaration's indent
// ("" and an error when there is none, so every later check still reports).
func functionBody(t *testing.T, script, decl string) string {
	t.Helper()
	i := strings.Index(script, decl)
	if i < 0 {
		t.Errorf("index.html lacks %s", decl)
		return ""
	}
	line := script[strings.LastIndex(script[:i], "\n")+1 : i]
	end := strings.Index(script[i:], "\n"+line+"}\n")
	if end < 0 {
		t.Errorf("index.html: %s has no closing line", decl)
		return ""
	}
	return script[i : i+end]
}

func firstStatement(body, decl string) string {
	rest := strings.TrimPrefix(body, decl)
	for _, line := range strings.Split(rest, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line == "{" {
			continue
		}
		return line
	}
	return ""
}

func TestPageClearsItsPasswords(t *testing.T) {
	pageBytes, err := os.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(pageBytes)

	takeSecret := functionBody(t, page, "function takeSecret(id) {")
	for _, want := range []string{`const value = field.value;`, `field.value = '';`, `return value;`} {
		if !strings.Contains(takeSecret, want) {
			t.Errorf("takeSecret lacks %s", want)
		}
	}
	for _, spec := range []struct{ decl, id string }{
		{"async function login() {", "auth-password"},
		{"async function register() {", "auth-password"},
		{"async function completeWallet() {", "keys-complete-password"},
	} {
		body := functionBody(t, page, spec.decl)
		take := "takeSecret('" + spec.id + "')"
		takeAt, reqAt := strings.Index(body, take), strings.Index(body, "api(")
		if takeAt < 0 || reqAt < 0 || takeAt > reqAt {
			t.Errorf("%s does not take the password out of %s before the request", spec.decl, spec.id)
		}
	}
	register := functionBody(t, page, "async function register() {")
	takeAt := strings.Index(register, "takeSecret('auth-password')")
	lenAt := strings.Index(register, "password.length < 8")
	reqAt := strings.Index(register, "api(")
	if takeAt < 0 || lenAt < 0 || reqAt < 0 || takeAt > lenAt || lenAt > reqAt {
		t.Error("register does not check the length of the password it read, before the request")
	}

	clear := functionBody(t, page, "function clearPasswordFields() {")
	ids := passwordInput.FindAllStringSubmatch(page, -1)
	if len(ids) == 0 {
		t.Fatal("index.html has no password field")
	}
	inPage := map[string]bool{}
	for _, m := range ids {
		inPage[m[1]] = true
		if !strings.Contains(clear, `'`+m[1]+`'`) {
			t.Errorf("clearPasswordFields does not empty %s", m[1])
		}
	}
	for _, m := range quotedName.FindAllStringSubmatch(clear, -1) {
		if !inPage[m[1]] {
			t.Errorf("clearPasswordFields names %s, which is no password field of the page", m[1])
		}
	}

	apiBody := functionBody(t, page, "async function api(url, opts) {")
	statusAt, clearAt := strings.Index(apiBody, "res.status === 401"), strings.Index(apiBody, "clearPasswordFields()")
	if statusAt < 0 || clearAt < 0 || clearAt < statusAt {
		t.Error("api does not empty the password fields on an HTTP 401")
	}
	logout := functionBody(t, page, "async function logout() {")
	if firstStatement(logout, "async function logout() {") != "clearPasswordFields();" {
		t.Error("logout does not empty the password fields first")
	}

	// A password change still clears its own fields when the dialog closes.
	closed := functionBody(t, page, "function closeChangePassword() {")
	for _, id := range []string{"pwd-current", "pwd-new", "pwd-confirm"} {
		if !strings.Contains(closed, `getElementById('`+id+`').value = '';`) {
			t.Errorf("closeChangePassword no longer empties %s", id)
		}
	}
}
