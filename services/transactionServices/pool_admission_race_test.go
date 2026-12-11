package transactionServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Pool admission's affordability check and the insertion are one step under
// the pool lock: two admissions of one sender racing between the check and
// the insertion cannot both pass, together spending more than its balance.
func TestConcurrentAdmissionsStayWithinBalance(t *testing.T) {
	const balance = 1_000_000_000
	k := admitSender(t, balance)
	first := k.signed(t, m1Transfer(k.addr, 600_000_000, 1))
	second := k.signed(t, m1Transfer(k.addr, 600_000_000, 2))
	var inner admission
	nested := false // the nested admission runs this hook too
	beforePoolInsert = func() {
		if !nested {
			nested = true
			inner = admitToPool(second, nil)
		}
	}
	t.Cleanup(func() { beforePoolInsert = func() {} })
	outer := admitToPool(first, nil)
	if inner != admitted {
		t.Fatalf("setup: the admission inside the window answered %v", inner)
	}
	if outer != refusedUnpayable {
		t.Errorf("the second of two sends worth more than the balance answered %v, want %v", outer, refusedUnpayable)
	}
	if p := transactionsPool.PoolsTx.PendingSpend(k.addr.GetBytes()); p > balance {
		t.Errorf("the sender's pooled spend %d exceeds its balance %d", p, balance)
	}
}

// When the insertion does not pool a staking operation because its position
// is held, the answer comes from the insertion itself: the holder leaving
// right after it does not turn the refusal into "already known", which RPC
// TRAN reports as success.
func TestHeldPositionRefusalSurvivesTheHolderLeaving(t *testing.T) {
	k := m1NewKey(t)
	m1Fund(t, []common.Address{k.addr})
	k.register(t)
	r4AtHeight(t, 100)
	account.ResetStakingForTest()
	account.SetStakingEntryForTest(3, account.StakingEntry{Staker: k.addr.ByteValue, Stake: 100 * common.MinStakingUser, LastStakeHeight: 1})
	r3SetBalance(k.addr, 0)
	fee := r4Fee(t, common.MaxGasPrice)
	holder := r4Unstake(t, k, 3, -fee, 1, common.MaxGasPrice)
	if a := admitToPool(holder, nil); a != admitted {
		t.Fatalf("setup: the position holder answered %v", a)
	}
	next := r4Unstake(t, k, 3, -fee-1, 2, common.MaxGasPrice)
	afterPoolInsert = func() {
		transactionsPool.PoolsTx.RemoveTransactionByHash(holder.Hash.GetBytes())
	}
	t.Cleanup(func() { afterPoolInsert = func() {} })
	if a := admitToPool(next, nil); a != refusedState {
		t.Errorf("a second operation on a held position answered %q (already known: %v), want the state refusal", a, a == alreadyKnown)
	}
	if transactionsPool.PoolsTx.TransactionExists(next.Hash.GetBytes()) {
		t.Error("the second operation was pooled")
	}
}
