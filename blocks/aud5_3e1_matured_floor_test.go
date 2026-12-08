package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// AUD5-3E-1 parity: after a third-party lock is released and unstaked by its
// recipient, the producer side (ProducerStakeMatured, live state) and the
// fork gate side (ProducerEligibleIn, snapshot) both still find the delegated
// account matured.
func TestProducerStillMaturedAfterLockUnstake(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	k, _ := headerTestSetup(t)
	initTestStaking()
	t.Cleanup(initTestStaking)
	const id = 5
	var b, payer common.Address
	b.ByteValue[0], payer.ByteValue[0] = 0x62, 0x63
	if err := account.Stake(k.addr.ByteValue, id, common.MinStakingForNode, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	account.RecordTouchedOperatorCandidates(40)
	L := common.MinStakingUser
	if err := account.StakeLockedFor(b.ByteValue, payer.ByteValue, id, L, L, L, 100, 2, 1); err != nil {
		t.Fatal(err)
	}
	if err := account.Unstake(b.ByteValue, id, -L, 101, 3); err != nil {
		t.Fatal(err)
	}
	if err := account.StoreViewInputsForTest(101); err != nil {
		t.Fatal(err)
	}
	snap, _, err := account.HistoricalView(102, 0)
	if err != nil {
		t.Fatal(err)
	}
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{
		Height:           102,
		DelegatedAccount: common.GetDelegatedAccountAddress(id),
		OperatorAccount:  k.addr,
	}}}
	if !ProducerStakeMatured(id, 102) {
		t.Fatal("producer side: the account is no longer matured after a lock and its unstake")
	}
	if err := ProducerEligibleIn(snap, bl); err != nil {
		t.Fatalf("fork gate side: %v", err)
	}
}
