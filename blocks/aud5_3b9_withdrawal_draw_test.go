package blocks

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// AUD5-3B-9 (design section 5 item 9, m-7): a withdrawal the producer filter
// holds back for a local fault after its draw on the staker's rewards returns
// the draw, so a later withdrawal of the same staker in the candidate is
// judged against the rewards it would really find.
func TestHeldBackWithdrawalReturnsItsDraw(t *testing.T) {
	k, _ := rewardsFixture(t)
	rewards := common.GetDelegatedAccountAddress(256 + 1)
	a := signedTx(t, k, rewards, -state02Rewards, 99, 1)
	b := signedTx(t, k, rewards, -state02Rewards, 99, 2)
	saved := afterWithdrawalDrawHookForTest
	t.Cleanup(func() { afterWithdrawalDrawHookForTest = saved })
	afterWithdrawalDrawHookForTest = func(tx transactionsDefinition.Transaction) {
		if tx.Hash == a.Hash {
			panic(stateDB.StorageError{Err: errors.New("injected registry read fault")})
		}
	}
	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{a, b}, 100)
	if len(kept) != 1 || kept[0].Hash != b.Hash {
		t.Fatalf("the producer filter kept %d transaction(s), want only the second withdrawal (the first was held back for a local fault)", len(kept))
	}

	// Without the fault the second still overdraws: the draw is returned
	// only when the transaction is held back.
	afterWithdrawalDrawHookForTest = nil
	kept = FilterUnbuildableTransactions([]transactionsDefinition.Transaction{a, b}, 100)
	if len(kept) != 1 || kept[0].Hash != a.Hash {
		t.Fatalf("without a fault the filter kept %d transaction(s), want only the first", len(kept))
	}
}
