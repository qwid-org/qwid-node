package blocks

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"math/rand"
	"testing"
)

func TestWithdrawCheckApplyParity(t *testing.T) {
	defer account.TakeWriterForTest()()

	k, parent := rewardsFixture(t)
	restore := account.SnapshotStateForTest()
	t.Cleanup(restore)
	r := rand.New(rand.NewSource(316500))
	for i := 0; i < 500; i++ {
		restore()
		if err := account.DistributeReward(1, 1+r.Int63n(10000), 99); err != nil {
			t.Fatal(err)
		}
		available := account.Withdrawable(1, k.addr.ByteValue)
		nonce := int64(10*i + 1)
		over := stakeTx(t, k, 257, -available-1, nonce)
		invalid := childOf(parent, pooled(t, over)...)
		if CheckStakingTransaction(over, common.MinStakingUser, account.GetBalance(k.addr.ByteValue), invalid) {
			t.Fatalf("trial %d admission accepted excess", i)
		}
		if _, _, err := CheckBlockTransfers(invalid, parent, nil, true, NoAttestationSettlement(parent)); err == nil {
			t.Fatalf("trial %d block check accepted excess", i)
		}
		if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{over}, 100); len(kept) != 0 {
			t.Fatalf("trial %d filter accepted excess", i)
		}
		x := 1 + r.Int63n(available-1)
		type change struct {
			id     int16
			amount int64
		}
		draws := []change{{257, -x}, {257, x - available}}
		stake := change{1, common.MinStakingUser}
		switch i % 3 {
		case 0:
			draws = append([]change{stake}, draws...)
		case 1:
			draws = []change{draws[0], stake, draws[1]}
		case 2:
			draws = append(draws, stake)
		}
		var txs []transactionsDefinition.Transaction
		for j, pos := range draws {
			txs = append(txs, stakeTx(t, k, pos.id, pos.amount, nonce+int64(j)+1))
		}
		bl := childOf(parent, pooled(t, txs...)...)
		if _, _, err := CheckBlockTransfers(bl, parent, nil, true, NoAttestationSettlement(parent)); err != nil {
			t.Fatalf("trial %d valid block refused: %v", i, err)
		}
		if kept := FilterUnbuildableTransactions(txs, 100); len(kept) != len(txs) {
			t.Fatalf("trial %d filter kept %d of %d", i, len(kept), len(txs))
		}
		for _, tx := range txs {
			if err := ProcessTransaction(tx, 100, 1000); err != nil {
				t.Fatalf("trial %d accepted block failed: %v", i, err)
			}
		}
		if left := account.Withdrawable(1, k.addr.ByteValue); left != 0 {
			t.Fatalf("trial %d rewards left %d", i, left)
		}
	}
}
