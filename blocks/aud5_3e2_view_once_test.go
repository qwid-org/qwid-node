package blocks_test

import (
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// viewTestNonce is k's validator nonce for delegated account id at the height
// above parent, on parent, carrying price.
func viewTestNonce(t *testing.T, k *wiredchain.Key, id int, parent blocks.Block, price int64) transactionsDefinition.Transaction {
	t.Helper()
	h := parent.GetHeader().Height
	opt := append(common.GetByteInt64(h), parent.BlockHash.GetBytes()...)
	opt = append(opt, common.GetByteInt64(price)...)
	opt = append(opt, common.GetByteInt64(0)...)
	opt = append(opt, common.BytesToLenAndBytes(nil)...)
	opt = append(opt, common.BytesToLenAndBytes(nil)...)
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.Addr, SendingTime: common.GetCurrentTimeStampInSecond()},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(int16(id)), OptData: opt},
		Height:  h + 1,
	}
	k.SignNonce(t, &tx)
	return tx
}

// AUD5-3E-2 (design section 2, DELTA-06): block application asks every
// staking question of the parent's state through ONE view - the producer's
// eligibility, the oracle-proof and attestation signers, the price
// threshold - instead of a walk of every staking entry per question (about
// 510 per block before).
func TestViewBuiltOncePerBlock(t *testing.T) {
	logger.InitLogger()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	saved, savedHeight := database.MainDB, common.GetHeight()
	database.MainDB = pdb
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB = saved
		common.SetHeight(savedHeight)
		blocks.InitStateDB()
	})
	c := wiredchain.New(t)
	parent := c.Tip

	// A second validator, operating delegated account 2 with the node
	// minimum, moved from Op's balance so the supply stays what it was.
	v2 := wiredchain.NewKey(t)
	op := account.GetAccount(c.Op.Addr.ByteValue, 0)
	op.Balance -= common.MinStakingForNode
	account.SetAccountForTest(op)
	account.WithWriterForTest(func() {
		defer account.TakeWriterForTest()()

		if err := account.Stake(v2.Addr.ByteValue, 2, common.MinStakingForNode, 40, 2, true); err != nil {
			t.Fatal(err)
		}
		account.RecordTouchedOperatorCandidates(40)
		account.ResetOperatorTriggers()
	})
	h := parent.GetHeader().Height + 1
	if !account.IsTop128StakingNode(2, v2.Addr, h) {
		t.Fatal("setup: the second validator is not eligible")
	}

	bl := c.Seal(t, parent)
	const price = 10_000_000
	p1, p2 := viewTestNonce(t, c.Op, 1, parent, price), viewTestNonce(t, v2, 2, parent, price)
	bl.BaseBlock.OracleProofs = [][]byte{p1.GetBytes(), p2.GetBytes()}
	data, err := blocks.OracleDataFromProofs(bl.BaseBlock.OracleProofs)
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.PriceOracleData = data
	if bl.BaseBlock.PriceOracle, err = oracles.PriceFromData(data, account.GetStakedInEligibleDelegatedAccounts(h)); err != nil {
		t.Fatalf("setup: the two proofs establish no price: %v", err)
	}
	c.Reseal(t, &bl)

	tree, err := transactionsPool.BuildMerkleTree(h, [][]byte{}, transactionsPool.GlobalMerkleTree.DB)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Destroy()
	defer account.TakeWriterForTest()()
	before := account.ViewsBuiltForTest()
	if err := blocks.CheckBlockAndTransferFunds(&bl, parent, tree, true); err != nil {
		t.Fatalf("the block with two oracle proofs was refused: %v", err)
	}
	if got := account.ViewsBuiltForTest() - before; got != 1 {
		t.Fatalf("applying one block built %d staking views, want 1", got)
	}
}
