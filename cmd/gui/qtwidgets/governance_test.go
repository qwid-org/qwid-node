package qtwidgets

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 2C, task 10: "Cancel pending policy" builds the policy cancel only
// while the node shows a policy pending.
func TestQtPolicyCancelTransaction(t *testing.T) {
	w := qtIdentityWallet(t)
	plain := account.Account{Address: w.MainAddress.ByteValue}.ReplyBytes()
	if _, _, err := policyCancelTransaction(w, fakeNodeWithAccount(t, `{}`, plain)); err == nil ||
		!strings.Contains(err.Error(), "no pending policy") {
		t.Fatalf("nothing pending: %v", err)
	}
	pending := account.Account{Address: w.MainAddress.ByteValue, PendingTransactionDelay: 9, PolicyPendingHeight: 3}.ReplyBytes()
	tx, p, err := policyCancelTransaction(w, fakeNodeWithAccount(t, `{}`, pending))
	if err != nil {
		t.Fatal(err)
	}
	if !transactionsDefinition.IsPolicyCancel(tx) || tx.Height != 10 || p == nil || p.TakesForceAt != 3+common.RecoveryCommitMaturityBlocks {
		t.Fatalf("cancel %+v, pending %+v", tx.TxData, p)
	}
}

// The escrow page refuses a malformed policy with the node's words.
func TestQtPolicyShapeRefusal(t *testing.T) {
	var a [common.AddressLength]byte
	a[0] = 4
	want := account.PolicyShapeRefusal(0, 1, [][common.AddressLength]byte{a, a}).Error()
	if err := keyactions.PolicyRefusal(0, 1, [][common.AddressLength]byte{a, a}); err == nil || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
}

// The account page lists, per staking position, the operator change and
// whose each lock is, and the pending policy with its maturity height.
func TestQtAccountTexts(t *testing.T) {
	pos := []keyactions.StakePosition{{
		DelegatedAccount: 2, DelegatedAddress: "0002", Staked: 1e8, Rewards: 0,
		OperatorNote: "Operator: none. Changes to abcd from block 700.",
		Locks: []keyactions.LockInfo{{Sender: "33", Own: false, RemainingQWD: 0.5, ReleasedAt: 900,
			Note: "Locked for you by 33: it does not count toward your operatorship while locked."}},
	}}
	txt := stakingDetailsText(pos)
	for _, want := range []string{"Changes to abcd from block 700", "Locked for you by 33", "fully released at block 900"} {
		if !strings.Contains(txt, want) {
			t.Errorf("staking text lacks %q:\n%s", want, txt)
		}
	}
	acc := account.Account{PendingMultiSignNumber: 1, PendingMultiSignAddresses: [][common.AddressLength]byte{{1}}, PolicyPendingHeight: 2}
	if got := pendingPolicyText(acc); !strings.Contains(got, "takes force at block 60482") {
		t.Fatalf("pending policy text %q", got)
	}
	if got := pendingPolicyText(account.Account{}); got != "" {
		t.Fatalf("no pending policy, text %q", got)
	}
}
