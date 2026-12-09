package blocks

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Stage 3E section 5 (CRYPTOIMPL-02): a signature is flag || body, the flag
// exactly 0 (primary) or 1 (secondary) and the body exactly the slot scheme's
// signature length. Every verify site agrees: a valid secondary signature under
// any of the 254 other flags, and a valid signature one byte short (a
// Falcon-padded-512 body with a trailing zero removed, which liboqs accepts),
// verify nowhere. The RPC request and the handshake have the same test in
// their packages (rpc/server, tcpip).

// rawVariants are the non-canonical encodings of a valid flagged signature
// sig: under flags 2..255 (for a secondary signature), with its last byte
// removed, and with all its trailing zeros removed - for a Falcon-padded
// primary signature the form liboqs verifies.
func rawVariants(sig []byte) map[string][]byte {
	out := map[string][]byte{"one byte short": append([]byte(nil), sig[:len(sig)-1]...)}
	if trimmed := bytes.TrimRight(sig[1:], "\x00"); len(trimmed) < len(sig)-1 {
		out["with its trailing zeros removed"] = append([]byte{sig[0]}, trimmed...)
	}
	if sig[0] == 1 {
		for f := 2; f <= 255; f++ {
			b := append([]byte(nil), sig...)
			b[0] = byte(f)
			out[fmt.Sprintf("under flag %d", f)] = b
		}
	}
	return out
}

// signWithTrailingZero re-signs until the primary signature's last byte is 0
// (Falcon-padded pads with zeros; most draws end in one).
func signWithTrailingZero(t *testing.T, sign func() []byte) []byte {
	t.Helper()
	for i := 0; i < 200; i++ {
		if s := sign(); s[len(s)-1] == 0 {
			return s
		}
	}
	t.Fatal("no primary signature ending in a zero byte in 200 draws")
	return nil
}

func withSig(sig []byte, addr common.Address) common.Signature {
	return common.Signature{ByteValue: sig, Address: addr}
}

func TestSignatureFlagMustBeZeroOrOne(t *testing.T) {
	// Both slots live (this package's configuration pauses the spare): the
	// flag, not a pause, must be what refuses.
	k, parent := headerTestSetup(t)
	if k.spare == nil {
		t.Fatal("the test identity has no secondary key")
	}

	type site struct {
		name    string
		primary func() []byte // a valid primary-signed encoding
		spare   func() []byte // a valid secondary-signed encoding
		accepts func(sig []byte) bool
	}

	tx := tagTestTransfer(k, 5)
	nonce := tagTestNonce(k, 100)
	bl := signedTestBlock(t, k, 10, parent, common.Hash{})
	bh := bl.BaseBlock.BaseHeader
	headerMsg, err := bh.HeaderSigningMessage()
	if err != nil {
		t.Fatal(err)
	}
	signHeader := func(signer stageBKey, flag byte) []byte {
		raw, err := signer.s.Sign(headerMsg)
		if err != nil {
			t.Fatal(err)
		}
		return append([]byte{flag}, raw...)
	}
	fresh := secondaryKey(t)
	vouched := vouchedBy(t, k.addr, fresh, false, k, true)
	freshPrimary := freshPrimaryKey(t)
	vouchedPrimary := vouchedBy(t, k.addr, freshPrimary, true, k, true)

	sites := []site{
		{
			name: "transaction Verify",
			primary: func() []byte {
				c := tx
				signIn(t, &c, k, true)
				return c.Signature.GetBytes()
			},
			spare: func() []byte {
				c := tx
				signIn(t, &c, *k.spare, false)
				return c.Signature.GetBytes()
			},
			accepts: func(sig []byte) bool {
				c := tx
				if err := c.CalcHashAndSet(); err != nil {
					t.Fatal(err)
				}
				c.Signature = withSig(sig, k.addr)
				return c.Verify(common.SigName(), common.SigName2(), false, false)
			},
		},
		{
			// Validator nonces, oracle proofs and attestations are all
			// judged by VerifyNonce.
			name: "VerifyNonce",
			primary: func() []byte {
				c := nonce
				signInAs(t, &c, k, true, common.KindNonce)
				return c.Signature.GetBytes()
			},
			spare: func() []byte {
				c := nonce
				signInAs(t, &c, *k.spare, false, common.KindNonce)
				return c.Signature.GetBytes()
			},
			accepts: func(sig []byte) bool {
				c := nonce
				if err := c.CalcHashAndSet(); err != nil {
					t.Fatal(err)
				}
				c.Signature = withSig(sig, k.addr)
				return c.VerifyNonce(common.SigName(), common.SigName2(), len(sig) > 0 && sig[0] == 1, false)
			},
		},
		{
			name:    "header Verify",
			primary: func() []byte { return signHeader(k, 0) },
			spare:   func() []byte { return signHeader(*k.spare, 1) },
			accepts: func(sig []byte) bool {
				c := bh
				c.Signature = withSig(sig, k.addr)
				return c.Verify(common.SigName(), common.SigName2(), false, false)
			},
		},
		{
			name:    "key-possession proof",
			primary: func() []byte { return possession(t, k.addr, freshPrimary, true) },
			spare:   func() []byte { return possession(t, k.addr, fresh, false) },
			accepts: func(sig []byte) bool {
				c := vouched
				if len(sig) > 0 && sig[0] == 0 {
					c = vouchedPrimary
				}
				c.TxData.OptData = sig
				return c.KeyPossessionRefusal(common.SigName(), common.SigName2()) == nil
			},
		},
	}
	for _, s := range sites {
		spare := s.spare()
		if !s.accepts(spare) {
			t.Fatalf("%s: control: the canonical secondary signature is refused", s.name)
		}
		primary := signWithTrailingZero(t, s.primary)
		if !s.accepts(primary) {
			t.Fatalf("%s: control: the canonical primary signature is refused", s.name)
		}
		for name, v := range rawVariants(spare) {
			if s.accepts(v) {
				t.Errorf("%s: secondary signature %s is accepted", s.name, name)
			}
		}
		for name, v := range rawVariants(primary) {
			if s.accepts(v) {
				t.Errorf("%s: primary signature %s is accepted", s.name, name)
			}
		}
	}

	// The oracle proof's pause gate: with the primary paused only a
	// secondary-signed proof counts - flag 1, never "any non-zero flag".
	paused := blockWithEnc(99, schemeCfg(t, common.SigName(), true), schemeCfg(t, common.SigName2(), false))
	proof := nonce
	signInAs(t, &proof, *k.spare, false, common.KindNonce)
	if !ProofCounts(&proof, paused) {
		t.Fatal("control: a secondary-signed proof does not count under a paused primary")
	}
	bad := proof
	bad.Signature = withSig(append([]byte{2}, proof.Signature.GetBytes()[1:]...), k.addr)
	if ProofCounts(&bad, paused) {
		t.Error("a proof under flag 2 counts under a paused primary")
	}

	// Decoding refuses the flag already.
	var sig common.Signature
	if err := sig.Init(append([]byte{2}, spareBody(t, *k.spare)...), k.addr); err == nil {
		t.Error("common.Signature.Init accepts flag 2")
	}
}

func spareBody(t *testing.T, k stageBKey) []byte {
	t.Helper()
	raw, err := k.s.Sign([]byte("body"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
