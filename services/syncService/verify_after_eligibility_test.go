package syncServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// strangerNonces are nonces for the block above parent, one for each of the
// delegated accounts from..255, all signed by k: a key needs no stake to sign
// a proof or an attestation the base check verifies.
func strangerNonces(t *testing.T, k *h2Key, from int, parent blocks.Block) [][]byte {
	t.Helper()
	opt := append(common.GetByteInt64(parent.GetHeader().Height), parent.BlockHash.GetBytes()...)
	opt = append(opt, common.GetByteInt64(0)...)
	opt = append(opt, common.GetByteInt64(0)...)
	opt = append(opt, common.BytesToLenAndBytes(nil)...)
	opt = append(opt, common.BytesToLenAndBytes(nil)...)
	var out [][]byte
	for id := from; id <= 255; id++ {
		n := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.op, SendingTime: common.GetCurrentTimeStampInSecond()},
			TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(int16(id)), OptData: opt},
			Height:  parent.GetHeader().Height + 1,
		}
		if err := n.CalcHashAndSet(); err != nil {
			t.Fatal(err)
		}
		msg, err := common.SigningMessage(common.KindNonce, n.Hash.GetBytes())
		if err != nil {
			t.Fatal(err)
		}
		raw, err := k.s.Sign(msg)
		if err != nil {
			t.Fatal(err)
		}
		if n.Signature, err = common.GetSignatureFromBytes(append([]byte{0}, raw...), k.op); err != nil {
			t.Fatal(err)
		}
		out = append(out, n.GetBytes())
	}
	return out
}

// countBaseChecks counts the blocks the verify pass of a batch checks.
func countBaseChecks(t *testing.T) *int {
	t.Helper()
	n, saved := 0, checkBatchBlock
	checkBatchBlock = func(b, parent blocks.Block, times blocks.TimeSource) (*transactionsPool.MerkleTree, error) {
		n++
		return saved(b, parent, times)
	}
	t.Cleanup(func() { checkBatchBlock = saved })
	return &n
}

// A batch of complete blocks from a key without stake had every proof and
// attestation verified - up to 509 a block, 20 blocks - before its producer
// was refused, uncharged when the blocks named another state root. The batch
// now ends at the first such header.
func TestIneligibleProducersBlocksAreNotVerified(t *testing.T) {
	savedSlots := common.AttestationSlots
	common.AttestationSlots = 254
	t.Cleanup(func() { common.AttestationSlots = savedSlots })
	var stranger *h2Key
	chain, k := withH2Chain(t, func() *h2Key {
		stranger = newH2Key(t)
		return newH2Key(t)
	})
	checks := countBaseChecks(t)
	forge := func(parent blocks.Block) blocks.Block {
		b := h2Block(t, stranger, parent, 0)
		b.BaseBlock.OracleProofs = strangerNonces(t, stranger, 1, parent)
		b.BaseBlock.Attestations = strangerNonces(t, stranger, 2, parent)
		sealH2Block(t, stranger, &b)
		return b
	}
	tip := hardTip(t, chain)

	f61 := forge(tip)
	f62 := forge(f61)
	peer := freshPeer(t)
	recordHeaderRequest(peer, 59, 70)
	OnMessage(peer, shMessage(heightsFrom(60, 3), []blocks.Block{tip, f61, f62}))
	if *checks != 0 {
		t.Fatalf("%d block(s) of a key without stake were verified, want 0", *checks)
	}

	// Behind an honest block only that one is verified.
	withAppliedFunds(t)
	honest := h2Block(t, k, tip, 0)
	*checks = 0
	recordHeaderRequest(peer, 59, 70)
	OnMessage(peer, shMessage(heightsFrom(60, 3), []blocks.Block{tip, honest, forge(honest)}))
	if *checks != 1 {
		t.Fatalf("an honest block and one of a key without stake: %d verified, want 1", *checks)
	}
	if common.GetHeight() > 61 {
		t.Fatalf("height %d", common.GetHeight())
	}
}
