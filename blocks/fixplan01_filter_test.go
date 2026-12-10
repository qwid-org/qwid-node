package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Fix plan 01 C3: the producer filter evicts what the block check refuses on
// the tip whatever the rest of the candidate (P01-1/2/4/5), and holds back
// what it refuses only beside other transactions (review F9) or only after a
// fork rewind (review F8).
func TestFilterEvictsStakingRefusals(t *testing.T) {
	defer account.TakeWriterForTest()()

	k, last := stakingFixture(t)
	min := common.MinStakingUser
	saved := common.GetHeight()
	t.Cleanup(func() { common.SetHeight(saved) })

	for n, h := range map[int]int64{4: 40, 7: 80} {
		if err := account.Stake(k.addr.ByteValue, n, 2*min, h, 1, false); err != nil {
			t.Fatal(err)
		}
	}
	setBalance(k.addr, 5*min)
	var other common.Address
	other.ByteValue[19] = 0x5A

	valid := stakeTx(t, k, 3, min, 1)
	dust := stakeTx(t, k, 4, -(2*min - 1), 2)
	small := stakeTx(t, k, 5, min-1, 3)
	toReward := signedTx(t, k, common.GetDelegatedAccountAddress(257), 5, 99, 4)
	overdraw := signedTx(t, k, common.GetDelegatedAccountAddress(258), -5, 99, 5)
	landed := stakeTx(t, k, 6, min, 6)  // pooled at tip 20; an op of its position lands at 90
	rewound := stakeTx(t, k, 7, min, 7) // pooled at tip 99; its position's last op, at 80, is older
	approval := signedTx(t, k, other, 5, 99, 8)
	approval.TxParam.MultiSignTx = common.BytesToHash(append(make([]byte, 31), 9))
	k.sign(t, &approval)
	unpayable := signedTx(t, k, other, 6*min, 99, 9)
	first := signedTx(t, k, other, 2*min, 99, 10)
	second := signedTx(t, k, other, 5*min/2, 99, 11) // payable alone, not beside valid and first

	common.SetHeight(20)
	if !transactionsPool.PoolsTx.AddTransaction(landed, landed.Hash) {
		t.Fatal("landed not pooled")
	}
	// Another operation of position 6 lands above that tip.
	if err := account.Stake(k.addr.ByteValue, 6, min, 90, 1, false); err != nil {
		t.Fatal(err)
	}
	setBalance(k.addr, 5*min)
	common.SetHeight(99)
	all := []transactionsDefinition.Transaction{valid, dust, small, toReward, overdraw, landed, rewound, approval, unpayable, first, second}
	for _, tx := range all {
		if tx.Hash != landed.Hash && !transactionsPool.PoolsTx.AddTransaction(tx, tx.Hash) {
			t.Fatalf("%x not pooled", tx.Hash.GetBytes()[:4])
		}
	}

	kept := FilterUnbuildableTransactions(append([]transactionsDefinition.Transaction{}, all...), 100)
	keptSet := map[common.Hash]bool{}
	for _, tx := range kept {
		keptSet[tx.Hash] = true
	}
	for _, c := range []struct {
		name         string
		tx           transactionsDefinition.Transaction
		kept, pooled bool
	}{
		{"valid stake", valid, true, true},
		{"unstake leaving dust", dust, false, false},
		{"stake below the minimum", small, false, false},
		{"non-withdrawal to a reward account", toReward, false, false},
		{"withdrawal over the rewards", overdraw, false, false},
		{"op paced by an op landed since admission", landed, false, false},
		{"op paced only by a rewind (F8)", rewound, false, true},
		{"approval carrying an amount", approval, false, false},
		{"transfer its balance cannot pay alone", unpayable, false, false},
		{"first transfer", first, true, true},
		{"transfer payable alone, not beside the kept ones (F9)", second, false, true},
	} {
		if keptSet[c.tx.Hash] != c.kept {
			t.Errorf("%s: kept = %v, want %v", c.name, keptSet[c.tx.Hash], c.kept)
		}
		if got := transactionsPool.PoolsTx.HasTransaction(c.tx.Hash.GetBytes()); got != c.pooled {
			t.Errorf("%s: pooled = %v, want %v", c.name, got, c.pooled)
		}
	}

	// What the filter evicted the block check refuses alone; what it kept
	// it accepts.
	for _, tx := range []transactionsDefinition.Transaction{dust, small, toReward, overdraw, landed, approval, unpayable} {
		if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, tx)...), last, nil, true, NoAttestationSettlement(last)); err == nil {
			t.Errorf("the filter evicted %x, which the block check accepts alone", tx.Hash.GetBytes()[:4])
		}
	}
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, kept...)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Errorf("the block check refused the filter's candidate: %v", err)
	}
}
