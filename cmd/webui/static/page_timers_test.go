package static

import (
	"os"
	"strings"
	"testing"
)

// The page's timers mark their reads (header X-QWID-Background, which the
// session does not count as use); the recovery bind and reveal polls are not
// marked and keep the session holding the wallet that signs them. No browser runs here:
// this pins the page's wiring, the handlers' tests pin the session rule.
func TestTimersMarkTheirReadsAsBackground(t *testing.T) {
	b, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	for _, want := range []string{
		`if (background) options.headers['X-QWID-Background'] = '1';`,
		`setInterval(() => { if (walletLoaded) updateAccount(true); }, 3000);`,
		`dexRefreshTimer = setTimeout(() => updateDexToken(true), 10000);`,
		`api('/api/details?summary=1&hash=' + encodeURIComponent(hash), 'GET', null, true);`,
		`api('/api/recovery/bind?poll=1', 'POST', {});`,
		`api('/api/recovery/reveal?hash=' + encodeURIComponent(res.txHash) + priceQuery, 'POST', {});`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
}
