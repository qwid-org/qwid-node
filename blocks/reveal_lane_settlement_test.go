package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// GHSA-6hrg-73gp-752x: the producer filter judged every chosen reveal before
// the priced transactions, but the block puts only those of the reveal lane
// first. A reveal past the lane's count or gas share stood behind the dearer approval that settles
// its own account's transfer: the filter had counted the reveal first and the
// block, valid for its producer's check, failed on application at every node.
func TestRevealOutsideTheLaneIsJudgedAfterASettlingApproval(t *testing.T) {
	for _, c := range []struct {
		name    string
		share   int64
		carried bool
	}{
		{"in the lane", common.RevealLaneGasShare, true},
		{"the lane's gas share is taken", 1, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			defer account.TakeWriterForTest()()
			t.Cleanup(account.SnapshotStateForTest())
			share := common.RevealLaneGasShare
			t.Cleanup(func() { common.RevealLaneGasShare = share })
			common.RevealLaneGasShare = c.share

			f := newRecoveryFixture(t)
			signer := fundedPayer(t)
			freshPolicyPools(t)
			withAccountPolicy(t, f.owner.addr, 0, signer.addr)
			if !f.bindFor(t, f.secret, f.newKey.addr, common.RecoveryBindDelayBlocks) {
				t.Fatal("setup: bind not stored")
			}
			h := common.GetHeight()
			reveal := f.revealVariant(t, f.newKey, true, 1, h)
			fee, _ := reveal.CalcFee()

			// The pending transfer leaves the owner less than the reveal's fee.
			main := transactionsDefinition.Transaction{
				TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: f.owner.addr, SendingTime: 1, Nonce: 31},
				TxData:  transactionsDefinition.TxData{Recipient: testAddress(0x78)},
				Height:  h, GasPrice: 1,
			}
			main.GasUsage = main.MinGasUsage()
			hold := transactionsDefinition.RequiredHoldFee(main, account.GetAccount(f.owner.addr.ByteValue, h))
			if err := transactionsDefinition.ApplyHoldFee(&main, hold); err != nil {
				t.Fatal(err)
			}
			main.TxData.Amount = account.GetAccount(f.owner.addr.ByteValue, h).Balance + hold - fee/2
			f.owner.sign(t, &main)
			if !transactionsPool.AddMultiSignTransaction(main) {
				t.Fatal("setup: the transfer is not pending")
			}
			approval := commitmentApproval(t, signer, main, 2)
			approval.GasPrice, approval.GasUsage = 5, approval.MinGasUsage()
			signer.sign(t, &approval)

			txs := []transactionsDefinition.Transaction{approval, reveal} // price order
			freshMainPool(t, txs...)
			got := AssembleCandidate(txs, h+1)
			if !containsTx(got, approval.Hash) || containsTx(got, reveal.Hash) != c.carried {
				t.Fatalf("the candidate carries the approval %v, the reveal %v (want %v)", containsTx(got, approval.Hash), containsTx(got, reveal.Hash), c.carried)
			}
			if !c.carried && !transactionsPool.PoolsTx.TransactionExists(reveal.Hash.GetBytes()) {
				t.Error("the reveal was evicted; it should wait pooled")
			}
			last := parentAt(t, h)
			next := childOf(last, pooled(t, got...)...)
			if _, _, err := CheckBlockTransfers(next, last, nil, true, NoAttestationSettlement(last)); err != nil {
				t.Fatalf("the block check refuses the candidate: %v", err)
			}
			next.BaseBlock.BaseHeader.DelegatedAccount = common.GetDelegatedAccountAddress(1)
			if err := ProcessBlockPubKey(next, last); err != nil {
				t.Fatal(err)
			}
			if _, err := ProcessBlockTransfers(next, last, AttestationSettlement{}, nil); err != nil {
				t.Fatalf("the candidate fails on application, on every node: %v", err)
			}
		})
	}
}
