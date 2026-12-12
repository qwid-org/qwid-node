package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// A released account (its address taken over by a new registration) still
// logs in under its released id and may send. Its opening is recorded under
// that id, so neither a second request past the 2-minute in-memory window nor
// one after a restart sends a second opening while the first can land.
func TestReleasedAccountOpeningIsRecorded(t *testing.T) {
	newEmailTestEnv(t)
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, `{}`)
	const name = "alice@example.com"
	if err := Users.Create(name, "password123", "wd-alice", wl.MainAddress.GetHex(), name); err != nil {
		t.Fatal(err)
	}
	if ok, err := Users.ReleaseUnconfirmed(name, name, Users.GetEntry(name).CreatedAt); err != nil || !ok {
		t.Fatalf("release: %v %v", ok, err)
	}
	ids := Users.ReleasedIDs(name)
	if len(ids) != 1 {
		t.Fatalf("released ids %v", ids)
	}
	id := ids[0]
	welcomeLookupFunc = func(common.Hash) (string, int64, error) { return "", 10, nil }
	restart := func() {
		openingMu.Lock()
		openingInFlight = map[[common.AddressLength]byte]openingRecord{}
		openingMu.Unlock()
	}
	t.Cleanup(restart)
	send := func() {
		t.Helper()
		body := `{"recipient":"` + strings.Repeat("ab", common.AddressLength) + `","amount":"1"}`
		req := httptest.NewRequest("POST", "/api/send", strings.NewReader(body))
		req = req.WithContext(contextWithSession(req.Context(), &Session{Username: id, Wallet: wl}))
		rec := httptest.NewRecorder()
		SendTransaction(rec, req)
		if rec.Code != http.StatusConflict {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
	}

	send()
	if len(node.sent()) != 1 {
		t.Fatalf("%d transactions sent, want the opening", len(node.sent()))
	}
	first := node.sent()[0]
	if e := Users.GetEntry(id); e.OpeningTxHash != first.Hash.GetHex() || e.OpeningTxHeight != first.Height {
		t.Fatalf("opening of the released account not recorded under %s: %+v", id, e)
	}
	restart() // past the in-memory window
	send()
	if err := InitUserRegistry(WebsiteBasePath); err != nil { // a restart
		t.Fatal(err)
	}
	restart()
	send()
	if n := len(node.sent()); n != 1 {
		t.Fatalf("%d openings sent while the released account's first could still land", n)
	}
}

// An opening is sent only for a session whose account holds the wallet's
// address, and only with its record: a session of another account sends
// nothing, and the record refuses an empty or unknown account.
func TestOpeningNeedsTheAccountHoldingTheWallet(t *testing.T) {
	newEmailTestEnv(t)
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, `{}`)
	if err := Users.Create("alice", "password123", "wd-alice", strings.Repeat("00", common.AddressLength), "alice@example.com"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		openingMu.Lock()
		openingInFlight = map[[common.AddressLength]byte]openingRecord{}
		openingMu.Unlock()
	})
	body := `{"recipient":"` + strings.Repeat("ab", common.AddressLength) + `","amount":"1"}`
	if rec := postAs(wl, "/api/send", body, SendTransaction); rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if n := len(node.sent()); n != 0 {
		t.Fatalf("%d transactions sent for an account that does not hold the wallet", n)
	}
	for _, name := range []string{"", "nobody@example.com"} {
		if err := Users.RecordOpening(name, strings.Repeat("cd", 32), 7); err == nil {
			t.Fatalf("an opening recorded under %q", name)
		}
	}
}
