package handlers

import (
	"net/http"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// WEB-14: the opening suppression was an in-memory 2-minute map, so after a
// restart of the website, or with the first opening still pooled past 2
// minutes, a second opening was sent - landing as a commitment change: a
// second fee and a restarted maturity of the recovery commitment. The opening
// sent is recorded in users.json, and no other is sent while the node holds
// it or it can still land.
func TestOpeningNotResentWhileTheFirstCanLand(t *testing.T) {
	newEmailTestEnv(t)
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, `{}`)
	if err := Users.Create("alice", "password123", "wd-alice", wl.MainAddress.GetHex(), "alice@example.com"); err != nil {
		t.Fatal(err)
	}
	loc, height := "memory_main", int64(10)
	welcomeLookupFunc = func(common.Hash) (string, int64, error) { return loc, height, nil }
	restart := func() {
		openingMu.Lock()
		openingInFlight = map[[common.AddressLength]byte]openingRecord{}
		openingMu.Unlock()
	}
	t.Cleanup(restart)
	send := func() {
		t.Helper()
		body := `{"recipient":"0x` + strings.Repeat("ab", common.AddressLength) + `","amount":"1"}`
		if rec := postAs(wl, "/api/send", body, SendTransaction); rec.Code != http.StatusConflict {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
	}

	send()
	if len(node.sent()) != 1 {
		t.Fatalf("%d transactions sent, want the opening", len(node.sent()))
	}
	first := node.sent()[0]
	if e := Users.GetEntry("alice"); e.OpeningTxHash != first.Hash.GetHex() || e.OpeningTxHeight != first.Height {
		t.Fatalf("opening not recorded: %+v", e)
	}

	restart()
	send() // the node holds the first one
	loc = ""
	send() // unknown to the node, but inside its height window
	if n := len(node.sent()); n != 1 {
		t.Fatalf("%d openings sent while the first could still land", n)
	}

	height = first.Height + common.MaxTransactionAgeBlocks + common.MaxForkRewindDepth + 1
	restart()
	send() // it can no longer land: a new one
	if n := len(node.sent()); n != 2 {
		t.Fatalf("%d openings sent after the first's window passed, want 2", n)
	}
	if e := Users.GetEntry("alice"); e.OpeningTxHash != node.sent()[1].Hash.GetHex() {
		t.Fatal("the new opening was not recorded")
	}
}

// An opening that never landed is sent again only once no fork rewind can
// bring back a block including it: blocked at stamp + 8768 (8640 + 128),
// sent again at stamp + 8769.
func TestOpeningRetryWaitsOutAForkRewind(t *testing.T) {
	newEmailTestEnv(t)
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, `{}`)
	if err := Users.Create("alice", "password123", "wd-alice", wl.MainAddress.GetHex(), "alice@example.com"); err != nil {
		t.Fatal(err)
	}
	height := int64(10)
	welcomeLookupFunc = func(common.Hash) (string, int64, error) { return "", height, nil }
	restart := func() {
		openingMu.Lock()
		openingInFlight = map[[common.AddressLength]byte]openingRecord{}
		openingMu.Unlock()
	}
	t.Cleanup(restart)
	send := func() {
		t.Helper()
		body := `{"recipient":"0x` + strings.Repeat("ab", common.AddressLength) + `","amount":"1"}`
		if rec := postAs(wl, "/api/send", body, SendTransaction); rec.Code != http.StatusConflict {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
	}
	send()
	first := node.sent()[0]
	height = first.Height + 8768
	restart()
	send()
	if n := len(node.sent()); n != 1 {
		t.Fatalf("%d openings sent at stamp + 8768, where a rewind can still include the first", n)
	}
	height++
	restart()
	send()
	if n := len(node.sent()); n != 2 {
		t.Fatalf("%d openings sent at stamp + 8769, want 2", n)
	}
}
