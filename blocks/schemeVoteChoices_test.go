package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// Every scheme a vote may name gives a vote the nonce shape accepts
// (oqs.CanonicalVote), paused or not: the choices the front ends offer can
// never make the node's nonces invalid.
func TestSchemeVoteChoicesGiveCanonicalVotes(t *testing.T) {
	for _, primary := range []bool{true, false} {
		names := SchemeVoteChoices(primary, "", "")
		if len(names) == 0 {
			t.Fatalf("primary %v: no choices", primary)
		}
		for _, n := range names {
			cfg, err := oqs.GenerateEncConfig(n)
			if err != nil {
				t.Fatalf("%s: %v", n, err)
			}
			for _, paused := range []bool{true, false} {
				b, err := oqs.GenerateBytesFromParams(cfg.SigName, cfg.PubKeyLength, cfg.PrivateKeyLength, cfg.SignatureLength, paused)
				if err != nil || !oqs.CanonicalVote(b) {
					t.Errorf("%s (paused %v): not a canonical vote (%v)", n, paused, err)
				}
			}
		}
	}
	for _, n := range SchemeVoteChoices(true, "", "") {
		if n == "cross-rsdp-128-fast" {
			t.Error("a primary that does not fit the handshake is offered")
		}
	}
	if got := SchemeVoteChoices(false, "ML-DSA-44", "MAYO-2"); contains(got, "ML-DSA-44") || contains(got, "MAYO-2") {
		t.Error("a scheme in force is offered as a replacement")
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
