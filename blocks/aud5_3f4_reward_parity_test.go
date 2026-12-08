package blocks

// Stage 3F Task 4 (design 5.2, "Reward parity"): the accumulator against
// today's per-block payout. refDistributeReward is today's distributeReward
// (processBlock.go) copied verbatim but for its four state accessors, which
// read and write a plain map here. Over a seeded run of stakes, unstakes,
// third-party stakes, operator percentages 0..500, attester payouts with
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
//     withdrawn), satisfies
//         old_s - n_s  <=  new_s  <=  old_s + K_s + ceil(F_n / 2^64)
//     where n_s = the intervals of constant stake s had with stake > 0 that
//     a Settle or the final read closed (each floors once, design 5.1),
//     K_s = the paid blocks during which s had stake (today floors once per
//     block), F_n = the sum of the fractions (r mod 2^64) that settlements
//     of s's account put into rem (the share of rem the design moves to the
//     stakers). The bound holds when sum over paid blocks of S_s and of the
//     account total stay below 2^64 (the drift of rem across a change of
//     the total is then below one unit); the run asserts that precondition.
//   - minted == sum over accounts of (rewards + unsettled) + withdrawn, on
//     both sides, at every block (the supply equation's reward term).

import (
	"fmt"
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

// newAccount3F is the 3F state of one delegated account.
type newAccount3F struct {
	d       account.Delegated
	entries map[[common.AddressLength]byte]*account.StakingEntry
	fracSum *big.Int // F_n: fractions settlements put into rem
}

func (a *newAccount3F) entry(s [common.AddressLength]byte) *account.StakingEntry {
	e := a.entries[s]
	if e == nil {
		e = &account.StakingEntry{Staker: s}
		a.entries[s] = e
	}
	return e
}

// settleCounted runs Settle and adds the fraction it put into rem to F_n.
func (a *newAccount3F) settleCounted(t testing.TB, e *account.StakingEntry) {
	before := u128Big(a.d.Rem)
	if err := account.Settle(&a.d, e); err != nil {
		t.Fatal(err)
	}
	a.fracSum.Add(a.fracSum, new(big.Int).Sub(u128Big(a.d.Rem), before))
}

func u128Big(u account.U128) *big.Int {
	b := new(big.Int).SetUint64(u.Hi)
	b.Lsh(b, 64)
	return b.Or(b, new(big.Int).SetUint64(u.Lo))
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
	intervals     int64 // n_s
	paidWithStake int64 // K_s
	stakeBlockSum *big.Int
	stakedNow     bool
}

type paritySim struct {
	t         testing.TB
	r         *rand.Rand
	old       []*refState
	new3F     []*newAccount3F
	stakers   [][common.AddressLength]byte
	operators [][common.AddressLength]byte // operator of account i (always staked)
	track     []map[[common.AddressLength]byte]*stakerTrack
	totalSum  []*big.Int // sum over paid blocks of T_n
	minted    int64
	withOld   int64
	withNew   int64
	h         int64
}

func newParitySim(t testing.TB, seed int64, accounts, stakers int) *paritySim {
	s := &paritySim{t: t, r: rand.New(rand.NewSource(seed))}
	for i := 0; i < stakers; i++ {
		s.stakers = append(s.stakers, [common.AddressLength]byte{0x7e, byte(i)})
	}
	for n := 0; n < accounts; n++ {
		s.old = append(s.old, &refState{stakes: map[[common.AddressLength]byte]int64{}, rewards: map[[common.AddressLength]byte]int64{}})
		s.new3F = append(s.new3F, &newAccount3F{entries: map[[common.AddressLength]byte]*account.StakingEntry{}, fracSum: new(big.Int)})
		s.track = append(s.track, map[[common.AddressLength]byte]*stakerTrack{})
		s.totalSum = append(s.totalSum, new(big.Int))
		op := s.stakers[n%stakers]
		s.operators = append(s.operators, op)
		s.setStake(n, op, 1+s.r.Int63n(1<<30))
	}
	return s
}

func (s *paritySim) tr(n int, a [common.AddressLength]byte) *stakerTrack {
	x := s.track[n][a]
	if x == nil {
		x = &stakerTrack{stakeBlockSum: new(big.Int)}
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
	tr := s.tr(n, a)
	if e.Stake > 0 {
		tr.intervals++ // the Settle below closes an interval with stake
	}
	before := u128Big(na.d.Rem)
	dep := int64(0)
	if newStake > e.Stake {
		dep = newStake - e.Stake
	}
	if err := account.EntryStakeChange(&na.d, e, s.h, newStake, dep, nil); err != nil {
		s.t.Fatal(err)
	}
	na.fracSum.Add(na.fracSum, new(big.Int).Sub(u128Big(na.d.Rem), before))
	s.old[n].stakes[a] = newStake
	tr.stakedNow = newStake > 0
}

// withdraw takes x from a's rewards in account n on both sides.
func (s *paritySim) withdraw(n int, a [common.AddressLength]byte) {
	na, st := s.new3F[n], s.old[n]
	e := na.entry(a)
	avail := account.Withdrawable(na.d, *e)
	if st.rewards[a] < avail {
		avail = st.rewards[a]
	}
	if avail <= 0 {
		return
	}
	x := 1 + s.r.Int63n(avail)
	if e.Stake > 0 {
		s.tr(n, a).intervals++
	}
	before := u128Big(na.d.Rem)
	if err := account.WithdrawSettled(&na.d, e, x); err != nil {
		s.t.Fatal(err)
	}
	na.fracSum.Add(na.fracSum, new(big.Int).Sub(u128Big(na.d.Rem), before))
	st.rewards[a] -= x
	s.tr(n, a).withdrawnOld += x
	s.tr(n, a).withdrawnNew += x
	s.withOld += x
	s.withNew += x
}

// noteDistribute records K_s and the drift sums of a paid block of n.
func (s *paritySim) noteDistribute(n int) {
	s.totalSum[n].Add(s.totalSum[n], big.NewInt(s.new3F[n].d.Total))
	for a, e := range s.new3F[n].entries {
		if e.Stake > 0 {
			tr := s.tr(n, a)
			tr.paidWithStake++
			tr.stakeBlockSum.Add(tr.stakeBlockSum, big.NewInt(e.Stake))
		}
	}
}

// payOld/payNew one amount into account n with operator op and perMille.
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
	s.noteDistribute(n)
	s.tr(n, op).newOp += pay3F(s.t, na, amount, op, perMille)
	return leftOld, 0
}

// block runs one block: random staking operations and withdrawals, then
// the attester payees (perMille 0, signer a staker of the account), then
// the producer.
func (s *paritySim) block() {
	r := s.r
	for k := r.Intn(3); k > 0; k-- {
		n := r.Intn(len(s.old))
		a := s.stakers[r.Intn(len(s.stakers))]
		cur := s.old[n].stakes[a]
		switch op := r.Intn(4); {
		case op == 0 || cur == 0: // stake, or a third party staking into a's entry
			s.setStake(n, a, cur+1+r.Int63n(1<<uint(1+r.Intn(30))))
		case op == 1: // unstake (the operator keeps one unit)
			min := int64(0)
			if a == s.operators[n] {
				min = 1
			}
			if cur > min {
				s.setStake(n, a, min+r.Int63n(cur-min))
			}
		default:
			s.withdraw(n, a)
		}
	}
	reward := 1 + r.Int63n(5_000_000_000)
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
	perMille := r.Int63n(501)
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

// checkStakers: the per-staker bound and the operators' credits.
func (s *paritySim) checkStakers() {
	limit := new(big.Int).Lsh(big.NewInt(1), 64)
	for n := range s.old {
		if s.totalSum[n].Cmp(limit) >= 0 {
			s.t.Fatalf("precondition: sum of totals over paid blocks %v >= 2^64", s.totalSum[n])
		}
		fracUnits := new(big.Int).Rsh(new(big.Int).Add(s.new3F[n].fracSum, new(big.Int).Sub(limit, big.NewInt(1))), 64).Int64()
		for a, tr := range s.track[n] {
			if tr.stakeBlockSum.Cmp(limit) >= 0 {
				s.t.Fatalf("precondition: sum of stakes over paid blocks %v >= 2^64", tr.stakeBlockSum)
			}
			e := s.new3F[n].entry(a)
			oldS := s.old[n].rewards[a] + tr.withdrawnOld - tr.oldOp
			newS := e.Rewards + account.Accrued(s.new3F[n].d, *e) + tr.withdrawnNew - tr.newOp
			nS := tr.intervals
			if e.Stake > 0 {
				nS++ // the read closes the current interval
			}
			if newS < oldS-nS || newS > oldS+tr.paidWithStake+fracUnits {
				s.t.Fatalf("account %d staker %x: today %d, 3F %d; allowed [%d, %d] (n_s %d, K_s %d, F %d)",
					n, a[:2], oldS, newS, oldS-nS, oldS+tr.paidWithStake+fracUnits, nS, tr.paidWithStake, fracUnits)
			}
		}
	}
}

func TestRewardParityWithPerBlockPayout(t *testing.T) {
	// the worked example (design 5.1): A = 3, B = 4, an operator without
	// stake, 7 blocks of 100 at perMille 200
	t.Run("worked example", func(t *testing.T) {
		A, B, O := [common.AddressLength]byte{0xa}, [common.AddressLength]byte{0xb}, [common.AddressLength]byte{0xc}
		st := &refState{stakes: map[[common.AddressLength]byte]int64{A: 3, B: 4, O: 0}, rewards: map[[common.AddressLength]byte]int64{}}
		na := &newAccount3F{entries: map[[common.AddressLength]byte]*account.StakingEntry{}, fracSum: new(big.Int)}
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
	blocks := 2000
	if os.Getenv("QWID_HEAVY_TESTS") != "" {
		blocks = 100000
	}
	for seed := int64(1); seed <= 4; seed++ {
		s := newParitySim(t, seed, 3, 8)
		for b := 0; b < blocks; b++ {
			s.block()
			if b%97 == 0 {
				s.checkStakers()
			}
		}
		s.checkStakers()
		if testing.Verbose() {
			moved := int64(0)
			for n := range s.track {
				for _, tr := range s.track[n] {
					moved += tr.oldOp - tr.newOp
				}
			}
			t.Logf("seed %d: %d blocks, minted %d, operators' remainders moved to stakers %d", seed, blocks, s.minted, moved)
		}
	}
}
