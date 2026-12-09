package nonceServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// AUD5-3E-2 (design section 2, DELTA-06): the nonce service judges every
// received nonce's sender role on one staking view per (height, staking
// generation) - not on a walk of every staking entry per nonce - and the view
// is rebuilt as soon as the staking state changes. Its verdicts are the
// staking readers'.
func TestNonceRoleViewMemoised(t *testing.T) {
	defer account.TakeWriterForTest()()

	validator, attester := attesterSetup(t)
	other := common.Address{ByteValue: [common.AddressLength]byte{0x73}}
	h := int64(100 + common.MinNumberOfBlocksInStake + 1)
	cases := []struct {
		n    int
		addr common.Address
	}{{1, validator}, {200, attester}, {201, other}, {202, attester}, {1, attester}}

	roles := func() []nonceRole {
		out := make([]nonceRole, 0, len(cases))
		for _, c := range cases {
			out = append(out, nonceSenderRole(c.n, c.addr, h))
		}
		return out
	}
	readers := func() []nonceRole {
		out := make([]nonceRole, 0, len(cases))
		for _, c := range cases {
			want := roleNone
			if account.IsTop128StakingNode(c.n, c.addr, h) {
				want = roleValidator
			} else if account.IsAttester(c.n, c.addr, h) {
				want = roleAttester
			}
			out = append(out, want)
		}
		return out
	}
	same := func(ctx string, got, want []nonceRole) {
		t.Helper()
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%s: role of %x for account %d = %v, the staking readers say %v",
					ctx, cases[i].addr.ByteValue[:1], cases[i].n, got[i], want[i])
			}
		}
	}

	before := account.ViewsBuiltForTest()
	got := roles()
	if n := account.ViewsBuiltForTest() - before; n != 1 {
		t.Fatalf("%d roles at one height built %d views, want 1", len(cases), n)
	}
	same("before the stake", got, readers())
	if got[0] != roleValidator || got[1] != roleAttester || got[2] != roleNone {
		t.Fatalf("setup: roles %v", got)
	}

	// A stake moves the generation: the next roles are judged on one new view.
	if err := account.Stake(other.ByteValue, 201, common.MinStakingForAttester, 100, 1, true); err != nil {
		t.Fatal(err)
	}
	account.RecordTouchedOperatorCandidates(100)
	before = account.ViewsBuiltForTest()
	got = roles()
	if n := account.ViewsBuiltForTest() - before; n != 1 {
		t.Fatalf("after a stake %d roles built %d views, want 1", len(cases), n)
	}
	same("after the stake", got, readers())
	if got[2] != roleAttester {
		t.Fatalf("the new attester's role = %v", got[2])
	}
}
