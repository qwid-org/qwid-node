package syncServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Final review Important 2 (stage 2A): the fork gate applies proof ancestry
// (GENESIS-03). A competing block linking to our parent whose embedded oracle
// proof names a block that is not its ancestor fails a check of its own -
// forkInvalid, charged. A competing block that does not link to our parent
// cannot be judged on its proofs (its ancestors are not ours): it is
// forkDeeper, never charged for the proof.

// h2Proof is k's validator nonce for delegated account 1 at height, naming
// parentHash as its parent, signed as a nonce.
func h2Proof(t *testing.T, k *h2Key, height int64, parentHash common.Hash) []byte {
	t.Helper()
	opt := common.GetByteInt64(height - 1)
	opt = append(opt, parentHash.GetBytes()...)
	opt = append(opt, common.GetByteInt64(10_000_000)...) // price
	opt = append(opt, common.GetByteInt64(0)...)          // rand slot
	opt = append(opt, common.BytesToLenAndBytes(nil)...)  // vote 1
	opt = append(opt, common.BytesToLenAndBytes(nil)...)  // vote 2
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.op, SendingTime: 1},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(1), OptData: opt},
		Height:  height,
	}
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	msg, err := common.SigningMessage(common.KindNonce, tx.Hash.GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := k.s.Sign(msg)
	if err != nil {
		t.Fatal(err)
	}
	if tx.Signature, err = common.GetSignatureFromBytes(append([]byte{0}, raw...), k.op); err != nil {
		t.Fatal(err)
	}
	return tx.GetBytes()
}

// h2BlockEmbedding is h2Block on parent embedding proof, with the price data
// it backs.
func h2BlockEmbedding(t *testing.T, k *h2Key, parent blocks.Block, proof []byte) blocks.Block {
	t.Helper()
	bl := h2Block(t, k, parent, 0)
	bl.BaseBlock.OracleProofs = [][]byte{proof}
	data, err := blocks.OracleDataFromProofs(bl.BaseBlock.OracleProofs)
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.PriceOracleData = data
	sealH2Block(t, k, &bl)
	return bl
}

func TestForkGateJudgesProofAncestry(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })

	// Control: the proof names the competing block's parent, our block 58.
	good := h2BlockEmbedding(t, k, chain[58], h2Proof(t, k, 59, chain[58].BlockHash))
	if v := verifyCompetingBlock(good, 59); v != forkVerified {
		t.Fatalf("control: a competing block whose proof names its parent got verdict %d, want forkVerified", v)
	}

	// The proof names a block that is not the competing block's ancestor.
	foreign := h2Proof(t, k, 59, chain[57].BlockHash)
	bad := h2BlockEmbedding(t, k, chain[58], foreign)
	if v := verifyCompetingBlock(bad, 59); v != forkInvalid {
		t.Fatalf("a competing block whose proof names a non-ancestor got verdict %d, want forkInvalid", v)
	}

	// The same proof in a block that does not link to our block 58: its
	// ancestors are not ours to read, so the proof is not judged - forkDeeper,
	// the verdict that charges nobody.
	otherParent := h2Block(t, k, chain[57], 0) // another block 58, on our 57
	deeper := h2BlockEmbedding(t, k, otherParent, foreign)
	if v := verifyCompetingBlock(deeper, 59); v != forkDeeper {
		t.Fatalf("a non-linking competing block carrying the proof got verdict %d, want forkDeeper", v)
	}
}
