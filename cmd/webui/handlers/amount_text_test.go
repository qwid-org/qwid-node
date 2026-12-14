package handlers

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// R2-WEB-05: the web UI's send and staking handlers take the typed text and
// parse it exactly; the lock checks compare the parsed base units.
func TestWebUISendAndStakeParseTypedText(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	node := startKeyNodeStub(t, pubaWith(wl.Account1.Address.GetBytes(), wl.Account2.Address.GetBytes(), nil))
	send := func(body string) (int, string) {
		rec := httptest.NewRecorder()
		SendTransaction(rec, httptest.NewRequest("POST", "/api/send", strings.NewReader(body)))
		return rec.Code, rec.Body.String()
	}
	to := `"recipient":"0x` + strings.Repeat("ab", 20) + `"`
	for body, want := range map[string]string{
		`{` + to + `,"amount":"abc"}`:                                                   "Amount",
		`{` + to + `,"amount":"1e3"}`:                                                   "Amount",
		`{` + to + `,"amount":"1","lockedAmount":"1.00000001"}`:                         "Locked amount cannot be larger",
		`{` + to + `,"amount":"1","lockedAmount":"0.5","releasePerBlock":"0.50000001"}`: "Release per block cannot be larger",
		`{` + to + `,"amount":"1","lockedAmount":"x"}`:                                  "LockedAmount",
	} {
		if code, out := send(body); code != 400 || !strings.Contains(out, want) {
			t.Fatalf("%s: %d %s, want 400 %q", body, code, out, want)
		}
	}
	if code, out := send(`{` + to + `,"amount":"0.1"}`); code != 200 {
		t.Fatalf("0.1: %d %s", code, out)
	}
	if sent := node.sent(); len(sent) != 1 || sent[0].TxData.Amount != 10000000 {
		t.Fatalf("sent %+v, want one transfer of 10000000", sent)
	}
	for _, amount := range []string{`"0"`, `"1e3"`, `""`, `"-5"`} {
		rec := httptest.NewRecorder()
		ExecuteStaking(rec, httptest.NewRequest("POST", "/api/staking/execute",
			strings.NewReader(`{"action":"stake","delegatedAccount":"1","amount":`+amount+`}`)))
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "mount") {
			t.Fatalf("stake %s: %d %s, want 400", amount, rec.Code, rec.Body.String())
		}
	}
	if len(node.sent()) != 1 {
		t.Fatal("a refused request was sent")
	}
}
