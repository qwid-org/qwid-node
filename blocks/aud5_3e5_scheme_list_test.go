package blocks

import (
	"bytes"
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// Stage 3E section 5: only schemes of oqs.FixedLengthSignatureSchemes may be
// voted in. A replacement by a variable-length scheme is refused by the shape
// rule - the precheck and binding check (VerifyEncryptionVotes) and the
// producer (EncryptionChangeRefusal) alike, with one error class - whatever
// the votes.
func TestVariableLengthSchemeRefused(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t) // the shape rule reads the retired schemes (stage 3E section 8b)
	cases := []struct {
		name    string
		parent  Block
		block   Block
		want    []byte
		primary bool
	}{
		{
			name:   "the spare replaced by Falcon-512",
			parent: blockWithEnc(99, schemeCfg(t, "Falcon-padded-512", false), schemeCfg(t, "MAYO-2", true)),
			block:  blockWithEnc(100, schemeCfg(t, "Falcon-padded-512", false), schemeCfg(t, "Falcon-512", true)),
			want:   schemeCfg(t, "Falcon-512", true),
		},
		{
			name:    "the primary replaced by Falcon-1024",
			parent:  blockWithEnc(99, schemeCfg(t, "Falcon-padded-512", true), schemeCfg(t, "MAYO-2", false)),
			block:   blockWithEnc(100, schemeCfg(t, "Falcon-1024", true), schemeCfg(t, "MAYO-2", false)),
			want:    schemeCfg(t, "Falcon-1024", true),
			primary: true,
		},
	}
	for _, c := range cases {
		if _, err := checkEncryptionChangeShape(c.want, c.parent, c.primary, 100); !errors.Is(err, errVariableLengthScheme) {
			t.Errorf("%s: checkEncryptionChangeShape = %v, want errVariableLengthScheme", c.name, err)
		}
		if err := EncryptionChangeRefusal(nil, c.parent, c.want, c.primary, 100, common.Address{}); !errors.Is(err, errVariableLengthScheme) {
			t.Errorf("%s: EncryptionChangeRefusal (producer) = %v, want errVariableLengthScheme", c.name, err)
		}
		if err := VerifyEncryptionVotes(c.block, c.parent); !errors.Is(err, errVariableLengthScheme) {
			t.Errorf("%s: VerifyEncryptionVotes (binding) = %v, want errVariableLengthScheme", c.name, err)
		}
	}
	// A fixed-length replacement of another family passes the shape rule.
	parent := blockWithEnc(99, schemeCfg(t, "Falcon-padded-512", true), schemeCfg(t, "MAYO-2", false))
	if changed, err := checkEncryptionChangeShape(schemeCfg(t, "ML-DSA-44", true), parent, true, 100); err != nil || !changed {
		t.Fatalf("control: a replacement by ML-DSA-44: changed=%v err=%v", changed, err)
	}
}

// The address reveal's old signature carries no flag; it must be exactly the
// named retired scheme's signature length. A Falcon-padded signature with its
// trailing zeros removed, which liboqs verifies, is refused, and so is one
// byte short.
func TestAddressRevealOldSignatureLength(t *testing.T) {
	logger.InitLogger()
	o := newAddressOpening(t)
	o.bind(t, o.old.pub, o.newKey.addr, common.RecoveryBindDelayBlocks)
	var oldSig []byte
	for i := 0; i < 200 && (len(oldSig) == 0 || oldSig[len(oldSig)-1] != 0); i++ {
		oldSig = o.oldSignature(t, o.old)
	}
	if oldSig[len(oldSig)-1] != 0 {
		t.Fatal("no old signature ending in a zero byte in 200 draws")
	}
	if !verifyNow(o.reveal(t, o.old, oldSig, o.newKey)) {
		t.Fatal("control: the canonical address reveal is refused")
	}
	for name, sig := range map[string][]byte{
		"one byte short":             oldSig[:len(oldSig)-1],
		"its trailing zeros removed": bytes.TrimRight(oldSig, "\x00"),
	} {
		if verifyNow(o.reveal(t, o.old, append([]byte(nil), sig...), o.newKey)) {
			t.Errorf("an address reveal whose old signature has %s verifies", name)
		}
	}
}
