package serverrpc

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
)

// TestChainRunsOnSphincsPair (protocol 3G-1): a chain whose two schemes are
// the hash-based SPHINCS+ 128s variants - one public-key length, 32 bytes,
// which the rules of before 3G-1 could not tell apart - produces a block
// through the live application path (header signature, state root, lottery,
// transfers) and applies a transfer signed with the primary. The three-node
// harness takes its schemes from the build's defaults, so this is the run of
// a chain on a SPHINCS+ pair.
func TestChainRunsOnSphincsPair(t *testing.T) {
	const primary, spare = "SPHINCS+-SHA2-128s-simple", "SPHINCS+-SHAKE-128s-simple"
	c1, err := oqs.GenerateEncConfig(primary)
	if err != nil {
		t.Skipf("liboqs has no %s: %v", primary, err)
	}
	c2, err := oqs.GenerateEncConfig(spare)
	if err != nil {
		t.Skipf("liboqs has no %s: %v", spare, err)
	}
	if c1.PubKeyLength != c2.PubKeyLength {
		t.Fatalf("setup: the pair no longer shares a key length (%d, %d)", c1.PubKeyLength, c2.PubKeyLength)
	}
	p, pl, ppriv, psig, pp := common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), common.IsPaused()
	s, sl, spriv, ssig, sp := common.SigName2(), common.PubKeyLength2(), common.PrivateKeyLength2(), common.SignatureLength2(), common.IsPaused2()
	t.Cleanup(func() {
		common.SetEncryption(p, pl, ppriv, psig, pp, true)
		common.SetEncryption(s, sl, spriv, ssig, sp, false)
	})
	common.SetEncryption(primary, c1.PubKeyLength, c1.PrivateKeyLength, c1.SignatureLength, false, true)
	common.SetEncryption(spare, c2.PubKeyLength, c2.PrivateKeyLength, c2.SignatureLength, true, false)

	onChainDB(t)
	c := wiredchain.New(t)
	recipient := addressEndingIn(0x77)
	before := account.GetBalance(recipient.ByteValue)
	tx, bl, parent := appliedTransfer(t, c)
	if got := bl.GetHeader().Height; got != parent.GetHeader().Height+1 {
		t.Fatalf("block height %d after parent %d", got, parent.GetHeader().Height)
	}
	n1, n2, _, _, err := bl.GetSigNames()
	if err != nil || n1 != primary || n2 != spare {
		t.Fatalf("the block's schemes are %q, %q (%v)", n1, n2, err)
	}
	if sig := tx.GetSignature().GetBytes(); len(sig) != 1+c1.SignatureLength {
		t.Fatalf("the transfer's signature is %d bytes, want %d", len(sig), 1+c1.SignatureLength)
	}
	if got := account.GetBalance(recipient.ByteValue); got != before+1_000_000 {
		t.Fatalf("recipient balance %d, want %d", got, before+1_000_000)
	}
	// A second block on top: the chain goes on.
	if next := c.Next(t); next.GetHeader().Height != bl.GetHeader().Height+1 {
		t.Fatal("no second block")
	}
}
