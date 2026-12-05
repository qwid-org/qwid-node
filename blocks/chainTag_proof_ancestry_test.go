package blocks

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// GENESIS-03 (stage 2A): a validator nonce embedded in a block as an oracle
// proof must name, as its parent (OptData[8:40]), the hash of the containing
// block's ancestor at proof.Height-1. Without the rule a producer could embed
// nonces built on another branch - or another network's chain.

// ancestryNonce is a zero-price nonce of k for delegated account 1 at height,
// naming parent as the block it was built on.
func ancestryNonce(t *testing.T, k stageBKey, height int64, parent common.Hash) transactionsDefinition.Transaction {
	t.Helper()
	tx := *nonceTxFor(1, height, 0, 0)
	copy(tx.TxData.OptData[8:8+common.HashLength], parent.GetBytes())
	tx.TxParam = transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1}
	tx.TxData.OptData = append(tx.TxData.OptData, common.BytesToLenAndBytes(nil)...)
	tx.TxData.OptData = append(tx.TxData.OptData, common.BytesToLenAndBytes(nil)...)
	k.signNonce(t, &tx)
	return tx
}

// storeHashAt records hash as our stored chain's block at height (the
// by-height index the ancestry lookup reads).
func storeHashAt(t *testing.T, height int64, hash common.Hash) {
	t.Helper()
	key := append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(height)...)
	if err := database.MainDB.Put(key, hash.GetBytes()); err != nil {
		t.Fatal(err)
	}
}

func dropHashAt(t *testing.T, height int64) {
	t.Helper()
	key := append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(height)...)
	if err := database.MainDB.Delete(key); err != nil {
		t.Fatal(err)
	}
}

func withHeight(t *testing.T, h int64) {
	t.Helper()
	saved := common.GetHeight()
	common.SetHeight(h)
	t.Cleanup(func() { common.SetHeight(saved) })
}

func hashOf(b byte) common.Hash {
	return common.GetHashFromBytes(bytes.Repeat([]byte{b}, common.HashLength))
}

// ancestryApplyFixture: validator v operates delegated account 1; the parent
// is block 101 with hash P, and our stored chain holds A at 100.
func ancestryApplyFixture(t *testing.T) (stageBKey, Block) {
	t.Helper()
	logger.InitLogger()
	v := primaryOnlyStageBKey(t)
	h1Validator(t, v)
	parent := parentAt(t, 101)
	parent.BlockHash = hashOf(0x50)
	storeHashAt(t, 101, parent.BlockHash)
	storeHashAt(t, 100, hashOf(0xA0))
	return v, parent
}

func TestProofNamingOtherBranchRefused(t *testing.T) {
	v, parent := ancestryApplyFixture(t)
	cases := map[string]transactionsDefinition.Transaction{
		"proof for the block itself names another parent": ancestryNonce(t, v, 102, hashOf(0xEE)),
		"proof one back names another grandparent":        ancestryNonce(t, v, 101, hashOf(0xEE)),
	}
	for name, proof := range cases {
		blk := h1Block(parent, v, []transactionsDefinition.Transaction{proof}, nil)
		err := VerifyStakeDependent(blk, parent)
		if err == nil || !strings.Contains(err.Error(), "ancestor") {
			t.Fatalf("%s: VerifyStakeDependent = %v, want an ancestry refusal", name, err)
		}
	}
	// The apply pass is where every ancestor is stored: one it cannot read is
	// a refusal, not a skip.
	dropHashAt(t, 100)
	blk := h1Block(parent, v, []transactionsDefinition.Transaction{ancestryNonce(t, v, 101, hashOf(0xA0))}, nil)
	if err := VerifyStakeDependent(blk, parent); err == nil || !strings.Contains(err.Error(), "ancestor") {
		t.Fatalf("an ancestor missing from the stored chain: VerifyStakeDependent = %v, want a refusal", err)
	}
}

func TestProofNamingAncestorAccepted(t *testing.T) {
	v, parent := ancestryApplyFixture(t)
	oldest := parent.GetHeader().Height + 1 - common.OraclesHeightDistance
	storeHashAt(t, oldest-1, hashOf(0x0D))
	cases := map[string]transactionsDefinition.Transaction{
		"proof for the block itself names the parent": ancestryNonce(t, v, 102, parent.BlockHash),
		"proof one back names the grandparent":        ancestryNonce(t, v, 101, hashOf(0xA0)),
		"oldest allowed proof names its ancestor":     ancestryNonce(t, v, oldest, hashOf(0x0D)),
	}
	for name, proof := range cases {
		blk := h1Block(parent, v, []transactionsDefinition.Transaction{proof}, nil)
		if err := VerifyStakeDependent(blk, parent); err != nil {
			t.Fatalf("%s: refused: %v", name, err)
		}
	}
}

func TestProofHeightBelowOneRefused(t *testing.T) {
	logger.InitLogger()
	containing := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 1, PreviousHash: hashOf(0x01)}}}
	always := func(int64) ([]byte, bool) { return hashOf(0x01).GetBytes(), true }
	for _, h := range []int64{0, -1} {
		proof := *nonceTxFor(1, h, 0, 0)
		copy(proof.TxData.OptData[8:8+common.HashLength], hashOf(0x01).GetBytes())
		err := ProofAncestryRefusal(proof, containing, always)
		if err == nil {
			t.Fatalf("a proof at height %d was accepted", h)
		}
		if errors.Is(err, ErrProofAncestorUnknown) {
			t.Fatalf("a proof at height %d was reported as unknown, which the precheck would skip: %v", h, err)
		}
	}
}

// batchFixture: our tip is block 9 (stored), and a sync batch brings blocks
// 10 and 11, valid and held in memory only.
func batchFixture(t *testing.T) (stageBKey, Block, Block, Block) {
	t.Helper()
	logger.InitLogger()
	k, tip := headerTestSetup(t)
	storeHashAt(t, 9, tip.BlockHash)
	withHeight(t, 9)
	b10 := signedTestBlock(t, k, 10, tip, common.Hash{})
	resealParents[b10.BlockHash] = b10
	b11 := signedTestBlock(t, k, 11, b10, common.Hash{})
	resealParents[b11.BlockHash] = b11
	return k, tip, b10, b11
}

func withProof(t *testing.T, k stageBKey, blk Block, proof transactionsDefinition.Transaction) Block {
	t.Helper()
	blk.BaseBlock.OracleProofs = [][]byte{proof.GetBytes()}
	return resealTestBlock(t, k, blk)
}

func TestPrecheckSkipsProofWhoseAncestorIsNotStoredYet(t *testing.T) {
	k, tip, b10, b11 := batchFixture(t)
	// Block h+2 of the batch: its proofs name block h+1 (its parent, known
	// from its own header) or our stored tip.
	for name, proof := range map[string]transactionsDefinition.Transaction{
		"names the parent h+1": ancestryNonce(t, k, 11, b10.BlockHash),
		"names our tip h":      ancestryNonce(t, k, 10, tip.BlockHash),
	} {
		if _, err := CheckBaseBlock(withProof(t, k, b11, proof), b10, false); err != nil {
			t.Fatalf("block h+2, proof %s: refused: %v", name, err)
		}
	}
	// Block h+3: its proof names block h+1, which the batch has not stored
	// yet. Skipped - also when a stale record above our tip sits at h+1.
	b12 := signedTestBlock(t, k, 12, b11, common.Hash{})
	b12 = withProof(t, k, b12, ancestryNonce(t, k, 11, b10.BlockHash))
	if _, err := CheckBaseBlock(b12, b11, false); err != nil {
		t.Fatalf("the precheck refused a proof whose ancestor is not stored yet: %v", err)
	}
	storeHashAt(t, 10, hashOf(0xEE))
	if _, err := CheckBaseBlock(b12, b11, false); err != nil {
		t.Fatalf("the precheck read a record above our tip as the block's ancestor: %v", err)
	}
	// The apply pass decides, once block 10 is stored at its height.
	if err := verifyProofAncestry(b12, b11); err == nil {
		t.Fatal("the apply pass accepted a proof naming a block other than the stored ancestor")
	}
	storeHashAt(t, 10, b10.BlockHash)
	if err := verifyProofAncestry(b12, b11); err != nil {
		t.Fatalf("the apply pass refused the proof with its ancestor stored: %v", err)
	}
}

func TestPrecheckRefusesFoundAndDifferentAncestor(t *testing.T) {
	k, _, b10, b11 := batchFixture(t)
	for name, proof := range map[string]transactionsDefinition.Transaction{
		"names another tip h":     ancestryNonce(t, k, 10, hashOf(0xEE)),
		"names another parent":    ancestryNonce(t, k, 11, hashOf(0xEE)),
		"from before the genesis": ancestryNonce(t, k, 0, hashOf(0xEE)),
	} {
		_, err := CheckBaseBlock(withProof(t, k, b11, proof), b10, false)
		if err == nil || !strings.Contains(err.Error(), "oracle proof") {
			t.Fatalf("proof %s: CheckBaseBlock = %v, want a refusal", name, err)
		}
	}
}

func TestProducerLeavesOutOffBranchProof(t *testing.T) {
	v, parent := ancestryApplyFixture(t)
	on := ancestryNonce(t, v, 102, parent.BlockHash)
	offParent := ancestryNonce(t, v, 102, hashOf(0xEE))
	offOlder := ancestryNonce(t, v, 101, hashOf(0xEE))
	got := AuthorizedOracleProofs([][]byte{offParent.GetBytes(), on.GetBytes(), offOlder.GetBytes()}, parent)
	if len(got) != 1 || !bytes.Equal(got[0], on.GetBytes()) {
		t.Fatalf("the producer filter kept %d proof(s); want only the one on the block's ancestry", len(got))
	}
	blk := h1Block(parent, v, []transactionsDefinition.Transaction{on}, nil)
	if err := VerifyStakeDependent(blk, parent); err != nil {
		t.Fatalf("the candidate built from the filter's output is refused: %v", err)
	}
}
