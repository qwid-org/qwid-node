package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2C final fix wave, M-1: a lock pooled before its sender's policy
// took force can never apply (LockRefusal, in the block check): the
// producer filter drops it, as it drops a policy transaction over one in
// force, instead of putting it into every candidate.
func TestLockPooledBeforeThePolicyTookForceIsDropped(t *testing.T) {
	k, _ := stakingFixture(t)
	freshPolicyPools(t)
	lock := thirdPartyLock(t, k, k.addr, common.MinStakingUser, 1)
	pooled(t, lock)
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{lock}, 100); len(kept) != 1 {
		t.Fatal("setup: the filter left out the lock of a plain account")
	}
	withAccountPolicy(t, k.addr, 10)
	if err := LockRefusal(lock); err == nil {
		t.Fatal("setup: LockRefusal passes the lock of an escrow account")
	}
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{lock}, 100); len(kept) != 0 {
		t.Fatal("the filter kept a lock of an account whose policy is in force")
	}
	if transactionsPool.PoolsTx.HasTransaction(lock.Hash.GetBytes()) {
		t.Fatal("the dead lock stayed pooled")
	}
}
