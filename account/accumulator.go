package account

// The reward accumulator of a delegated account (stage 3F, design 5.1, O1,
// D7, D9): pure functions over the Task 3 records, no storage. Consensus
// arithmetic, exact integers at scale 2^RewardAccumulatorScaleBits = 2^64:
//
//	Distribute(n, D): num = D*2^64 + rem; acc += num / total;
//	                  rem = num mod total; unsettled += D
//	Settle(e):        r = S_e*(acc - accPaid_e); rewards_e += r >> 64;
//	                  unsettled -= r >> 64; rem += r mod 2^64; accPaid_e = acc
//	Accrued(e):       (S_e*(acc - accPaid_e)) >> 64
//
// Invariant: unsettled*2^64 == sum over entries of S_e*(acc - accPaid_e) + rem.
//
// Bounds (no reachable state leaves them; design 5.1). Units: acc in
// 2^-64 base units per base unit of stake, rem and S*(acc - accPaid) in
// 2^-64 base units, every other amount in base units.
//   - Every amount that reaches Distribute or Credit is minted coin, so the
//     sum of all D over the life of the chain is below MaxTotalSupply < 2^58,
//     and unsettled <= that sum < 2^58.
//   - rem: right after a Distribute rem = num mod total < total < 2^58. A
//     Settle adds r mod 2^64 < 2^64, and only when S_e > 0 and accPaid_e <
//     acc, after which accPaid_e = acc: between two Distributes each entry
//     that held stake at the last one adds at most once (an entry that joins
//     later starts at accPaid = acc). So rem < total_b + stakers_b * 2^64
//     <= 2^58 + 2^32 * 2^64 < 2^97 (total_b, stakers_b of the last
//     Distribute; in value below stakers_b + 1 base units).
//   - num = D*2^64 + rem < 2^58 * 2^64 + 2^97 < 2^123.
//   - acc: each Distribute adds floor(num / total) <= D*2^64 + rem / total,
//     and rem / total < 1 + stakers_b * 2^64 / total_b <= 1 + 2^64 (each
//     staker holds at least one base unit: stakers_b <= total_b). Over B
//     Distributes acc < 2^58 * 2^64 + B * (2^64 + 1) < 2^123 for B < 2^57
//     (one a block: ~4.6e10 years at 10 s).
//   - S*(acc - accPaid) < 2^58 * 2^123 = 2^181 (a 192-bit intermediate,
//     u192); its whole part is at most unsettled < 2^58 (the invariant).
// u128 holds acc and rem. Every step range-checks its result anyway and
// returns an error instead of wrapping (a block error that no reachable
// state produces); a function that returns an error changes nothing.

import (
	"errors"
	"fmt"
	"math"
	mathbig "math/big"
	"math/bits"

	"github.com/qwid-org/qwid-node/common"
)

// The limbs of U128 and u192 put the binary point at 64 bits: a different
// common.RewardAccumulatorScaleBits does not compile.
var _ = [1]struct{}{}[common.RewardAccumulatorScaleBits-64]

// ErrAccumulatorRange: an accumulator step whose result leaves its type or
// breaks the invariant - unreachable from a valid chain (see the bounds).
var ErrAccumulatorRange = errors.New("reward accumulator out of range")

func accumulatorRange(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrAccumulatorRange}, a...)...)
}

// Distribute adds amount to the rewards of every unit of d's stake (design
// 5.1). It requires d.Total > 0; an amount of 0 changes nothing (the write
// rule, 2.4).
func (d *Delegated) Distribute(amount int64) error {
	if amount < 0 {
		return accumulatorRange("distribute %d", amount)
	}
	if amount == 0 {
		return nil
	}
	if d.Total <= 0 {
		return accumulatorRange("distribute %d into a delegated account without stake", amount)
	}
	// num = amount*2^64 + rem, on 192 bits
	mid, c := bits.Add64(d.Rem.Hi, uint64(amount), 0)
	num := u192{d.Rem.Lo, mid, c}
	q, r := num.divmod64(uint64(d.Total))
	q128, ok := q.u128()
	if !ok {
		return accumulatorRange("distribute %d: the increment of acc exceeds 128 bits", amount)
	}
	acc, ok := d.Acc.Add(q128)
	if !ok {
		return accumulatorRange("distribute %d: acc exceeds 128 bits", amount)
	}
	unsettled, ok := common.AddInt64Checked(d.Unsettled, amount)
	if !ok {
		return accumulatorRange("distribute %d: unsettled exceeds int64", amount)
	}
	d.Acc, d.Rem, d.Unsettled = acc, U128{Lo: r}, unsettled
	return nil
}

// settlement is S_e*(acc - accPaid_e) split into its whole base units (r >>
// 64, which must fit int64) and its fraction (r mod 2^64).
func settlement(d Delegated, e StakingEntry) (whole int64, frac uint64, err error) {
	if e.Stake < 0 {
		return 0, 0, accumulatorRange("stake %d", e.Stake)
	}
	diff, ok := d.Acc.Sub(e.AccPaid)
	if !ok {
		return 0, 0, accumulatorRange("accPaid above acc")
	}
	r := mul64x128(uint64(e.Stake), diff)
	if r[2] != 0 || r[1] > math.MaxInt64 {
		return 0, 0, accumulatorRange("a settlement of stake %d exceeds int64", e.Stake)
	}
	return int64(r[1]), r[0], nil
}

// Settle moves e's accrued rewards into e.Rewards and its fraction into
// d.Rem, and sets e.AccPaid to d.Acc (design 5.1). Every setter of an
// entry's stake runs it first (EntryStakeChange does), and so does a
// withdrawal. An entry without stake keeps AccPaid 0 (the value domain: an
// entry with stake 0 has accPaid 0) - its settlement is 0, and the stake
// setter that gives it stake sets AccPaid then (EntryStakeChange).
func Settle(d *Delegated, e *StakingEntry) error {
	whole, frac, err := settlement(*d, *e)
	if err != nil {
		return err
	}
	rewards, ok := common.AddInt64Checked(e.Rewards, whole)
	if !ok {
		return accumulatorRange("rewards exceed int64")
	}
	if whole > d.Unsettled {
		return accumulatorRange("a settlement of %d above the unsettled %d", whole, d.Unsettled)
	}
	rem, ok := d.Rem.Add(U128{Lo: frac})
	if !ok {
		return accumulatorRange("rem exceeds 128 bits")
	}
	e.Rewards = rewards
	d.Unsettled -= whole
	d.Rem = rem
	if e.Stake > 0 {
		e.AccPaid = d.Acc
	} else {
		e.AccPaid = U128{}
	}
	return nil
}

// Accrued is what e has earned since its last settlement, rounded down: a
// read, nothing changes. It saturates at math.MaxInt64 on a state no chain
// reaches (it is at most d.Unsettled by the invariant), and is 0 for an
// entry without stake or with AccPaid above Acc.
func Accrued(d Delegated, e StakingEntry) int64 {
	if e.Stake <= 0 {
		return 0
	}
	diff, ok := d.Acc.Sub(e.AccPaid)
	if !ok {
		return 0
	}
	r := mul64x128(uint64(e.Stake), diff)
	if r[2] != 0 || r[1] > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(r[1])
}

// Withdrawable is e's settled rewards plus its accrued part (design 5.3),
// saturating at math.MaxInt64.
func EntryWithdrawable(d Delegated, e StakingEntry) int64 {
	w, ok := common.AddInt64Checked(e.Rewards, Accrued(d, e))
	if !ok {
		return math.MaxInt64
	}
	return w
}

// Credit adds x to e's settled rewards (design 5.2: the operator's cut, or a
// whole amount paid into an account without stake). 0 changes nothing.
func Credit(e *StakingEntry, x int64) error {
	if x < 0 {
		return accumulatorRange("credit %d", x)
	}
	r, ok := common.AddInt64Checked(e.Rewards, x)
	if !ok {
		return accumulatorRange("rewards exceed int64")
	}
	e.Rewards = r
	return nil
}

// WithdrawSettled is the state change of a reward withdrawal of x (> 0) base
// units (design 5.3): Settle, then x <= rewards, rewards -= x. The caller
// credits x to the staker's balance. Refused (nothing changed) when x is not
// positive or above what e can withdraw.
func WithdrawSettled(d *Delegated, e *StakingEntry, x int64) error {
	if x <= 0 {
		return fmt.Errorf("withdraw amount has to be larger than 0")
	}
	nd, ne := *d, *e
	if err := Settle(&nd, &ne); err != nil {
		return err
	}
	if x > ne.Rewards {
		return fmt.Errorf("insufficient rewards balance to withdraw")
	}
	ne.Rewards -= x
	*d, *e = nd, ne
	return nil
}

// RewardCut splits amount into the operator's cut, amount * perMille / 1000
// rounded down, and the rest (design 5.2). perMille lies in 0..1000 (a
// producer's REWARD_PERCENTAGE is 0..500, attester payouts use 0). The
// product is taken on 128 bits: today's int64 product amount * perMille
// wraps above 2^63 / perMille (about 1.8e16 base units at 500), an amount no
// block mints; below that both agree.
func RewardCut(amount, perMille int64) (cut, rest int64, err error) {
	if amount < 0 {
		return 0, 0, accumulatorRange("reward %d", amount)
	}
	if perMille < 0 || perMille > 1000 {
		return 0, 0, fmt.Errorf("operator share %d per mille outside 0..1000", perMille)
	}
	hi, lo := bits.Mul64(uint64(amount), uint64(perMille))
	// amount*perMille < 2^63 * 2^10 = 2^73, so hi < 2^9 < 1000, as Div64 requires
	q, _ := bits.Div64(hi, lo, 1000)
	return int64(q), amount - int64(q), nil
}

// AccumulatorInvariantHolds reports whether unsettled*2^64 == the sum over
// entries of S_e*(acc - accPaid_e) + rem, with unsettled >= 0 and no accPaid
// above acc (design 5.1; an offline check, math/big).
func AccumulatorInvariantHolds(d Delegated, entries []StakingEntry) bool {
	if d.Unsettled < 0 {
		return false
	}
	toBig := func(u U128) *mathbig.Int {
		b := new(mathbig.Int).SetUint64(u.Hi)
		b.Lsh(b, 64)
		return b.Or(b, new(mathbig.Int).SetUint64(u.Lo))
	}
	acc := toBig(d.Acc)
	sum := toBig(d.Rem)
	for _, e := range entries {
		diff := new(mathbig.Int).Sub(acc, toBig(e.AccPaid))
		if diff.Sign() < 0 || e.Stake < 0 {
			return false
		}
		sum.Add(sum, diff.Mul(diff, mathbig.NewInt(e.Stake)))
	}
	return new(mathbig.Int).Lsh(mathbig.NewInt(d.Unsettled), 64).Cmp(sum) == 0
}
