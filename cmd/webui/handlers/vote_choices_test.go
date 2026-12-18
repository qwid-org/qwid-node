package handlers

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// Review 2026-12-18: the vote form took any name; a scheme off the protocol's
// roster made the node's every nonce invalid on its peers. The page now picks
// from the list the server gives, and the server refuses anything else before
// the node is asked.
func TestEncryptionStatusListsTheSchemesAVoteMayName(t *testing.T) {
	useWallet(t, identityTestWallet(t))
	startKeyNodeStub(t, `{}`)
	rec := call(GetEncryptionStatus, "GET", "/api/encryption-status", "")
	var got struct {
		PrimaryChoices   []string `json:"primaryChoices"`
		SecondaryChoices []string `json:"secondaryChoices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.PrimaryChoices) == 0 || len(got.SecondaryChoices) == 0 {
		t.Fatalf("no choices: %s", rec.Body.String())
	}
	for _, list := range [][]string{got.PrimaryChoices, got.SecondaryChoices} {
		for _, n := range list {
			if !oqs.ProtocolSchemeAllowed(n) || n == common.SigName() || n == common.SigName2() {
				t.Errorf("offered %q", n)
			}
		}
	}
	if slices.Contains(got.PrimaryChoices, "cross-rsdp-128-fast") {
		t.Error("offered a primary that does not fit the handshake")
	}
}

func TestVoteForASchemeOffTheListIsRefusedBeforeTheNode(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	n := startKeyNodeStub(t, `{}`)
	for _, body := range []string{
		`{"action":"replacePrimary","encryptionName":"Falcon-512"}`,
		`{"action":"replaceSecondary","encryptionName":"OV-Is"}`,
		`{"action":"replacePrimary","encryptionName":"cross-rsdp-128-fast"}`,
	} {
		rec := call(Vote, "POST", "/api/vote", body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "scheme") {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.calls["VOTE"] != 0 {
		t.Fatalf("the node was asked to vote %d time(s)", n.calls["VOTE"])
	}
}

// A pause names the primary in force whatever the replacement list shows:
// with a select there is always a scheme chosen, and a vote naming another
// scheme is a replacement.
func TestPauseVoteNamesThePrimaryInForce(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	n := startKeyNodeStub(t, `{}`)
	n.mu.Lock()
	n.vote = []byte("Voting for new encryption is successful")
	n.mu.Unlock()
	rec := call(Vote, "POST", "/api/vote", `{"action":"pausePrimary","encryptionName":"ML-DSA-44"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	n.mu.Lock()
	line := append([]byte{}, n.voteLine...)
	n.mu.Unlock()
	if !strings.Contains(string(line), common.SigName()) || strings.Contains(string(line), "ML-DSA-44") {
		t.Fatalf("the pause vote does not name the primary in force %q", common.SigName())
	}
}
