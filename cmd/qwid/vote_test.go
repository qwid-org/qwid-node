package main

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// slots splits a VOTE payload (after the voting account) into its two
// length-prefixed scheme records.
func slots(t *testing.T, p []byte) (one, two []byte) {
	t.Helper()
	one, rest, err := common.BytesWithLenToBytes(p)
	if err != nil {
		t.Fatal(err)
	}
	two, rest, err = common.BytesWithLenToBytes(rest)
	if err != nil || len(rest) != 0 {
		t.Fatalf("second slot: %v, %d bytes left", err, len(rest))
	}
	return one, two
}

func voted(t *testing.T, rec []byte) (string, bool) {
	t.Helper()
	if !oqs.CanonicalVote(rec) {
		t.Fatalf("vote record %x is not canonical: every nonce carrying it would be refused", rec)
	}
	name, _, _, _, paused, err := oqs.GenerateParamsEncryptionSchemesFromBytes(rec)
	if err != nil {
		t.Fatal(err)
	}
	return name, paused
}

func TestVotePayloads(t *testing.T) {
	const primary, spare = "Falcon-padded-512", "MAYO-2"
	for _, c := range []struct {
		action, scheme string
		slot           int
		name           string
		paused         bool
	}{
		{"pause-primary", "", 1, primary, true},
		{"unpause-primary", "", 1, primary, false},
		{"replace-primary", "ML-DSA-44", 1, "ML-DSA-44", true},
		{"replace-spare", "ML-DSA-65", 2, "ML-DSA-65", true},
	} {
		p, err := votePayload(c.action, c.scheme, primary, spare)
		if err != nil {
			t.Fatalf("%s %s: %v", c.action, c.scheme, err)
		}
		one, two := slots(t, p)
		rec, empty := one, two
		if c.slot == 2 {
			rec, empty = two, one
		}
		if len(empty) != 0 {
			t.Errorf("%s: the other slot carries %x, want nothing", c.action, empty)
		}
		if name, paused := voted(t, rec); name != c.name || paused != c.paused {
			t.Errorf("%s: voted %s paused=%v, want %s paused=%v", c.action, name, paused, c.name, c.paused)
		}
	}
}

func TestVoteRefusals(t *testing.T) {
	const primary, spare = "Falcon-padded-512", "MAYO-2"
	for _, c := range []struct{ action, scheme string }{
		{"replace-primary", ""},                    // no scheme named
		{"replace-spare", ""},                      // no scheme named
		{"replace-primary", "Falcon-512"},          // variable signature length: not on the roster
		{"replace-spare", "OV-Is"},                 // an OV variant: not on the roster
		{"replace-primary", "cross-rsdp-128-fast"}, // beyond the primary's handshake bound
		{"replace-primary", primary},               // already in force
		{"replace-spare", spare},                   // already in force
		{"pause-spare", ""},                        // the spare is never paused on its own
		{"pause-primary", "ML-DSA-44"},             // a pause names the primary in force, nothing else
		{"something", ""},
	} {
		if p, err := votePayload(c.action, c.scheme, primary, spare); err == nil {
			t.Errorf("%s %q accepted: %x", c.action, c.scheme, p)
		}
	}
}

func TestParseArgsReadsAVote(t *testing.T) {
	r, err := parseArgs([]string{"vote", "-action", "replace-spare", "-scheme", "ML-DSA-65", "-yes"})
	if err != nil || r.cmd != "vote" || r.voteAction != "replace-spare" || r.scheme != "ML-DSA-65" || !r.yes {
		t.Fatalf("vote parsed as %+v, %v", r, err)
	}
	if _, err := parseArgs([]string{"vote"}); err == nil {
		t.Fatal("vote without -action accepted")
	}
	if _, err := parseArgs([]string{"vote", "-action", "pause-primary", "-amount", "1"}); err == nil {
		t.Fatal("vote with -amount accepted")
	}
}
