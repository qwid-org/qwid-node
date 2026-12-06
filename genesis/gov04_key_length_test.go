package genesis

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// GOV-04: genesis judges its keys' lengths against its own schemes (the
// compiled defaults), never against the process-wide configuration - a node
// that has followed the chain through scheme changes holds other ones.
func TestGOV04GenesisKeyLengthsFollowGenesisSchemes(t *testing.T) {
	c1, c2 := oqs.NewConfigEnc1(), oqs.NewConfigEnc2()
	old, err := oqs.GenerateEncConfig("MAYO-1")
	if err != nil {
		t.Skipf("liboqs has no MAYO-1: %v", err)
	}
	other, err := oqs.GenerateEncConfig("Falcon-1024")
	if err != nil {
		t.Skipf("liboqs has no Falcon-1024: %v", err)
	}
	p, pl, ppriv, psig, pp := common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), common.IsPaused()
	s, sl, spriv, ssig := common.SigName2(), common.PubKeyLength2(), common.PrivateKeyLength2(), common.SignatureLength2()
	t.Cleanup(func() {
		for i := 0; i < 2; i++ {
			common.SetEncryption(p, pl, ppriv, psig, pp, true)
			common.SetEncryption(s, sl, spriv, ssig, false, false)
		}
	})
	// The process runs Falcon-1024 as its primary and went MAYO-1 -> the
	// default spare: neither Falcon-1024 nor MAYO-1 is genesis's.
	common.SetEncryption(other.SigName, other.PubKeyLength, other.PrivateKeyLength, other.SignatureLength, false, true)
	common.SetEncryption(old.SigName, old.PubKeyLength, old.PrivateKeyLength, old.SignatureLength, false, false)
	common.SetEncryption(c2.SigName, c2.PubKeyLength, c2.PrivateKeyLength, c2.SignatureLength, false, false)

	key := func(n int, fill byte) string { return hex.EncodeToString(bytes.Repeat([]byte{fill}, n)) }
	if _, err := IdentityFromKeys(key(c1.PubKeyLength, 1), key(c2.PubKeyLength, 2)); err != nil {
		t.Fatalf("keys of genesis's own schemes were refused: %v", err)
	}
	if _, err := IdentityFromKeys(key(c1.PubKeyLength, 1), key(old.PubKeyLength, 2)); err == nil {
		t.Fatal("a second key of the length the process remembers as the spare's previous scheme was accepted")
	}
	if _, err := IdentityFromKeys(key(other.PubKeyLength, 1), key(c2.PubKeyLength, 2)); err == nil {
		t.Fatal("a first key of the process's current primary scheme, not genesis's, was accepted")
	}
}
