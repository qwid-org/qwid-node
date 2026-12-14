package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

// Replacing the account between the check and the record must leave the new
// account untouched and send nothing. The node answers STAT — after the
// address check, before the record — by releasing the name and registering
// it again.
func TestReplacedAccountKeepsNoOpening(t *testing.T) {
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, `{}`)
	aliceHolds(t, wl)
	clearOpenings(t)
	w2 := newOpeningTestWallet(t)
	oldGen := Users.GetEntry("alice").CreatedAt

	var hookErr string
	var snap UserEntry
	node.during = func(op string) {
		if op != "STAT" || snap.Address != "" || hookErr != "" {
			return
		}
		e := Users.GetEntry("alice")
		if e == nil {
			hookErr = "account gone before it could be replaced"
			return
		}
		if ok, err := Users.ReleaseUnconfirmed("alice", e.Email, e.CreatedAt); err != nil || !ok {
			hookErr = "release failed"
			return
		}
		if err := Users.Create("alice", "password123", "wd-alice-2", w2.MainAddress.GetHex(), "alice@example.com"); err != nil {
			hookErr = err.Error()
			return
		}
		Users.mu.Lock()
		Users.users["alice"].CreatedAt = "2000-01-01T00:00:00Z"
		Users.mu.Unlock()
		snap = *Users.GetEntry("alice")
	}

	openSend(t, wl)
	if hookErr != "" {
		t.Fatal(hookErr)
	}
	if snap.Address == "" {
		t.Fatal("the account was not replaced before the opening was recorded")
	}
	if snap.Address == wl.MainAddress.GetHex() || snap.CreatedAt == oldGen {
		t.Fatalf("replacement did not get a new address and generation: %+v", snap)
	}
	got := Users.GetEntry("alice")
	if got == nil || *got != snap {
		t.Fatalf("replaced account changed: got %+v want %+v", got, &snap)
	}
	if n := len(node.sent()); n != 0 {
		t.Fatalf("%d openings sent for an account that was replaced", n)
	}
}

// A refusal clears the opening it recorded. One recorded after that stays.
func TestRefusalKeepsANewerOpening(t *testing.T) {
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, `{}`)
	aliceHolds(t, wl)
	clearOpenings(t)
	newer := strings.Repeat("ef", 32)
	var recorded string
	node.tranReply = []byte("transaction rejected: refused")
	node.during = func(op string) {
		if op != "TRAN" {
			return
		}
		Users.mu.Lock()
		defer Users.mu.Unlock()
		e := Users.users["alice"]
		if e == nil {
			return
		}
		recorded = e.OpeningTxHash
		e.OpeningTxHash = newer
		e.OpeningTxHeight = 99
	}

	openSend(t, wl)
	e := Users.GetEntry("alice")
	if e == nil || e.OpeningTxHash != newer || e.OpeningTxHeight != 99 {
		hash, height := "", int64(0)
		if e != nil {
			hash, height = e.OpeningTxHash, e.OpeningTxHeight
		}
		t.Fatalf("newer opening %q at %d after a refusal of %q", hash, height, recorded)
	}
}

// The ordinary send records the opening and hands it to the node.
func TestOpeningIsRecordedAndSent(t *testing.T) {
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, `{}`)
	aliceHolds(t, wl)
	clearOpenings(t)

	rec := openSend(t, wl)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	txs := node.sent()
	if len(txs) != 1 {
		t.Fatalf("%d transactions sent, want the opening", len(txs))
	}
	e := Users.GetEntry("alice")
	if e.OpeningTxHash != txs[0].Hash.GetHex() || e.OpeningTxHeight != txs[0].Height {
		t.Fatalf("opening not recorded: %+v", e)
	}
}

func openSend(t *testing.T, wl *wallet.Wallet) *httptest.ResponseRecorder {
	t.Helper()
	body := `{"recipient":"0x` + strings.Repeat("ab", common.AddressLength) + `","amount":"1"}`
	return postAs(wl, "/api/send", body, SendTransaction)
}

func clearOpenings(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		openingMu.Lock()
		openingInFlight = map[[common.AddressLength]byte]openingRecord{}
		openingMu.Unlock()
	})
}
