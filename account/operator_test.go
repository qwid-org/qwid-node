package account

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// Stage 2C, GOV-02: the operator of a delegated account is stored state; a
// change of candidate is recorded at the end of a block that staked,
// unstaked or locked into the account, and takes effect
// OperatorChangeDelayBlocks later (spec section 1).

const opD = common.OperatorChangeDelayBlocks

func opAddr(b byte) common.Address {
	var a common.Address
	a.ByteValue[0] = b
	a.ByteValue[19] = 0x0E
	return a
}

// opChain drives the staking state through blocks the way block application
// does: the block's staking operations, then the end-of-block step (record
// the candidates of the touched accounts, then promote what is due).
type opChain struct {
	t *testing.T
	n int
}

func newOpChain(t *testing.T) *opChain {
	logger.InitLogger()
	initTestStakingAccounts()
	ResetOperatorTriggers()
	return &opChain{t: t, n: 9}
}

// block applies ops at height, then the end-of-block step, and returns the
// accounts promoted.
func (c *opChain) block(height int64, ops ...func(h int64) error) []int {
	c.t.Helper()
	ResetOperatorTriggers()
	for _, op := range ops {
		if err := op(height); err != nil {
			c.t.Fatalf("block %d: %v", height, err)
		}
	}
	RecordTouchedOperatorCandidates(height)
	return PromoteDueOperators(height)
}

func (c *opChain) stake(a common.Address, amount int64, operational bool) func(int64) error {
	return func(h int64) error {
		return Stake(a.GetBytes(), amount, h, 1000+h, c.n, operational, 0, 0)
	}
}

func (c *opChain) unstake(a common.Address, amount int64) func(int64) error {
	return func(h int64) error {
		return Unstake(a.GetBytes(), -amount, h, 1000+h, c.n)
	}
}

func (c *opChain) lockFor(owner, payer common.Address, amount int64) func(int64) error {
	return func(h int64) error {
		return StakeLockedFor(owner.GetBytes(), amount, h, 1000+h, c.n, amount, MinLockRelease(amount), payer, 1)
	}
}

func (c *opChain) wantStored(op, pending common.Address, since int64) {
	c.t.Helper()
	StakingRWMutex.RLock()
	got := StakingAccounts[c.n]
	StakingRWMutex.RUnlock()
	if got.Operator != op.ByteValue || got.PendingOperator != pending.ByteValue || got.PendingSince != since {
		c.t.Fatalf("stored operator %x pending %x since %d, want %x pending %x since %d",
			got.Operator[:2], got.PendingOperator[:2], got.PendingSince, op.ByteValue[:2], pending.ByteValue[:2], since)
	}
}

func (c *opChain) wantAt(height int64, op common.Address) {
	c.t.Helper()
	if got := OperatorAt(c.n, height); got != op {
		c.t.Fatalf("OperatorAt(%d, %d) = %x, want %x", c.n, height, got.ByteValue[:2], op.ByteValue[:2])
	}
}

var noOp common.Address

var big = common.MinStakingForNode

// (h) A delegated account without an operator gets its first one at once.
func TestOperatorFirstOneAtOnce(t *testing.T) {
	c := newOpChain(t)
	a := opAddr(1)
	c.wantAt(40, noOp)
	c.block(40, c.stake(a, big, true))
	c.wantStored(a, noOp, 0)
	c.wantAt(41, a)
}

// A delegator's stake (not operational) records nothing; a reward is no
// trigger.
func TestOperatorDelegatorsAndRewardsDoNotRecord(t *testing.T) {
	c := newOpChain(t)
	a, d := opAddr(1), opAddr(2)
	c.block(40, c.stake(a, big, true))
	c.block(50, c.stake(d, 3*big, false))
	c.wantStored(a, noOp, 0)
	ResetOperatorTriggers()
	if err := Reward(a.GetBytes(), 5, 60, c.n); err != nil {
		t.Fatal(err)
	}
	StakingRWMutex.RLock()
	touched := operatorTouched[c.n]
	StakingRWMutex.RUnlock()
	if touched {
		t.Fatal("a reward triggers an operator recording")
	}
}

// (a) A delegator out-stakes the operator: the change waits
// OperatorChangeDelayBlocks, promoted at the end of block P+D-1. OperatorAt
// answers ahead of the state it reads (D-1, D, D+1).
func TestOperatorOutStakedTakesEffectAfterTheDelay(t *testing.T) {
	c := newOpChain(t)
	a, b := opAddr(1), opAddr(2)
	c.block(40, c.stake(a, 2*big, true))
	const p = int64(100)
	c.block(p, c.stake(b, 3*big, true))
	c.wantStored(a, b, p)
	c.wantAt(p+1, a)
	c.wantAt(p+opD-1, a)
	c.wantAt(p+opD, b)
	c.wantAt(p+opD+1, b)
	if got := c.block(p + opD - 2); len(got) != 0 {
		t.Fatalf("promoted %v at P+D-2", got)
	}
	c.wantAt(p+opD-1, a)
	c.wantAt(p+opD, b)
	got := c.block(p + opD - 1)
	if len(got) != 1 || got[0] != c.n {
		t.Fatalf("promoted %v at P+D-1, want [%d]", got, c.n)
	}
	c.wantStored(b, noOp, 0)
	c.wantAt(p+opD, b)
	c.wantAt(p+opD+1, b)
}

// A third party's lock does not raise a candidate (Task 2's OwnStake).
func TestOperatorThirdPartyLockDoesNotCount(t *testing.T) {
	c := newOpChain(t)
	a, b, payer := opAddr(1), opAddr(2), opAddr(3)
	c.block(40, c.stake(a, 2*big, true))
	c.block(50, c.stake(b, big, true))
	c.block(60, c.lockFor(b, payer, 5*big))
	c.wantStored(a, noOp, 0)
}

// (b) The operator unstakes everything and nobody else is operational: a
// change to "none" is pending, the operator keeps operating; a candidate
// appearing within the day takes the pending place without restarting the
// clock.
func TestOperatorLeavesCandidateAppearsWithinTheDay(t *testing.T) {
	c := newOpChain(t)
	a, b := opAddr(1), opAddr(2)
	c.block(40, c.stake(a, big, true))
	const p = int64(100)
	c.block(p, c.unstake(a, big))
	c.wantStored(a, noOp, p)
	c.wantAt(p+1, a)
	c.wantAt(p+opD, noOp)
	c.block(p+100, c.stake(b, big, true))
	c.wantStored(a, b, p)
	c.block(p + opD - 1)
	c.wantStored(b, noOp, 0)
}

// (b) ... and after "none" took effect, the next candidate is the operator at
// once.
func TestOperatorNoneThenCandidateAtOnce(t *testing.T) {
	c := newOpChain(t)
	a, b := opAddr(1), opAddr(2)
	c.block(40, c.stake(a, big, true))
	const p = int64(100)
	c.block(p, c.unstake(a, big))
	if got := c.block(p + opD - 1); len(got) != 1 {
		t.Fatalf("the change to none was not promoted: %v", got)
	}
	c.wantStored(noOp, noOp, 0)
	c.wantAt(p+opD, noOp)
	c.block(p+opD+5, c.stake(b, big, true))
	c.wantStored(b, noOp, 0)
	c.wantAt(p+opD+6, b)
}

// (c) Leapfrogging candidates while the operator holds stake: each new
// candidate restarts the clock.
func TestOperatorLeapfrogRestartsWhileTheOperatorHoldsStake(t *testing.T) {
	c := newOpChain(t)
	a, b, d := opAddr(1), opAddr(2), opAddr(3)
	c.block(40, c.stake(a, 5*big, true))
	c.block(100, c.stake(b, 6*big, true))
	c.wantStored(a, b, 100)
	c.block(200, c.stake(d, 7*big, true))
	c.wantStored(a, d, 200)
	if got := c.block(100 + opD - 1); len(got) != 0 {
		t.Fatalf("promoted %v on the first candidate's day", got)
	}
	c.block(200 + opD - 1)
	c.wantStored(d, noOp, 0)
}

// (c) ... and while the operator holds none, the clock keeps running:
// whoever leads at the end of the day takes over.
func TestOperatorLeapfrogKeepsTheClockWhenTheOperatorLeft(t *testing.T) {
	c := newOpChain(t)
	a, b, d := opAddr(1), opAddr(2), opAddr(3)
	c.block(40, c.stake(a, 5*big, true))
	c.block(100, c.unstake(a, 5*big))
	c.wantStored(a, noOp, 100)
	c.block(150, c.stake(b, 6*big, true))
	c.wantStored(a, b, 100)
	c.block(200, c.stake(d, 7*big, true))
	c.wantStored(a, d, 100)
	c.block(100 + opD - 1)
	c.wantStored(d, noOp, 0)
}

// (d) The pending candidate loses its lead to the current operator (cleared)
// and regains it (a new day).
func TestOperatorPendingClearedAndRegained(t *testing.T) {
	c := newOpChain(t)
	a, b := opAddr(1), opAddr(2)
	c.block(40, c.stake(a, 5*big, true))
	c.block(100, c.stake(b, 6*big, true))
	c.wantStored(a, b, 100)
	c.block(136, c.stake(a, 2*big, true))
	c.wantStored(a, noOp, 0)
	c.block(200, c.stake(b, 2*big, true))
	c.wantStored(a, b, 200)
	if got := c.block(100 + opD - 1); len(got) != 0 {
		t.Fatalf("the cleared change was promoted: %v", got)
	}
	c.block(200 + opD - 1)
	c.wantStored(b, noOp, 0)
}

// A change recorded in a block cannot be due in that block.
func TestOperatorRecordedChangeNotDueInItsBlock(t *testing.T) {
	c := newOpChain(t)
	a, b := opAddr(1), opAddr(2)
	c.block(40, c.stake(a, big, true))
	if got := c.block(100, c.stake(b, 2*big, true)); len(got) != 0 {
		t.Fatalf("promoted %v in the recording block", got)
	}
}

// A zero-stake operator (it left, a change is pending) still operates: the
// account stays eligible on the delegators' stake and the old operator is
// the one IsTop128StakingNode admits.
func TestOperatorWithZeroStakeStillOperates(t *testing.T) {
	c := newOpChain(t)
	a, d := opAddr(1), opAddr(2)
	c.block(40, c.stake(a, big, true))
	c.block(50, c.stake(d, 2*big, false))
	c.block(100, c.unstake(a, big))
	if !IsTop128StakingNode(c.n, a, 101) {
		t.Fatal("the departed operator no longer operates during its day")
	}
	if !IsTop128StakingNode(c.n, a, 100+opD-1) {
		t.Fatal("the departed operator does not operate up to its last block")
	}
	if IsTop128StakingNode(c.n, a, 100+opD) || IsEligibleDelegatedAccount(c.n, 100+opD) {
		t.Fatal("the account still has an operator after the change to none")
	}
	_, _, op := GetStakedInDelegatedAccount(c.n, 101)
	if op.Address != a.ByteValue || op.Balance != 0 {
		t.Fatalf("GetStakedInDelegatedAccount operator %x balance %d", op.Address[:2], op.Balance)
	}
}

// (e) A snapshot read below a promotion answers for a later height: the
// fork gate reads one up to MinNumberOfBlocksInStake below the parent.
func TestOperatorSnapshotBelowAPromotion(t *testing.T) {
	c := newOpChain(t)
	a, b := opAddr(1), opAddr(2)
	c.block(40, c.stake(a, 2*big, true))
	const p = int64(100)
	c.block(p, c.stake(b, 3*big, true))
	c.block(p + opD - 10)
	snap := snapshotOfLive(p + opD - 10)
	c.block(p + opD - 1)
	for _, tc := range []struct {
		h  int64
		op common.Address
	}{{p + opD - 1, a}, {p + opD, b}, {p + opD + 1, b}} {
		if !snap.IsTop128StakingNode(c.n, tc.op, tc.h) {
			t.Fatalf("snapshot at %d: %x does not operate at %d", snap.Height, tc.op.ByteValue[:2], tc.h)
		}
		if got := snap.OperatorAt(c.n, tc.h); got != tc.op {
			t.Fatalf("snapshot OperatorAt(%d) = %x", tc.h, got.ByteValue[:2])
		}
		if live := OperatorAt(c.n, tc.h); tc.h >= p+opD && live != tc.op {
			t.Fatalf("live OperatorAt(%d) = %x", tc.h, live.ByteValue[:2])
		}
	}
}

func snapshotOfLive(height int64) *StakingSnapshot {
	StakingRWMutex.RLock()
	defer StakingRWMutex.RUnlock()
	var cp [256]StakingAccountsType
	for i := range StakingAccounts {
		cp[i] = StakingAccounts[i]
		m := make(map[[common.AddressLength]byte]StakingAccount, len(StakingAccounts[i].AllStakingAccounts))
		for k, v := range StakingAccounts[i].AllStakingAccounts {
			m[k] = v
		}
		cp[i].AllStakingAccounts = m
	}
	return &StakingSnapshot{Height: height, accounts: &cp}
}

// The three fields are marshalled (snapshots, rewind) and an old encoding
// decodes with no operator.
func TestOperatorFieldsMarshal(t *testing.T) {
	at := StakingAccountsType{
		AllStakingAccounts: map[[common.AddressLength]byte]StakingAccount{},
		StakeChangedAt:     7,
		Operator:           opAddr(1).ByteValue,
		PendingOperator:    opAddr(2).ByteValue,
		PendingSince:       1234,
	}
	var back StakingAccountsType
	if err := back.Unmarshal(at.Marshal()); err != nil {
		t.Fatal(err)
	}
	if back.Operator != at.Operator || back.PendingOperator != at.PendingOperator || back.PendingSince != 1234 || back.StakeChangedAt != 7 {
		t.Fatalf("round trip: %+v", back)
	}
}

// (f) Rewind across a promotion: the snapshot before it restores the pending
// change, and re-applying the block promotes again.
func TestOperatorRewindAcrossAPromotion(t *testing.T) {
	withStakingTestDB(t)
	c := newOpChain(t)
	a, b := opAddr(1), opAddr(2)
	c.block(40, c.stake(a, 2*big, true))
	const p = int64(100)
	c.block(p, c.stake(b, 3*big, true))
	if err := StoreStakingAccounts(p + opD - 2); err != nil {
		t.Fatal(err)
	}
	c.block(p + opD - 1)
	c.wantStored(b, noOp, 0)
	if err := LoadStakingAccounts(p + opD - 2); err != nil {
		t.Fatal(err)
	}
	c.wantStored(a, b, p)
	c.wantAt(p+opD-1, a)
	c.block(p + opD - 1)
	c.wantStored(b, noOp, 0)
}

// Genesis: the candidate of the allocation operates from height 0, nothing
// pending; recording at height 0 is always immediate, even over an operator
// recorded before.
func TestOperatorAtGenesisIsImmediate(t *testing.T) {
	c := newOpChain(t)
	a, b := opAddr(1), opAddr(2)
	put := func(x common.Address, amount int64) {
		StakingAccounts[c.n].AllStakingAccounts[x.ByteValue] = StakingAccount{
			StakedBalance: amount, OperationalAccount: true, Address: x.ByteValue,
		}
	}
	put(a, big)
	RecordOperatorCandidate(c.n, 0)
	c.wantStored(a, noOp, 0)
	put(b, 2*big)
	RecordOperatorCandidate(c.n, 0)
	c.wantStored(b, noOp, 0)
	c.wantAt(1, b)
}

// Fix round 1, I-1: "no operator takes the candidate at once" holds only for
// an account holding no stake but the candidate's own. With delegators'
// stake in it (matured, so ProducerStakeMatured would admit any operator),
// the first operator is a pending change and waits the delay; a change of
// candidate meanwhile keeps the clock (nobody operates).
func TestOperatorFirstOneWaitsWhenOthersHoldStake(t *testing.T) {
	c := newOpChain(t)
	d, a, b := opAddr(4), opAddr(1), opAddr(2)
	c.block(40, c.stake(d, 3*big, false))
	c.wantStored(noOp, noOp, 0)
	const p = int64(100)
	c.block(p, c.stake(a, big, true))
	c.wantStored(noOp, a, p)
	c.wantAt(p+1, noOp)
	c.wantAt(p+opD-1, noOp)
	c.wantAt(p+opD, a)
	c.block(p+50, c.stake(b, 2*big, true))
	c.wantStored(noOp, b, p)
	if got := c.block(p + opD - 1); len(got) != 1 {
		t.Fatalf("the first operator was not promoted on the day: %v", got)
	}
	c.wantStored(b, noOp, 0)
}

// A genesis account with stake but no operational staker has no operator;
// a later candidate waits the delay.
func TestOperatorGenesisWithoutOperatorThenACandidate(t *testing.T) {
	c := newOpChain(t)
	d, a := opAddr(4), opAddr(1)
	StakingAccounts[c.n].AllStakingAccounts[d.ByteValue] = StakingAccount{StakedBalance: 3 * big, Address: d.ByteValue}
	RecordOperatorCandidate(c.n, 0)
	c.wantStored(noOp, noOp, 0)
	c.block(100, c.stake(a, big, true))
	c.wantStored(noOp, a, 100)
	c.wantAt(100+opD, a)
}

// M-2: the pending operator unstakes everything. While the operator holds
// stake, the operator is the candidate again: cleared.
func TestOperatorPendingLeavesWhileTheOperatorHoldsStake(t *testing.T) {
	c := newOpChain(t)
	a, b := opAddr(1), opAddr(2)
	c.block(40, c.stake(a, big, true))
	c.block(100, c.stake(b, 2*big, true))
	c.wantStored(a, b, 100)
	c.block(150, c.unstake(b, 2*big))
	c.wantStored(a, noOp, 0)
}

// ... and after the operator left: a pending change to none, the clock kept.
func TestOperatorPendingLeavesAfterTheOperatorLeft(t *testing.T) {
	c := newOpChain(t)
	a, b := opAddr(1), opAddr(2)
	c.block(40, c.stake(a, big, true))
	c.block(100, c.unstake(a, big))
	c.block(150, c.stake(b, 2*big, true))
	c.wantStored(a, b, 100)
	c.block(200, c.unstake(b, 2*big))
	c.wantStored(a, noOp, 100)
	c.block(100 + opD - 1)
	c.wantStored(noOp, noOp, 0)
}

// M-2: the departed operator stakes again without taking the lead: it holds
// operational stake again, so the next change of candidate restarts the
// clock.
func TestOperatorDepartedRestakesThenCandidateChangeRestarts(t *testing.T) {
	c := newOpChain(t)
	a, b, d := opAddr(1), opAddr(2), opAddr(3)
	c.block(40, c.stake(a, 2*big, true))
	c.block(100, c.unstake(a, 2*big))
	c.block(150, c.stake(b, 3*big, true))
	c.wantStored(a, b, 100)
	c.block(200, c.stake(a, big, true))
	c.wantStored(a, b, 100)
	c.block(300, c.stake(d, 4*big, true))
	c.wantStored(a, d, 300)
}

// M-2: promotion catches up when the state is several blocks past due.
func TestOperatorPromotionCatchesUp(t *testing.T) {
	c := newOpChain(t)
	a, b := opAddr(1), opAddr(2)
	c.block(40, c.stake(a, big, true))
	c.block(100, c.stake(b, 2*big, true))
	c.wantAt(100+opD+10, b)
	if got := PromoteDueOperators(100 + opD + 5); len(got) != 1 {
		t.Fatalf("a change past due was not promoted: %v", got)
	}
	c.wantStored(b, noOp, 0)
}

// M-1: an encoding from before the operator fields decodes with no operator
// and keeps StakeChangedAt.
func TestOperatorFieldsAbsentInAnOldEncoding(t *testing.T) {
	at := StakingAccountsType{
		AllStakingAccounts: map[[common.AddressLength]byte]StakingAccount{opAddr(1).ByteValue: {StakedBalance: 5, Address: opAddr(1).ByteValue}},
		StakeChangedAt:     7,
		Operator:           opAddr(1).ByteValue,
		PendingOperator:    opAddr(2).ByteValue,
		PendingSince:       1234,
	}
	b := at.Marshal()
	old := b[:len(b)-2*common.AddressLength-8]
	var back StakingAccountsType
	if err := back.Unmarshal(old); err != nil {
		t.Fatal(err)
	}
	var none [common.AddressLength]byte
	if back.StakeChangedAt != 7 || back.Operator != none || back.PendingOperator != none || back.PendingSince != 0 || len(back.AllStakingAccounts) != 1 {
		t.Fatalf("old encoding decoded as %+v", back)
	}
}
