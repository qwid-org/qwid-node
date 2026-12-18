package serverrpc

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	nonceServices "github.com/qwid-org/qwid-node/services/nonceService"
)

// voteFor is a vote replacing the primary (slot 1) or the spare (slot 2)
// with the named scheme, as the wallets build it.
func voteFor(t *testing.T, voter common.Address, name string, primary bool) []byte {
	t.Helper()
	cfg, err := oqs.GenerateEncConfig(name)
	if err != nil {
		t.Fatalf("setup: %s: %v", name, err)
	}
	b, err := oqs.GenerateBytesFromParams(cfg.SigName, cfg.PubKeyLength, cfg.PrivateKeyLength, cfg.SignatureLength, true)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	out := append([]byte{}, voter.GetBytes()...)
	if primary {
		out = append(out, common.BytesToLenAndBytes(b)...)
		return append(out, common.BytesToLenAndBytes(nil)...)
	}
	out = append(out, common.BytesToLenAndBytes(nil)...)
	return append(out, common.BytesToLenAndBytes(b)...)
}

// Review 2026-12-18: a vote naming a scheme liboqs runs but the protocol's
// roster does not hold made every later nonce of this node invalid on every
// peer (oqs.CanonicalVote in the nonce shape): its peers charged and banned
// it and it produced nothing. The node refuses such a vote, and keeps what it
// broadcasts.
func TestVoteForASchemeOffTheRosterIsRefused(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	miner := addressEndingIn(41)
	withActiveWallet(t, miner)
	for _, c := range []struct {
		name    string
		primary bool
	}{
		{"Falcon-512", true},                 // variable signature length
		{"OV-Is", false},                     // an OV variant
		{"SPHINCS+-SHA2-256f-simple", false}, // not on the roster
		{"cross-rsdp-128-fast", true},        // on the roster, too large for the primary
	} {
		if _, err := oqs.GenerateEncConfig(c.name); err != nil {
			continue // not built into this liboqs
		}
		nonceServices.ResetToDefaultEncryptionOptData()
		before := append([]byte{}, nonceServices.EncryptionOptData...)
		reply := []byte{}
		handleVOTE(voteFor(t, miner, c.name, c.primary), &reply)
		if strings.Contains(string(reply), "successful") {
			t.Errorf("%s (primary %v): vote accepted", c.name, c.primary)
		}
		if string(nonceServices.EncryptionOptData) != string(before) {
			t.Errorf("%s: a refused vote changed what the node broadcasts", c.name)
		}
	}
}

func TestVoteForARosterSchemeIsAccepted(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	miner := addressEndingIn(41)
	withActiveWallet(t, miner)
	t.Cleanup(nonceServices.ResetToDefaultEncryptionOptData)
	reply := []byte{}
	handleVOTE(voteFor(t, miner, "ML-DSA-44", true), &reply)
	if !strings.Contains(string(reply), "successful") {
		t.Fatalf("a roster scheme was refused: %q", reply)
	}
}
