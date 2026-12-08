package account

import (
	"bytes"
	"fmt"
	"math/rand"
	"sort"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// AUD5-3E-2 (design section 2, DELTA-06): one per-block view of the staking
// totals answers every eligibility question. It is node-local and must
// change no verdict: the references below are the readers as they were
// before the view (accountsStakingStates.go, stage 3E Task 1), kept here
// verbatim as the test's oracle.

// refDelegatedTotalsOf is the former delegatedTotalsOf.
func refDelegatedTotalsOf(s *[256]StakingAccountsType) [256]int64 {
	var totals [256]int64
	for id, delegated := range s {
		for _, staking := range delegated.AllStakingAccounts {
			totals[id] += staking.StakedBalance
		}
	}
	return totals
}

// refEligibleOperatorOf is the former eligibleOperatorOf.
func refEligibleOperatorOf(s *[256]StakingAccountsType, totals *[256]int64, delegatedAccount int, height int64) ([common.AddressLength]byte, bool) {
	var none [common.AddressLength]byte
	targetStake := totals[delegatedAccount]
	if targetStake < common.MinStakingForNode {
		return none, false
	}

	selectedOperator := operatorAt(&s[delegatedAccount], height)
	if selectedOperator == none {
		return none, false
	}

	targetTime := s[delegatedAccount].StakeChangedAt
	rank := 1
	for id, stake := range totals {
		if id == delegatedAccount {
			continue
		}
		candidateTime := s[id].StakeChangedAt
		if stake > targetStake ||
			(stake == targetStake && (candidateTime < targetTime ||
				(candidateTime == targetTime && id < delegatedAccount))) {
			rank++
		}
	}
	return selectedOperator, rank <= MaxActiveStakingNodes
}

// refAnswers is the former readers' answers for every id of s at height,
// each computed by the former bodies (IsTop128StakingNode,
// IsEligibleDelegatedAccount, GetStakedInEligibleDelegatedAccounts,
// IsAttester) - the totals once per state, as each former call did for itself.
type refAnswers struct {
	eligible      [256]bool
	selected      [256][common.AddressLength]byte
	attesterOp    [256][common.AddressLength]byte // zero: no attester
	eligibleStake int64
}

func refAnswersOf(s *[256]StakingAccountsType, height int64) *refAnswers {
	r := &refAnswers{}
	totals := refDelegatedTotalsOf(s)
	var none [common.AddressLength]byte
	for id := 1; id < len(s); id++ {
		selected, ok := refEligibleOperatorOf(s, &totals, id, height)
		r.eligible[id], r.selected[id] = ok, selected
		if ok {
			r.eligibleStake += totals[id]
			continue
		}
		// The former IsAttester body, for the operator it would admit.
		op := operatorAt(&s[id], height)
		if op == none || totals[id] < common.MinStakingForAttester {
			continue
		}
		if maturedStakeOf(s, id, height-1, common.MinNumberOfBlocksInStake) >= common.MinStakingForAttester {
			r.attesterOp[id] = op
		}
	}
	return r
}

func (r *refAnswers) isEligible(id int) bool { return id > 0 && id < 256 && r.eligible[id] }

func (r *refAnswers) isTop128(id int, op common.Address) bool {
	return r.isEligible(id) && bytes.Equal(r.selected[id][:], op.GetBytes())
}

func (r *refAnswers) isAttester(id int, op common.Address) bool {
	var none [common.AddressLength]byte
	return id > 0 && id < 256 && r.attesterOp[id] != none && bytes.Equal(r.attesterOp[id][:], op.GetBytes())
}

const viewTestHeight = int64(100_000)

// viewTestHeights are the two heights every state is judged at: one before a
// pending operator change takes effect and one after.
var viewTestHeights = []int64{viewTestHeight, viewTestHeight + common.OperatorChangeDelayBlocks}

func viewTestAddr(b byte) [common.AddressLength]byte {
	return [common.AddressLength]byte{b, 0x3E, 0x02}
}

// randomStakingState is a seeded staking state built to straddle every edge
// of the readers: id 0 with stake, ties of totals with equal and different
// StakeChangedAt, more than 128 accounts above the node minimum in some
// states, operators set, pending (due at one test height, not the other) or
// none, deposits in and out of the maturity window, early-withdrawn
// third-party deposits larger than an entry's balance, and totals on both
// sides of the attester and node minimums.
func randomStakingState(r *rand.Rand) *[256]StakingAccountsType {
	var s [256]StakingAccountsType
	amounts := []int64{
		0, 1,
		common.MinStakingForAttester - 1, common.MinStakingForAttester, common.MinStakingForAttester + 1,
		2 * common.MinStakingForAttester,
		common.MinStakingForNode - 1, common.MinStakingForNode, common.MinStakingForNode + 1,
		3 * common.MinStakingForNode,
	}
	crowd := r.Intn(4) == 0 // many validators: the top-128 cut binds
	for id := range s {
		s[id].AllStakingAccounts = map[[common.AddressLength]byte]legacyStakingAccount{}
		if !crowd && r.Intn(3) == 0 {
			continue
		}
		entries := 1 + r.Intn(3)
		for e := 0; e < entries; e++ {
			addr := viewTestAddr(byte(r.Intn(8)))
			sa := legacyStakingAccount{StakingAccount: StakingAccount{Address: addr, StakedBalance: amounts[r.Intn(len(amounts))]}, StakingDetails: map[int64][]StakingDetail{}}
			if crowd && e == 0 {
				sa.StakedBalance = common.MinStakingForNode * int64(1+r.Intn(3))
			}
			for d := r.Intn(4); d > 0; d-- {
				// Heights around the window below either test height, and
				// key 0 (never in the window).
				var h int64
				switch r.Intn(4) {
				case 0:
					h = 0
				case 1:
					h = viewTestHeights[r.Intn(2)] - 1 - int64(r.Intn(int(common.MinNumberOfBlocksInStake)+3))
				case 2:
					h = viewTestHeights[r.Intn(2)] - int64(r.Intn(3))
				default:
					h = int64(1 + r.Intn(int(viewTestHeight)))
				}
				amt := amounts[r.Intn(len(amounts))]
				if r.Intn(4) == 0 {
					amt = -amt
				}
				sa.StakingDetails[h] = append(sa.StakingDetails[h], StakingDetail{Amount: amt})
			}
			s[id].AllStakingAccounts[addr] = sa
		}
		s[id].StakeChangedAt = int64(r.Intn(3))
		switch r.Intn(4) {
		case 0: // no operator
		case 1:
			s[id].Operator = viewTestAddr(byte(r.Intn(8)))
		case 2: // a pending change due between the two heights
			s[id].Operator = viewTestAddr(byte(r.Intn(8)))
			s[id].PendingOperator = viewTestAddr(byte(r.Intn(8)))
			s[id].PendingSince = viewTestHeight - common.OperatorChangeDelayBlocks + 1 + int64(r.Intn(int(common.OperatorChangeDelayBlocks)))
		default: // a change to none, or a first operator, pending
			s[id].PendingOperator = viewTestAddr(byte(r.Intn(8)))
			s[id].PendingSince = viewTestHeight - int64(r.Intn(2))*common.OperatorChangeDelayBlocks
		}
	}
	return &s
}

// compareViewToReference checks every answer of v against the references.
func compareViewToReference(t *testing.T, ctx string, s *[256]StakingAccountsType, ref *refAnswers, v *DelegatedView, h int64) {
	t.Helper()
	if v.Height() != h {
		t.Fatalf("%s: view height %d, want %d", ctx, v.Height(), h)
	}
	if got, want := v.EligibleStake(), ref.eligibleStake; got != want {
		t.Fatalf("%s at %d: EligibleStake %d, reference %d", ctx, h, got, want)
	}
	candidates := []common.Address{{}}
	for b := byte(0); b < 8; b++ {
		candidates = append(candidates, common.Address{ByteValue: viewTestAddr(b)})
	}
	for id := -1; id <= 256; id++ {
		if got, want := v.IsEligible(id), ref.isEligible(id); got != want {
			t.Fatalf("%s at %d: IsEligible(%d) %v, reference %v", ctx, h, id, got, want)
		}
		wantMatured := int64(0)
		if id > 0 && id < 256 {
			wantMatured = maturedStakeOf(s, id, h-1, common.MinNumberOfBlocksInStake)
		}
		if got := v.Matured(id); got != wantMatured {
			t.Fatalf("%s at %d: Matured(%d) %d, reference %d", ctx, h, id, got, wantMatured)
		}
		for _, op := range candidates {
			if got, want := v.IsTop128StakingNode(id, op), ref.isTop128(id, op); got != want {
				t.Fatalf("%s at %d: IsTop128StakingNode(%d, %x) %v, reference %v", ctx, h, id, op.ByteValue[:3], got, want)
			}
			if got, want := v.IsAttester(id, op), ref.isAttester(id, op); got != want {
				t.Fatalf("%s at %d: IsAttester(%d, %x) %v, reference %v", ctx, h, id, op.ByteValue[:3], got, want)
			}
		}
	}
}

func TestDelegatedViewMatchesOldReaders(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	savedFamily := liveStaking
	t.Cleanup(func() { liveStaking = savedFamily; BumpStakingGeneration() })
	r := rand.New(rand.NewSource(0x3E2))
	validators, attesters, cut := 0, 0, 0
	for i := 0; i < 300; i++ {
		s := randomStakingState(r)
		for _, h := range viewTestHeights {
			ref := refAnswersOf(s, h)
			compareViewToReference(t, "NewDelegatedView", s, ref, viewFromStakingAccounts(s, h), h)

			records := decoded(snapshotFromShards(h-1, s))
			snap := NewDelegatedView(records, h)
			compareViewToReference(t, "snapshot view", s, ref, snap, h)

			liveStaking = stakingFamily{delegated: *records}
			BumpStakingGeneration()
			compareViewToReference(t, "live view", s, ref, LiveView(h), h)
			if got := GetStakedInEligibleDelegatedAccounts(h); got != ref.eligibleStake {
				t.Fatalf("state %d at %d: GetStakedInEligibleDelegatedAccounts %d, reference %d", i, h, got, ref.eligibleStake)
			}
			above := 0
			for id := 1; id < 256; id++ {
				if ref.isEligible(id) {
					validators++
				}
				if ref.attesterOp[id] != ([common.AddressLength]byte{}) {
					attesters++
				}
				if refDelegatedTotalsOf(s)[id] >= common.MinStakingForNode && operatorAt(&s[id], h) != ([common.AddressLength]byte{}) {
					above++
				}
			}
			if above > MaxActiveStakingNodes {
				cut++
			}
			// The global wrappers and the snapshot's methods (each builds a
			// view per call): a sample of ids, the rank boundary included.
			for _, id := range []int{-1, 0, 1, 2, 64, 127, 128, 129, 200, 254, 255, 256} {
				if got, want := IsEligibleDelegatedAccount(id, h), ref.isEligible(id); got != want {
					t.Fatalf("state %d at %d: IsEligibleDelegatedAccount(%d) %v, reference %v", i, h, id, got, want)
				}
				op := common.Address{}
				if id > 0 && id < 256 {
					op = common.Address{ByteValue: operatorAt(&s[id], h)}
				}
				if got, want := IsTop128StakingNode(id, op, h), ref.isTop128(id, op); got != want {
					t.Fatalf("state %d at %d: IsTop128StakingNode(%d) %v, reference %v", i, h, id, got, want)
				}
				if got, want := IsAttester(id, op, h), ref.isAttester(id, op); got != want {
					t.Fatalf("state %d at %d: IsAttester(%d) %v, reference %v", i, h, id, got, want)
				}
				if got, want := snap.IsTop128StakingNode(id, op), ref.isTop128(id, op); got != want {
					t.Fatalf("state %d at %d: snapshot IsTop128StakingNode(%d) %v, reference %v", i, h, id, got, want)
				}
				if got, want := snap.IsAttester(id, op), ref.isAttester(id, op); got != want {
					t.Fatalf("state %d at %d: snapshot IsAttester(%d) %v, reference %v", i, h, id, got, want)
				}
			}
		}
	}
	// The generator must reach both roles and the top-128 cut, or the
	// comparison proves little.
	if validators == 0 || attesters == 0 || cut == 0 {
		t.Fatalf("the random states made %d validators, %d attesters and %d top-128 cuts: all must occur", validators, attesters, cut)
	}
	var nilView *DelegatedView
	if nilView.IsTop128StakingNode(1, common.Address{}) || nilView.IsAttester(1, common.Address{}) ||
		nilView.IsEligible(1) || nilView.EligibleStake() != 0 || nilView.Total(1) != 0 || nilView.Matured(1) != 0 {
		t.Fatal("a nil view answered something")
	}
}

// The generation moves with every change of the live staking state, so a
// view memoised on (height, generation) is never stale.
func TestViewGenerationBumpsOnRewindAndLoad(t *testing.T) {
	defer TakeWriterForTest()()

	logger.InitLogger()
	defer logger.CloseLogger()
	withStakingTestDB(t)
	initTestStakingAccounts()
	ResetOperatorTriggers()
	const id = 9
	a, b, payer := attesterTestOperator(31), attesterTestOperator(32), attesterTestOperator(33)
	grew := func(what string, step func() error) {
		t.Helper()
		before := StakingGeneration()
		if err := step(); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if StakingGeneration() <= before {
			t.Fatalf("%s did not move the staking generation", what)
		}
	}
	grew("Stake", func() error {
		defer TakeWriterForTest()()
		return Stake(a.ByteValue, id, common.MinStakingForNode, 100, 1, true)
	})
	grew("operator recording", func() error {
		defer TakeWriterForTest()()
		RecordTouchedOperatorCandidates(100)
		return nil
	})
	grew("a larger Stake", func() error {
		defer TakeWriterForTest()()
		return Stake(b.ByteValue, id, 2*common.MinStakingForNode, 200, 2, true)
	})
	RecordTouchedOperatorCandidates(200)
	grew("operator promotion", func() error {
		defer TakeWriterForTest()()

		due := 200 + common.OperatorChangeDelayBlocks - 1
		if got := PromoteDueOperators(due); len(got) != 1 || got[0] != id {
			t.Fatalf("PromoteDueOperators(%d) = %v, want [%d]", due, got, id)
		}
		return nil
	})
	grew("StakeLockedFor", func() error {
		defer TakeWriterForTest()()

		return StakeLockedFor(a.ByteValue, payer.ByteValue, id, common.MinStakingUser, common.MinStakingUser, common.MinStakingUser, 300, 3, 1)
	})
	grew("Unstake", func() error {
		defer TakeWriterForTest()()
		return Unstake(a.ByteValue, id, -common.MinStakingUser, 400, 4)
	})
	grew("ReloadMirrors", func() error { ReloadMirrors(); return nil })
	grew("BumpStakingGeneration", func() error { BumpStakingGeneration(); return nil })
}

// maturedStakeOf is MaturedStakeInDelegatedAccount over the staking state s:
// the sum over the entries e of max(0, StakedBalance_e - windowDeposits_e),
// windowDeposits_e being what MaturityWindowDeposits commits for e.
//
// The floor is per entry because a third-party lock (StakeLockedFor) records
// its deposit in the RECIPIENT's entry without moving the recipient's
// LastStakeHeight (the pacing exemption: otherwise a lock every 36 blocks
// would stop the owner from ever unstaking). The recipient may therefore
// unstake it as soon as it is released, leaving a deposit in the window with
// no balance behind it. Summed across entries that deposit used to lower the
// whole delegated account's matured stake for the window, which on a
// one-validator chain with no margin left no eligible producer for good. An
// entry's own deposits are paced, so only such early-withdrawn third-party
// deposits ever exceed an entry's balance, and they now count zero for that
// entry alone.
func maturedStakeOf(s *[256]StakingAccountsType, n int, height, window int64) int64 {
	if n <= 0 || n >= len(s) {
		return 0
	}
	total := int64(0)
	for _, sa := range s[n].AllStakingAccounts {
		matured := sa.StakedBalance
		for _, dep := range MaturityWindowDeposits(sa, height, window) {
			matured -= dep.Amount
		}

		if matured > 0 {
			total += matured
		}
	}
	return total
}

// inMaturityWindow reports whether staking detail key h falls in the window
// blocks up to and including height. Key 0 (genesis details and the
// pruneStakingDetails aggregate) never does.
func inMaturityWindow(h, height, window int64) bool {
	return h > 0 && h > height-window && h <= height
}

func positiveDeposits(details []StakingDetail) int64 {
	sum := int64(0)
	for _, d := range details {
		if d.Amount > 0 {
			sum += d.Amount
		}
	}
	return sum
}

// MaturityWindowDeposits is exactly what maturedStakeOf subtracts for sa: the
// positive deposits per height in the window blocks up to and including
// height, by ascending height, heights without a positive deposit left out.
// The state root commits to it (audit 2026-12-04 M9). The caller holds
// stakingRWMutex.
func MaturityWindowDeposits(sa legacyStakingAccount, height, window int64) []HeightAmount {
	if sa.StakingDetails == nil {
		var out []HeightAmount
		for _, d := range sa.deposits {
			if inMaturityWindow(d.Height, height, window) {
				out = append(out, d)
			}
		}
		return out
	}
	var out []HeightAmount
	for h, details := range sa.StakingDetails {
		if !inMaturityWindow(h, height, window) {
			continue
		}
		if amt := positiveDeposits(details); amt != 0 {
			out = append(out, HeightAmount{Height: h, Amount: amt})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Height < out[j].Height })
	return out
}

func viewFromStakingAccounts(s *[256]StakingAccountsType, height int64) *DelegatedView {
	v := &DelegatedView{height: height}
	for id := range s {
		for _, staking := range s[id].AllStakingAccounts {
			v.total[id] += staking.StakedBalance
		}
		v.changedAt[id] = s[id].StakeChangedAt
		if id > 0 {
			v.op[id] = operatorAt(&s[id], height)
			v.matured[id] = maturedStakeOf(s, id, height-1, common.MinNumberOfBlocksInStake)
		}
	}
	return v.rank()
}

// snapshotFromShards folds each entry's capped deposit steps once when reading
// the checkpoint. Later views need only the delegated records.
func snapshotFromShards(height int64, shards *[256]StakingAccountsType) (*[256]Delegated, error) {
	s := new([256]Delegated)
	for id := range shards {
		t := &shards[id]
		d := Delegated{StakeChangedAt: t.StakeChangedAt, Operator: t.Operator, PendingOperator: t.PendingOperator, PendingSince: t.PendingSince, RandCommit: t.RandCommit, RandCommitHeight: t.RandCommitHeight}
		for _, sa := range t.AllStakingAccounts {
			sum, ok := common.AddInt64Checked(d.Total, sa.StakedBalance)
			if !ok || sa.StakedBalance < 0 {
				return nil, fmt.Errorf("invalid stake total for delegated account %d", id)
			}
			d.Total = sum
			if sa.StakedBalance > 0 {
				d.Stakers++
				deposits := MaturityWindowDeposits(sa, height, common.MinNumberOfBlocksInStake)
				var err error
				d.Schedule, err = ApplyScheduleDelta(d.Schedule, nil, EntrySteps(sa.StakedBalance, deposits))
				if err != nil {
					return nil, err
				}
			}
		}
		s[id] = d
	}
	return s, nil
}
