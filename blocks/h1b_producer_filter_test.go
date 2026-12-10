package blocks

import (
	"github.com/qwid-org/qwid-node/account"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Audit 2026-12-04 H1, carried as H1b. Validators authenticate embedded
// proofs and attestations against the parent's key registry (H1). The
// producer filters must apply the same rule to the nonces it has STORED: a
// nonce signed and stored before the parent block superseded (or voided) its
// signer's key still decodes and still names an authorised signer, so
// without the check every candidate would embed it, every candidate would be
// rejected, and the chain would stall until the nonce aged out.

// Block 101 registers a newer primary key k2 for validator V; the producer
// of 102 holds V's oracle proof signed with the superseded k1 and one signed
// with k2.
func TestH1bProducerDropsOracleProofWithKeySupersededByParent(t *testing.T) {
	logger.InitLogger()
	v := primaryOnlyStageBKey(t)
	h1Validator(t, v)
	k2 := otherPrimaryKey(t)
	parent := parentAt(t, 101)
	if err := registerPubKey(enclosed(t, k2, v.addr, true), 101, 1, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	stale := pricedNonce(t, v, 102, 0)
	fresh := pricedNonce(t, asIdentity(k2, v.addr), 102, 0)

	got := AuthorizedOracleProofs([][]byte{stale.GetBytes(), fresh.GetBytes()}, parent)
	if len(got) != 1 || string(got[0]) != string(fresh.GetBytes()) {
		t.Fatalf("the producer filter kept %d proof(s); want only the one signed with the key in force after the parent", len(got))
	}
	// The block the producer builds from the filter's output is valid.
	blk := h1Block(parent, v, []transactionsDefinition.Transaction{fresh}, nil)
	if err := h1Precheck(blk, parent); err != nil {
		t.Fatalf("control: the candidate built from the filter's output is refused: %v", err)
	}
}

// The attestation of block 102 is signed with V's primary key k1, superseded
// by k2 in block 101.
func TestH1bProducerDropsAttestationWithKeySupersededByParent(t *testing.T) {
	logger.InitLogger()
	withAttestationsEnabled(t)
	v := primaryOnlyStageBKey(t)
	h1Validator(t, v)
	k2 := otherPrimaryKey(t)
	parent := parentAt(t, 101)
	parent.BlockHash = common.Hash{0x11}
	if err := registerPubKey(enclosed(t, k2, v.addr, true), 101, 1, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	stale := attestationFor(t, v, 5, 102, parent.BlockHash)
	fresh := attestationFor(t, asIdentity(k2, v.addr), 5, 102, parent.BlockHash)

	if got := AuthorizedAttestations(account.LiveView(102), [][]byte{stale}, parent, 102, 1, parent.GetHeader().Encryption1, parent.GetHeader().Encryption2); len(got) != 0 {
		t.Fatal("the producer filter kept an attestation signed with a key the parent superseded")
	}
	if got := AuthorizedAttestations(account.LiveView(102), [][]byte{fresh}, parent, 102, 1, parent.GetHeader().Encryption1, parent.GetHeader().Encryption2); len(got) != 1 {
		t.Fatal("control: the producer filter dropped an attestation signed with the key in force")
	}
}
