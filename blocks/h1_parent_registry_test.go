package blocks

import (
	"github.com/qwid-org/qwid-node/internal/testkeys"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Audit 2026-12-04 H1. Batched sync runs CheckBaseBlock on every block of a
// batch against the registry as it was BEFORE the batch, and the ordered apply
// pass (VerifyStakeDependent) used to re-check only who signed an embedded
// proof, reusing the first pass's signature verdict. A block h+1 of the batch
// that registers a newer key for a validator, or marks a scheme broken and so
// voids one of its keys, changes which key verifies that validator's nonces
// from h+1 on - but the batch had already accepted block h+2 carrying a proof
// signed with the superseded or voided key, which every live or single-block
// node rejects.
//
// Each test plays one chain through the three verdicts:
//   - batch first pass: the parent's registry change is not applied yet, the
//     precheck accepts (that is the divergence, kept as a precheck);
//   - live / single block: the parent's change is applied, the precheck
//     rejects;
//   - apply pass: VerifyStakeDependent, with the parent's change applied, must
//     reject as well - the final authentication against the parent's registry.
// A proof signed with the key in force after the parent is the positive
// control: accepted by both.

// h1Precheck is the stake-independent authentication CheckBaseBlock runs.
func h1Precheck(blk, parent Block) error {
	if err := AuthenticateOracleProofs(blk, parent, parent.GetHeader().Height); err != nil {
		return err
	}
	return AuthenticateAttestations(blk, parent, parent.GetHeader().Height)
}

// h1Validator is a validator operating delegated account 1 with the node
// minimum staked since height 40, and the attester of account 5.
func h1Validator(t *testing.T, k stageBKey) {
	defer account.TakeWriterForTest()()

	t.Helper()
	initTestStaking()
	if err := account.Stake(k.addr.ByteValue, 1, common.MinStakingForNode, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	if err := account.Stake(k.addr.ByteValue, 5, common.MinStakingForAttester, 40, 2, true); err != nil {
		t.Fatal(err)
	}
	account.RecordTouchedOperatorCandidates(40)
}

// h1Block is a child of parent produced by k for delegated account 1,
// embedding the given oracle proofs (price data derived from all of them) and
// attestations.
func h1Block(parent Block, k stageBKey, proofs []transactionsDefinition.Transaction, atts [][]byte) Block {
	blk := blockWithProofs(parent, proofs...)
	blk.BaseBlock.BaseHeader.PreviousHash = parent.BlockHash
	blk.BaseBlock.BaseHeader.DelegatedAccount = common.GetDelegatedAccountAddress(1)
	blk.BaseBlock.BaseHeader.OperatorAccount = k.addr
	blk.BaseBlock.Attestations = atts
	return blk
}

// asIdentity is signer's key signing on behalf of identity.
func asIdentity(signer stageBKey, identity common.Address) stageBKey {
	return stageBKey{s: signer.s, pub: signer.pub, addr: identity}
}

// otherPrimaryKey generates another key of the primary scheme, of the same
// length as every primary key of an identity.
func otherPrimaryKey(t *testing.T) stageBKey {
	t.Helper()
	var k stageBKey
	if err := k.s.Init(common.SigName(), nil); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	var err error
	if k.pub, err = k.s.GenerateKeyPair(); err != nil {
		t.Fatal(err)
	}
	if k.addr, err = testkeys.ID(k.pub, true); err != nil {
		t.Fatal(err)
	}
	return k
}

// secondarySignedNonce is a zero-price nonce for delegated account 1 signed in
// the secondary slot by signer.
func secondarySignedNonce(t *testing.T, identity common.Address, signer stageBKey, height int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := *nonceTxFor(1, height, 0, 0)
	tx.TxParam = transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: identity, SendingTime: 1}
	tx.TxData.OptData = append(tx.TxData.OptData, common.BytesToLenAndBytes(nil)...)
	tx.TxData.OptData = append(tx.TxData.OptData, common.BytesToLenAndBytes(nil)...)
	signInAs(t, &tx, asIdentity(signer, identity), false, common.KindNonce)
	return tx
}

// h1Divergence plays one chain: blk (built on parent) must pass the batch
// first pass, before applyParent changes the registry as the parent block
// does; after it, a live node and the apply pass must both reject blk.
func h1Divergence(t *testing.T, blk, parent Block, applyParent func()) {
	t.Helper()
	if err := h1Precheck(blk, parent); err != nil {
		t.Fatalf("setup: the batch first pass (parent not applied yet) refused the block: %v", err)
	}
	applyParent()
	live := h1Precheck(blk, parent)
	if live == nil {
		t.Fatal("setup: a live node, on the parent's registry, accepted the block")
	}
	err := VerifyStakeDependent(blk, parent)
	if err == nil {
		t.Fatalf("the apply pass accepted a block a live node rejects (live: %v)", live)
	}
	if !strings.Contains(err.Error(), "authentication fails") {
		t.Fatalf("the apply pass rejected the block, but not for its proof's authentication: %v", err)
	}
}

// h1Accepted is the positive control: blk passes the live check and the
// apply pass.
func h1Accepted(t *testing.T, blk, parent Block) {
	t.Helper()
	if err := h1Precheck(blk, parent); err != nil {
		t.Fatalf("control: the live check refused the block: %v", err)
	}
	if err := VerifyStakeDependent(blk, parent); err != nil {
		t.Fatalf("control: the apply pass refused the block: %v", err)
	}
}

// Block 101 registers a newer primary key k2 for validator V; block 102
// embeds V's oracle proof signed with the superseded k1. Attestations off and
// on: the oracle proof rule does not depend on them.
func TestH1OracleProofWithKeySupersededByParent(t *testing.T) {
	logger.InitLogger()
	t.Run("attestations off", h1OracleProofWithKeySupersededByParent)
	t.Run("attestations on", func(t *testing.T) {
		withAttestationsEnabled(t)
		h1OracleProofWithKeySupersededByParent(t)
	})
}

func h1OracleProofWithKeySupersededByParent(t *testing.T) {
	v := primaryOnlyStageBKey(t)
	h1Validator(t, v)
	k2 := otherPrimaryKey(t)
	parent := parentAt(t, 101)

	stale := h1Block(parent, v, []transactionsDefinition.Transaction{pricedNonce(t, v, 102, 0)}, nil)
	h1Divergence(t, stale, parent, func() {
		if err := registerPubKey(enclosed(t, k2, v.addr, true), 101, 1, common.SigName(), common.SigName2()); err != nil {
			t.Fatal(err)
		}
	})

	fresh := h1Block(parent, v, []transactionsDefinition.Transaction{pricedNonce(t, asIdentity(k2, v.addr), 102, 0)}, nil)
	h1Accepted(t, fresh, parent)
}

// Block 101 pauses the primary - a scheme break - which voids V's spare s2,
// registered on the primary's word at 95; s1, the spare V has held since
// genesis, is in force again. Block 102 embeds V's proof signed with s2.
func TestH1OracleProofWithKeyVoidedByParent(t *testing.T) {
	logger.InitLogger()
	v := registeredStageBKey(t)
	h1Validator(t, v)
	s2 := secondaryKey(t)
	if err := registerPubKey(enclosed(t, s2, v.addr, false), 95, 1, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	parent := parentAt(t, 101)
	enc1, err := oqs.GenerateBytesFromParams(common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), true)
	if err != nil {
		t.Fatal(err)
	}
	parent.BaseBlock.BaseHeader.Encryption1 = enc1 // the primary paused

	stale := h1Block(parent, v, []transactionsDefinition.Transaction{secondarySignedNonce(t, v.addr, s2, 102)}, nil)
	h1Divergence(t, stale, parent, func() { pausePrimaryAt(t, 101) })

	fresh := h1Block(parent, v, []transactionsDefinition.Transaction{secondarySignedNonce(t, v.addr, *v.spare, 102)}, nil)
	h1Accepted(t, fresh, parent)
}

// Block 101 registers V's spare (a committed spare: in force at once, never
// voidable), so from 102 on V's price counts only dual-signed (ProofCounts).
// Block 102 embeds V's single-signed price and counts it in its price data.
func TestH1SingleSignedPriceAfterParentRegisteredTheSpare(t *testing.T) {
	logger.InitLogger()
	v := primaryOnlyStageBKey(t)
	h1Validator(t, v)
	spare := secondaryKey(t)
	parent := parentAt(t, 101)
	const price = 60_000

	stale := h1Block(parent, v, []transactionsDefinition.Transaction{pricedNonce(t, v, 102, price)}, nil)
	stale.BaseBlock.PriceOracle = price
	h1Divergence(t, stale, parent, func() {
		if err := registerPubKey(enclosed(t, spare, v.addr, false), 101, 0, common.SigName(), common.SigName2()); err != nil {
			t.Fatal(err)
		}
	})

	v.spare = &spare
	dual := pricedNonce(t, v, 102, price)
	signSecond(t, v, spare, &dual)
	fresh := h1Block(parent, v, []transactionsDefinition.Transaction{dual}, nil)
	fresh.BaseBlock.PriceOracle = price
	h1Accepted(t, fresh, parent)
}

// The attestation of block 102 is signed with V's primary key k1, superseded
// by k2 in block 101.
func TestH1AttestationWithKeySupersededByParent(t *testing.T) {
	logger.InitLogger()
	withAttestationsEnabled(t)
	v := primaryOnlyStageBKey(t)
	h1Validator(t, v)
	k2 := otherPrimaryKey(t)
	parent := parentAt(t, 101)
	parent.BlockHash = common.Hash{0x11}

	stale := h1Block(parent, v, nil, [][]byte{attestationFor(t, v, 5, 102, parent.BlockHash)})
	h1Divergence(t, stale, parent, func() {
		if err := registerPubKey(enclosed(t, k2, v.addr, true), 101, 1, common.SigName(), common.SigName2()); err != nil {
			t.Fatal(err)
		}
	})

	fresh := h1Block(parent, v, nil, [][]byte{attestationFor(t, asIdentity(k2, v.addr), 5, 102, parent.BlockHash)})
	h1Accepted(t, fresh, parent)
}
