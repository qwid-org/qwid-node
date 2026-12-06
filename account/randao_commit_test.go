package account

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Stage 2C, GOV-03: the RANDAO commitment is the delegated account's, not
// its operator's staking entry's (spec section 1, "RANDAO").

func testCommit(b byte) [common.HashLength]byte {
	var c [common.HashLength]byte
	c[0], c[31] = b, b
	return c
}

func TestRandCommitIsTheDelegatedAccounts(t *testing.T) {
	initTestStakingAccounts()
	// No staking entry is needed: the commitment is the account's.
	if err := SetRandCommit(9, testCommit(0xAB), 10); err != nil {
		t.Fatal(err)
	}
	if c, h := GetRandCommit(9); c != testCommit(0xAB) || h != 10 {
		t.Fatalf("GetRandCommit(9) = %x at %d", c[:1], h)
	}
	if _, h := GetRandCommit(8); h != 0 {
		t.Fatal("another delegated account shares the commitment")
	}
	ClearRandCommit(9)
	if c, h := GetRandCommit(9); c != ([common.HashLength]byte{}) || h != 0 {
		t.Fatal("ClearRandCommit left a commitment")
	}
	if SetRandCommit(0, testCommit(1), 10) == nil || SetRandCommit(256, testCommit(1), 10) == nil {
		t.Fatal("a commitment outside the delegated accounts was recorded")
	}
}

// The commitment round-trips through the snapshot encoding, appended after
// the operator fields; an encoding without it decodes with none.
func TestRandCommitMarshalsWithTheDelegatedAccount(t *testing.T) {
	at := StakingAccountsType{
		AllStakingAccounts: map[[common.AddressLength]byte]StakingAccount{},
		Operator:           opAddr(1).ByteValue,
		PendingSince:       77,
		RandCommit:         testCommit(0xCD),
		RandCommitHeight:   1234,
	}
	b := at.Marshal()
	var back StakingAccountsType
	if err := back.Unmarshal(b); err != nil {
		t.Fatal(err)
	}
	if back.RandCommit != at.RandCommit || back.RandCommitHeight != 1234 || back.PendingSince != 77 || back.Operator != at.Operator {
		t.Fatalf("round trip: %+v", back)
	}
	var old StakingAccountsType
	if err := old.Unmarshal(b[:len(b)-common.HashLength-8]); err != nil {
		t.Fatal(err)
	}
	if old.RandCommitHeight != 0 || old.PendingSince != 77 {
		t.Fatalf("an encoding without the commitment: %+v", old)
	}
}

// A rewind restores the commitment with the rest of the account's state.
func TestRandCommitRestoredByRewind(t *testing.T) {
	withStakingTestDB(t)
	initTestStakingAccounts()
	if err := SetRandCommit(9, testCommit(1), 50); err != nil {
		t.Fatal(err)
	}
	if err := StoreStakingAccounts(50); err != nil {
		t.Fatal(err)
	}
	if err := SetRandCommit(9, testCommit(2), 51); err != nil {
		t.Fatal(err)
	}
	if err := LoadStakingAccounts(50); err != nil {
		t.Fatal(err)
	}
	if c, h := GetRandCommit(9); c != testCommit(1) || h != 50 {
		t.Fatalf("after the rewind: %x at %d", c[:1], h)
	}
}

// A scheme break restarts the clock of every pending operator change: a
// change that would have been promoted in the breaking block is not, and
// counts its day from the break.
func TestRestartPendingOperatorChanges(t *testing.T) {
	c := newOpChain(t)
	a, b := opAddr(1), opAddr(2)
	c.block(40, c.stake(a, big, true))
	const p = int64(100)
	c.block(p, c.stake(b, 2*big, true))
	c.wantStored(a, b, p)
	brk := p + opD - 1
	if n := RestartPendingOperatorChanges(brk); n != 1 {
		t.Fatalf("restarted %d pending changes, want 1", n)
	}
	if got := PromoteDueOperators(brk); len(got) != 0 {
		t.Fatalf("promoted %v in the breaking block", got)
	}
	c.wantStored(a, b, brk)
	c.wantAt(brk+1, a)
	c.wantAt(brk+opD, b)
	// An account without a pending change is left alone.
	StakingRWMutex.RLock()
	other := StakingAccounts[c.n+1]
	StakingRWMutex.RUnlock()
	if other.PendingSince != 0 {
		t.Fatal("a pending change appeared in an account that had none")
	}
}

// Task 3 re-review (i): "no operator takes the candidate at once" judges the
// account's other stake as of the PARENT block. A minimum stake someone else
// places in the same block (a front-run, before or after the candidate's
// transaction) does not turn the first operator into a day's wait; stake
// others held before the block still does, even if they leave in it.
func TestOperatorFirstOneAtOnceJudgedOnTheParent(t *testing.T) {
	d, a := opAddr(4), opAddr(1)
	for name, order := range map[string]func(c *opChain) []func(int64) error{
		"front-run": func(c *opChain) []func(int64) error {
			return []func(int64) error{c.stake(d, common.MinStakingUser, false), c.stake(a, big, true)}
		},
		"after": func(c *opChain) []func(int64) error {
			return []func(int64) error{c.stake(a, big, true), c.stake(d, common.MinStakingUser, false)}
		},
	} {
		c := newOpChain(t)
		c.block(100, order(c)...)
		StakingRWMutex.RLock()
		got := StakingAccounts[c.n]
		StakingRWMutex.RUnlock()
		if got.Operator != a.ByteValue || got.PendingSince != 0 {
			t.Fatalf("%s: operator %x pending since %d, want the candidate at once", name, got.Operator[:1], got.PendingSince)
		}
	}

	c := newOpChain(t)
	c.block(40, c.stake(d, common.MinStakingUser, false))
	const p = int64(100)
	c.block(p, c.unstake(d, common.MinStakingUser), c.stake(a, big, true))
	c.wantStored(noOp, a, p)

	// Re-review (iii): a third-party lock into the candidate's own entry is
	// that entry's stake - it does not delay the first operator.
	c = newOpChain(t)
	c.block(40, c.lockFor(a, d, big))
	c.block(p, c.stake(a, big, true))
	c.wantStored(a, noOp, 0)
}
