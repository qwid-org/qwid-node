package nonceServices

import (
	"bytes"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// AUD5-3A-7 fix round 1 (review test 6b): a LIVE block meeting a provisional
// sync body treats it as absent - it is not tried (which would fail the
// block, reset the state and drop the body), st fetches a copy, which is
// verified and replaces it; nobody is charged and the block then applies.

// liveNextWith is liveNext listing txs.
func liveNextWith(t *testing.T, c *wiredchain.Chain, txs ...transactionsDefinition.Transaction) blocks.Block {
	t.Helper()
	bl := c.Seal(t, c.Tip, txs...)
	parent := c.Tip
	ts := common.GetCurrentTimeStampInSecond()
	bl.BaseBlock.BlockTimeStamp = ts
	bl.BaseBlock.BaseHeader.Difficulty = blocks.AdjustDifficulty(parent.GetHeader().Difficulty, ts-parent.GetBlockTimeStamp())
	bl.BaseBlock.BaseHeader.SignatureMessage = blocks.NonceMessage(ts, bl.GetHeader().DelegatedAccount, parent, bl.GetHeader().Height)
	c.Reseal(t, &bl)
	return bl
}

func TestLiveBlockFetchesOverProvisionalBody(t *testing.T) {
	c, charges := wiredNode(t)
	h := c.Tip.GetHeader().Height
	genuine := c.Tx(t, c.Op.Addr, nil)
	bl := liveNextWith(t, c, genuine)
	hash := genuine.Hash.GetBytes()

	// The node holds only a provisional copy (a bad signature, from sync).
	transactionsPool.PoolsTx.RemoveTransactionByHash(hash)
	if err := transactionsDefinition.RemoveTransactionFromDBbyHash(common.TransactionPoolHashesDBPrefix[:], hash); err != nil {
		t.Fatal(err)
	}
	bad := genuine
	sig := append([]byte(nil), genuine.Signature.GetBytes()...)
	sig[len(sig)/2] ^= 0xFF
	bad.Signature, _ = common.GetSignatureFromBytes(sig, genuine.TxParam.Sender)
	if stored, _, err := transactionsPool.PoolsTx.StoreProvisionalBody(bad, transactionsPool.ProvisionalOrigin{Supplier: [4]byte{198, 51, 100, 9}}, 10); !stored || err != nil {
		t.Fatalf("setup: provisional body not stored (%v)", err)
	}
	transactionsPool.PoolsTx.KeepSolicitedBody(hash, time.Now())
	t.Cleanup(func() { transactionsPool.PoolsTx.ForgetSolicitedBodies([]common.Hash{genuine.Hash}) })

	var asked [][]byte
	saved := requestLiveBodies
	requestLiveBodies = func(addr [4]byte, hashes [][]byte, kind string) {
		asked = append(asked, hashes...)
		saved(addr, hashes, kind) // registers the live expectation
	}
	t.Cleanup(func() { requestLiveBodies = saved })
	n := countLive(t)

	OnMessage(faultPeer, services.GenerateBlockMessage(bl).GetBytes())
	if n.funds != 0 || n.resets != 0 || common.GetHeight() != h {
		t.Fatalf("the block was tried on the provisional body (funds %d, resets %d, height %d)", n.funds, n.resets, common.GetHeight())
	}
	if len(asked) != 1 || !bytes.Equal(asked[0], hash) {
		t.Fatalf("st asked for %x, want the provisional hash", asked)
	}
	if !transactionsPool.PoolsTx.IsProvisional(hash) || transactionsDefinition.CheckFromDBPoolTx(common.BadTransactionDBPrefix[:], hash) ||
		transactionsPool.PoolsTx.BanCount(hash) != 0 {
		t.Fatal("the provisional body was judged instead of being treated as absent")
	}

	// The st answer, verified, replaces the provisional body.
	transactionServices.OnMessage(faultPeer, message.TransactionsMessage{
		BaseMessage:       message.BaseMessage{Head: []byte("tx"), ChainID: common.GetChainID()},
		TransactionsBytes: map[[2]byte][][]byte{{'T', 'T'}: {genuine.GetBytes()}},
	}.GetBytes())
	if transactionsPool.PoolsTx.IsProvisional(hash) {
		t.Fatal("the verified st answer did not replace the provisional body")
	}
	OnMessage(faultPeer, services.GenerateBlockMessage(bl).GetBytes())
	if common.GetHeight() != h+1 {
		t.Fatalf("the block did not apply with the verified body (height %d)", common.GetHeight())
	}
	if *charges != 0 || n.resets != 0 {
		t.Fatalf("charges %d, resets %d", *charges, n.resets)
	}
}
