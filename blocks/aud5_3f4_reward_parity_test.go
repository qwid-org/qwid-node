package blocks

// Stage 3F Task 4 (design 5.2, "Reward parity"): the accumulator against
// today's per-block payout. refDistributeReward is today's distributeReward
// (processBlock.go) copied verbatim but for its four state accessors, which
// read and write a plain map here. Over a seeded run of stakes, unstakes,
// third-party stakes, exits, operator percentages, attester payouts with
// perMille 0 and withdrawals, both payouts run side by side and:
//
//   - per delegated account and block, EXACTLY: sum of the 3F entries'
//     rewards + unsettled == sum of today's rewards (the same coins are
//     owed; withdrawals take the same amounts from both);
//   - per operator, EXACTLY: its 3F credits == the sum of its cuts
//     amount * perMille / 1000; today it also took each block's remainder,
//     rest - sum(floor(rest * S_i / T)), which is < (stakers with stake);
//   - per staker s, its stake-share of the rewards (everything but the
//     operator credits), old_s today and new_s in 3F (settled + accrued +
//     withdrawn), satisfies design 5.2's bound (ruling R22)
//         old_s - n_s - ceil((Drift_s + B_s) / 2^64)
//             <=  new_s  <=  old_s + K_s + ceil((F_s + Drift_s) / 2^64)
//     with, over the Distributes b = 1..N of s's account (stake S_b of s
//     and total T_b at Distribute b, rem_b the rem it leaves, rem_b < T_b):
//       n_s     the closures of an interval of s with stake > 0 (a Settle,
//               or the final read: each floors once);
//       K_s     the Distributes at which s held stake (today floors once per
//               paid block);
//       F_s     = sum_b S_b * F_b / T_b, F_b the fractions settlements put
//               into rem since Distribute b-1 (the share of rem, D9);
//       Drift_s = sum_{b<N} rem_b * |S_{b+1}/T_{b+1} - S_b/T_b|: the drift of
//               rem across a change of s's share - each change moves s by
//               less than T_b/2^64 base unit (< 2^-6), and by less than
//               S*|T_b - T_{b+1}|/(T_{b+1} * 2^64) when only the total moved;
//       B_s     = rem_N * S_N / T_N < S_N: what still waits in rem;
//     F_s, Drift_s and B_s in 2^-64 base units, summed with ceilings (an
//     over-estimate of at most one 2^-64 unit per term). No precondition on
//     the magnitudes;
//   - minted == sum over accounts of (rewards + unsettled) + withdrawn, on
//     both sides, at every block (the supply equation's reward term).

import (
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// refState is today's staking state of one delegated account, reduced to
// what distributeReward reads and writes.
type refState struct {
	stakes  map[[common.AddressLength]byte]int64 // the entries (present, possibly 0)
	rewards map[[common.AddressLength]byte]int64
}

// refDistributeReward is distributeReward of processBlock.go, verbatim but
// for: account.GetStakedInDelegatedAccount -> the map's entries;
// account.GetStakingAccountByAddressBytes -> presence in the map;
// account.Reward -> the map's rewards.
func refDistributeReward(st *refState, amount int64, operator [common.AddressLength]byte, perMille int64, recordZero bool) (int64, error) {
	if amount <= 0 && !recordZero {
		return 0, nil
	}
	type stakedAccount struct {
		Address [common.AddressLength]byte
		Balance int64
	}
	var staked []stakedAccount
	sum := int64(0)
	for a, s := range st.stakes {
		sum += s
		staked = append(staked, stakedAccount{Address: a, Balance: s})
	}
	if sum <= 0 {
		return amount, nil
	}
	if _, ok := st.stakes[operator]; !ok {
		return amount, nil
	}
	pay := func(a []byte, r int64) error {
		if r == 0 && !recordZero {
			return nil
		}
		var k [common.AddressLength]byte
		copy(k[:], a)
		if r < 0 {
			return fmt.Errorf("reward has to be larger than 0")
		}
		st.rewards[k] += r
		return nil
	}
	rewardOper := amount * perMille / 1000
	if err := pay(operator[:], rewardOper); err != nil {
		return 0, err
	}
	rest := amount - rewardOper
	bigReward := big.NewInt(rest)
	bigSum := big.NewInt(sum)
	for _, acc := range staked {
		if acc.Balance <= 0 {
			continue
		}
		userReward := new(big.Int).Div(new(big.Int).Mul(bigReward, big.NewInt(acc.Balance)), bigSum).Int64()
		if err := pay(acc.Address[:], userReward); err != nil {
			return 0, err
		}
		rest -= userReward
	}
	if rest < 0 {
		return 0, fmt.Errorf("reward distribution overpaid delegated account")
	}
	if rest == 0 {
		return 0, nil
	}
	return 0, pay(operator[:], rest)
}

// newAccount3F is the 3F state of one delegated account and the bound's
// per-account history: remPrev = rem_b and totalPrev = T_b of the last
// Distribute (rem_0 = 0, none yet: totalPrev 0).
type newAccount3F struct {
	d         account.Delegated
	entries   map[[common.AddressLength]byte]*account.StakingEntry
	remPrev   *big.Int
	totalPrev int64
}

func newNewAccount3F() *newAccount3F {
	return &newAccount3F{entries: map[[common.AddressLength]byte]*account.StakingEntry{}, remPrev: new(big.Int)}
}

func (a *newAccount3F) entry(s [common.AddressLength]byte) *account.StakingEntry {
	e := a.entries[s]
	if e == nil {
		e = &account.StakingEntry{Staker: s}
		a.entries[s] = e
	}
	return e
}

func u128Big(u account.U128) *big.Int {
	b := new(big.Int).SetUint64(u.Hi)
	b.Lsh(b, 64)
	return b.Or(b, new(big.Int).SetUint64(u.Lo))
}

// ceilDivBig is ceil(a / b) for a >= 0, b > 0.
func ceilDivBig(a, b *big.Int) *big.Int {
	q, r := new(big.Int).QuoRem(a, b, new(big.Int))
	if r.Sign() != 0 {
		q.Add(q, big.NewInt(1))
	}
	return q
}

// pay3F is design 5.2's pay(n, amount, operator, perMille).
func pay3F(t testing.TB, a *newAccount3F, amount int64, operator [common.AddressLength]byte, perMille int64) (cut int64) {
	cut, rest, err := account.RewardCut(amount, perMille)
	if err != nil {
		t.Fatal(err)
	}
	if a.d.Total > 0 {
		if err := a.d.Distribute(rest); err != nil {
			t.Fatal(err)
		}
		if err := account.Credit(a.entry(operator), cut); err != nil {
			t.Fatal(err)
		}
		return cut
	}
	if err := account.Credit(a.entry(operator), amount); err != nil {
		t.Fatal(err)
	}
	return amount
}

// stakerTrack holds the per-staker counters of the bound.
type stakerTrack struct {
	oldOp, newOp  int64 // operator credits (today: cut + remainder; 3F: cut)
	withdrawnOld  int64
	withdrawnNew  int64
	intervals     int64    // n_s without the final read
	settles       int64    // every Settle of the entry (stake changes, withdrawals)
	paidWithStake int64    // K_s
	prevS         int64    // S_b at the account's last Distribute
	frac          *big.Int // F_s, 2^-64 units
	drift         *big.Int // Drift_s, 2^-64 units
}

// simConfig: the magnitudes of a parity run.
type simConfig struct {
	accounts, stakers int
	opsMax            int                      // staking ops per block: 0..opsMax-1
	stakeIn           func(r *rand.Rand) int64 // a fresh stake
	reward            func(r *rand.Rand) int64 // minted per block
	perMille          func(r *rand.Rand) int64 // the producer's percentage
	maxTotal          int64                    // a staking op never takes an account above it
}

// smallConfig: the stakes, rewards and percentages of the original run.
var smallConfig = simConfig{accounts: 3, stakers: 8, opsMax: 3,
	stakeIn:  func(r *rand.Rand) int64 { return 1 + r.Int63n(1<<uint(1+r.Intn(30))) },
	reward:   func(r *rand.Rand) int64 { return 1 + r.Int63n(5_000_000_000) },
	perMille: func(r *rand.Rand) int64 { return r.Int63n(501) },
	maxTotal: math.MaxInt64 / 4}

// realisticConfig (ruling R22): stakes 2^40..2^56 base units, ~4.14e9
// minted per block (41.4 QWD), the producer at per mille 200, two delegated
// accounts within MaxTotalSupply.
var realisticConfig = simConfig{accounts: 2, stakers: 6, opsMax: 5,
	stakeIn:  func(r *rand.Rand) int64 { return 1<<40 + r.Int63n(1<<56-1<<40+1) },
	reward:   func(r *rand.Rand) int64 { return 4_140_000_000 - 50_000 + r.Int63n(100_001) },
	perMille: func(r *rand.Rand) int64 { return 200 },
	maxTotal: common.MaxTotalSupply / 2}

type paritySim struct {
	t         testing.TB
	r         *rand.Rand
	cfg       simConfig
	old       []*refState
	new3F     []*newAccount3F
	stakers   [][common.AddressLength]byte
	operators [][common.AddressLength]byte // operator of account i (always staked)
	track     []map[[common.AddressLength]byte]*stakerTrack
	minted    int64
	withOld   int64
	withNew   int64
	h         int64
	// observed: the largest deviation of a staker in each direction, and the
	// allowance of that staker when it was seen
	worstUp, worstDown           int64
	worstUpAllow, worstDownAllow int64
}

func newParitySim(t testing.TB, seed int64, cfg simConfig) *paritySim {
	s := &paritySim{t: t, r: rand.New(rand.NewSource(seed)), cfg: cfg}
	for i := 0; i < cfg.stakers; i++ {
		s.stakers = append(s.stakers, [common.AddressLength]byte{0x7e, byte(i)})
	}
	for n := 0; n < cfg.accounts; n++ {
		s.old = append(s.old, &refState{stakes: map[[common.AddressLength]byte]int64{}, rewards: map[[common.AddressLength]byte]int64{}})
		s.new3F = append(s.new3F, newNewAccount3F())
		s.track = append(s.track, map[[common.AddressLength]byte]*stakerTrack{})
		op := s.stakers[n%cfg.stakers]
		s.operators = append(s.operators, op)
		s.setStake(n, op, cfg.stakeIn(s.r))
	}
	return s
}

func (s *paritySim) tr(n int, a [common.AddressLength]byte) *stakerTrack {
	x := s.track[n][a]
	if x == nil {
		x = &stakerTrack{frac: new(big.Int), drift: new(big.Int)}
		s.track[n][a] = x
	}
	return x
}

// setStake changes a's stake in account n on both sides (3F: Settle first,
// through EntryStakeChange).
func (s *paritySim) setStake(n int, a [common.AddressLength]byte, newStake int64) {
	s.h++
	na := s.new3F[n]
	e := na.entry(a)
	if other := na.d.Total - e.Stake; newStake > s.cfg.maxTotal-other {
		newStake = s.cfg.maxTotal - other
	}
	if newStake < 0 || (a == s.operators[n] && newStake < 1) {
		return // the operator keeps stake
	}
	tr := s.tr(n, a)
	if e.Stake > 0 {
		tr.intervals++ // the Settle below closes an interval with stake
	}
	tr.settles++
	dep := int64(0)
	if newStake > e.Stake {
		dep = newStake - e.Stake
	}
	if err := account.EntryStakeChange(&na.d, e, s.h, newStake, dep, nil); err != nil {
		s.t.Fatal(err)
	}
	s.old[n].stakes[a] = newStake
}

// withdraw takes x from a's rewards in account n on both sides.
func (s *paritySim) withdraw(n int, a [common.AddressLength]byte) {
	na, st := s.new3F[n], s.old[n]
	e := na.entry(a)
	avail := account.EntryWithdrawable(na.d, *e)
	if st.rewards[a] < avail {
		avail = st.rewards[a]
	}
	if avail <= 0 {
		return
	}
	x := 1 + s.r.Int63n(avail)
	tr := s.tr(n, a)
	if e.Stake > 0 {
		tr.intervals++
	}
	tr.settles++
	if err := account.WithdrawSettled(&na.d, e, x); err != nil {
		s.t.Fatal(err)
	}
	st.rewards[a] -= x
	tr.withdrawnOld += x
	tr.withdrawnNew += x
	s.withOld += x
	s.withNew += x
}

// noteDistribute records, before Distribute b of account n, K_s, F_s and
// the drift of rem_{b-1} across the change of every staker's share.
func (s *paritySim) noteDistribute(n int) {
	na := s.new3F[n]
	T := big.NewInt(na.d.Total)
	fb := new(big.Int).Sub(u128Big(na.d.Rem), na.remPrev) // F_b: rem now - rem_{b-1}
	if fb.Sign() < 0 {
		s.t.Fatalf("account %d: rem fell between two Distributes", n)
	}
	for a, e := range na.entries {
		tr := s.tr(n, a)
		S := big.NewInt(e.Stake)
		if e.Stake > 0 {
			tr.paidWithStake++
			tr.frac.Add(tr.frac, ceilDivBig(new(big.Int).Mul(S, fb), T))
		}
		if na.totalPrev > 0 && na.remPrev.Sign() > 0 {
			// rem_{b-1} * |S_b/T_b - S_{b-1}/T_{b-1}|
			tp := big.NewInt(na.totalPrev)
			diff := new(big.Int).Sub(new(big.Int).Mul(S, tp), new(big.Int).Mul(big.NewInt(tr.prevS), T))
			diff.Abs(diff)
			tr.drift.Add(tr.drift, ceilDivBig(new(big.Int).Mul(na.remPrev, diff), new(big.Int).Mul(tp, T)))
		}
		tr.prevS = e.Stake
	}
}

// afterDistribute keeps rem_b and T_b.
func (s *paritySim) afterDistribute(n int, total int64) {
	na := s.new3F[n]
	na.remPrev = u128Big(na.d.Rem)
	na.totalPrev = total
}

// pay one amount into account n with operator op and perMille on both sides.
func (s *paritySim) pay(n int, amount int64, op [common.AddressLength]byte, perMille int64, producer bool) (leftOld, leftNew int64) {
	st := s.old[n]
	before := map[[common.AddressLength]byte]int64{}
	for a, v := range st.rewards {
		before[a] = v
	}
	sum := int64(0)
	for _, v := range st.stakes {
		sum += v
	}
	leftOld, err := refDistributeReward(st, amount, op, perMille, producer)
	if err != nil {
		s.t.Fatal(err)
	}
	if leftOld == 0 && sum > 0 {
		// today's operator credit: cut + remainder = what op got beyond its share
		share := int64(0)
		if v := st.stakes[op]; v > 0 {
			cut := amount * perMille / 1000
			share = new(big.Int).Div(new(big.Int).Mul(big.NewInt(amount-cut), big.NewInt(v)), big.NewInt(sum)).Int64()
		}
		s.tr(n, op).oldOp += st.rewards[op] - before[op] - share
	}
	na := s.new3F[n]
	if na.d.Total <= 0 {
		if producer {
			s.tr(n, op).newOp += pay3F(s.t, na, amount, op, perMille)
			return leftOld, 0
		}
		return leftOld, amount
	}
	total := na.d.Total
	s.noteDistribute(n)
	s.tr(n, op).newOp += pay3F(s.t, na, amount, op, perMille)
	s.afterDistribute(n, total)
	return leftOld, 0
}

// block runs one block: random staking operations, exits and withdrawals,
// then the attester payees (perMille 0, signer a staker of the account),
// then the producer.
func (s *paritySim) block() {
	r := s.r
	for k := r.Intn(s.cfg.opsMax); k > 0; k-- {
		n := r.Intn(len(s.old))
		a := s.stakers[r.Intn(len(s.stakers))]
		cur := s.old[n].stakes[a]
		min := int64(0) // the operator keeps stake
		if a == s.operators[n] {
			min = 1
		}
		switch op := r.Intn(5); {
		case op == 0 || cur == 0: // stake, or a third party staking into a's entry
			s.setStake(n, a, cur+s.cfg.stakeIn(r))
		case op == 1: // unstake part
			if cur > min {
				s.setStake(n, a, min+r.Int63n(cur-min))
			}
		case op == 2: // a new stake level (up or down)
			s.setStake(n, a, max(min, s.cfg.stakeIn(r)))
		case op == 3 && min == 0 && r.Intn(4) == 0: // an exit
			s.setStake(n, a, 0)
		default:
			s.withdraw(n, a)
		}
	}
	reward := s.cfg.reward(r)
	s.minted += reward
	producerN := r.Intn(len(s.old))
	producerAmountOld, producerAmountNew := reward, reward
	for k := r.Intn(3); k > 0 && producerAmountOld > 1; k-- {
		n := r.Intn(len(s.old))
		if n == producerN {
			continue
		}
		pay := 1 + r.Int63n(producerAmountOld/2+1)
		if pay > producerAmountOld {
			pay = producerAmountOld
		}
		producerAmountOld -= pay
		producerAmountNew -= pay
		// the signer: a staker of n holding stake (today's condition; 3F asks total > 0 only)
		signer := s.operators[n]
		for _, a := range s.stakers {
			if s.old[n].stakes[a] > 0 {
				signer = a
				break
			}
		}
		lo, ln := s.pay(n, pay, signer, 0, false)
		if lo != ln {
			s.t.Fatalf("payee of account %d: today leaves %d, 3F %d", n, lo, ln)
		}
		producerAmountOld += lo
		producerAmountNew += ln
	}
	perMille := s.cfg.perMille(r)
	lo, ln := s.pay(producerN, producerAmountNew, s.operators[producerN], perMille, true)
	if lo != 0 || ln != 0 || producerAmountOld != producerAmountNew {
		s.t.Fatalf("producer left %d / %d", lo, ln)
	}
	s.checkBlock()
}

// checkBlock: the exact equalities, the invariant and the value domain.
func (s *paritySim) checkBlock() {
	sumOld, sumNew := s.withOld, s.withNew
	for n := range s.old {
		accOld, accNew := int64(0), s.new3F[n].d.Unsettled
		for _, v := range s.old[n].rewards {
			accOld += v
		}
		var es []account.StakingEntry
		for _, e := range s.new3F[n].entries {
			accNew += e.Rewards
			es = append(es, *e)
			account.EncodeStakingEntry(*e)
		}
		account.EncodeDelegated(s.new3F[n].d)
		if accOld != accNew {
			s.t.Fatalf("account %d: today owes %d, 3F %d (rewards + unsettled)", n, accOld, accNew)
		}
		if !account.AccumulatorInvariantHolds(s.new3F[n].d, es) {
			s.t.Fatalf("account %d: accumulator invariant broken", n)
		}
		sumOld += accOld
		sumNew += accNew
	}
	if sumOld != s.minted || sumNew != s.minted {
		s.t.Fatalf("minted %d: today holds %d, 3F %d", s.minted, sumOld, sumNew)
	}
}

// checkStakers: the per-staker bound of design 5.2 (ruling R22).
func (s *paritySim) checkStakers() {
	unit := new(big.Int).Lsh(big.NewInt(1), 64)
	for n := range s.old {
		na := s.new3F[n]
		for a, tr := range s.track[n] {
			e := na.entry(a)
			oldS := s.old[n].rewards[a] + tr.withdrawnOld - tr.oldOp
			newS := e.Rewards + account.Accrued(na.d, *e) + tr.withdrawnNew - tr.newOp
			nS := tr.intervals
			if e.Stake > 0 {
				nS++ // the read closes the current interval
			}
			b := new(big.Int) // B_s = rem_N * S_N / T_N
			if na.totalPrev > 0 {
				b = ceilDivBig(new(big.Int).Mul(na.remPrev, big.NewInt(tr.prevS)), big.NewInt(na.totalPrev))
			}
			down := ceilDivBig(new(big.Int).Add(tr.drift, b), unit).Int64()
			up := ceilDivBig(new(big.Int).Add(tr.frac, tr.drift), unit).Int64()
			lo, hi := oldS-nS-down, oldS+tr.paidWithStake+up
			if newS < lo || newS > hi {
				s.t.Fatalf("account %d staker %x: today %d, 3F %d; allowed [%d, %d] (n_s %d, K_s %d, F %v, Drift %v, B %v)",
					n, a[:2], oldS, newS, lo, hi, nS, tr.paidWithStake, tr.frac, tr.drift, b)
			}
			if d := newS - oldS; d > s.worstUp {
				s.worstUp, s.worstUpAllow = d, hi-oldS
			}
			if d := oldS - newS; d > s.worstDown {
				s.worstDown, s.worstDownAllow = d, oldS-lo
			}
		}
	}
}

// settlementsPerStaker: the fewest and most settlements of one staker.
func (s *paritySim) settlementsPerStaker() (least, most int64) {
	least = math.MaxInt64
	for n := range s.track {
		for _, tr := range s.track[n] {
			least, most = min(least, tr.settles), max(most, tr.settles)
		}
	}
	return least, most
}

func runParity(t testing.TB, seed int64, cfg simConfig, blocks, checkEvery int) *paritySim {
	s := newParitySim(t, seed, cfg)
	for b := 0; b < blocks; b++ {
		s.block()
		if checkEvery > 0 && b%checkEvery == 0 {
			s.checkStakers()
		}
	}
	s.checkStakers()
	return s
}

func TestRewardParityWithPerBlockPayout(t *testing.T) {
	// the worked example (design 5.1): A = 3, B = 4, an operator without
	// stake, 7 blocks of 100 at perMille 200
	t.Run("worked example", func(t *testing.T) {
		A, B, O := [common.AddressLength]byte{0xa}, [common.AddressLength]byte{0xb}, [common.AddressLength]byte{0xc}
		st := &refState{stakes: map[[common.AddressLength]byte]int64{A: 3, B: 4, O: 0}, rewards: map[[common.AddressLength]byte]int64{}}
		na := newNewAccount3F()
		for a, v := range map[[common.AddressLength]byte]int64{A: 3, B: 4} {
			if err := account.EntryStakeChange(&na.d, na.entry(a), 1, v, v, nil); err != nil {
				t.Fatal(err)
			}
		}
		opNew := int64(0)
		for i := 0; i < 7; i++ {
			if left, err := refDistributeReward(st, 100, O, 200, true); err != nil || left != 0 {
				t.Fatal(left, err)
			}
			opNew += pay3F(t, na, 100, O, 200)
		}
		if st.rewards[A] != 238 || st.rewards[B] != 315 || st.rewards[O] != 147 {
			t.Fatalf("today: %d / %d / %d, want 238 / 315 / 147", st.rewards[A], st.rewards[B], st.rewards[O])
		}
		a, b := account.Accrued(na.d, *na.entry(A)), account.Accrued(na.d, *na.entry(B))
		if a != 240 || b != 320 || opNew != 140 || na.entry(O).Rewards != 140 {
			t.Fatalf("3F: %d / %d / %d, want 240 / 320 / 140", a, b, na.entry(O).Rewards)
		}
	})
	heavy := os.Getenv("QWID_HEAVY_TESTS") != ""
	for _, c := range []struct {
		name          string
		cfg           simConfig
		blocks, heavy int
	}{{"small", smallConfig, 2000, 100000}, {"realistic", realisticConfig, 10000, 100000}} {
		t.Run(c.name, func(t *testing.T) {
			blocks := c.blocks
			if heavy {
				blocks = c.heavy
			}
			for seed := int64(1); seed <= 4; seed++ {
				s := runParity(t, seed, c.cfg, blocks, 97)
				if testing.Verbose() {
					moved := int64(0)
					for n := range s.track {
						for _, tr := range s.track[n] {
							moved += tr.oldOp - tr.newOp
						}
					}
					least, most := s.settlementsPerStaker()
					t.Logf("%s seed %d: %d blocks, minted %d, operators' remainders moved to stakers %d; settlements per staker %d..%d; "+
						"worst staker deviation +%d (allowed +%d), -%d (allowed -%d)",
						c.name, seed, blocks, s.minted, moved, least, most, s.worstUp, s.worstUpAllow, s.worstDown, s.worstDownAllow)
				}
			}
		})
	}
}

// FuzzRewardParity: the parity generator under fuzzing, both magnitudes,
// the bound checked after every block.
func FuzzRewardParity(f *testing.F) {
	f.Add(int64(1), uint16(50), false)
	f.Add(int64(2), uint16(50), true)
	f.Fuzz(func(t *testing.T, seed int64, blocks uint16, realistic bool) {
		cfg := smallConfig
		if realistic {
			cfg = realisticConfig
		}
		runParity(t, seed, cfg, int(blocks%400), 1)
	})
}
