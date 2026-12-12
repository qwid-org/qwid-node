package static

import (
	"regexp"
	"strings"
	"testing"
)

// The page keeps no password once it no longer needs it: the unlock password
// is taken out of its field when a load or create reads it, and every password
// field is emptied when the wallet locks - the Lock button, or a 401 after an
// idle expiry, a logout elsewhere or another session - so someone at the
// window cannot open the wallet again, or read the password, without typing
// it. No browser runs here: this pins the page's wiring.

var (
	passwordInput = regexp.MustCompile(`<input type="password" id="([^"]+)"`)
	quotedName    = regexp.MustCompile(`'([A-Za-z]+)'`)
)

// functionBody returns the body of the top-level function declared by decl:
// the text up to the first line that closes it at the declaration's indent
// ("" and an error when there is none, so every later check still reports).
func functionBody(t *testing.T, script, decl string) string {
	t.Helper()
	i := strings.Index(script, decl)
	if i < 0 {
		t.Errorf("wallet.js lacks %s", decl)
		return ""
	}
	line := script[strings.LastIndex(script[:i], "\n")+1 : i]
	end := strings.Index(script[i:], "\n"+line+"}\n")
	if end < 0 {
		t.Errorf("wallet.js: %s has no closing line", decl)
		return ""
	}
	return script[i : i+end]
}

func TestPageClearsItsPasswords(t *testing.T) {
	page, script := readPage(t)

	takeSecret := functionBody(t, script, "function takeSecret(id) {")
	for _, want := range []string{`const value = field.value;`, `field.value = '';`, `return value;`} {
		if !strings.Contains(takeSecret, want) {
			t.Errorf("takeSecret lacks %s", want)
		}
	}
	for _, decl := range []string{"async function loadWallet() {", "async function createWallet() {"} {
		if !strings.Contains(functionBody(t, script, decl), `const password = takeSecret('walletPassword');`) {
			t.Errorf("%s does not take the password out of its field", decl)
		}
	}
	if strings.Contains(script, `getElementById('walletPassword').value`) {
		t.Error("wallet.js reads walletPassword without emptying it")
	}

	clear := functionBody(t, script, "function clearPasswordFields() {")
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
	// A name with no field behind it would throw inside api() and lockWallet.
	for _, m := range quotedName.FindAllStringSubmatch(clear, -1) {
		if !inPage[m[1]] {
			t.Errorf("clearPasswordFields names %s, which is no password field of the page", m[1])
		}
	}

	expired := `if (res.status === 401 && walletLoaded) {
                walletLoaded = false;
                clearPasswordFields();`
	if !strings.Contains(functionBody(t, script, "async function api("), expired) {
		t.Error("a 401 that locks the page does not empty the password fields")
	}
	lock := functionBody(t, script, "async function lockWallet() {")
	clearAt, reloadAt := strings.Index(lock, "clearPasswordFields();"), strings.Index(lock, "location.reload();")
	if clearAt < 0 || reloadAt < 0 || clearAt > reloadAt {
		t.Error("lockWallet does not empty the password fields before it reloads")
	}
}
