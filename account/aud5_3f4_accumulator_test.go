package account

// Stage 3F Task 4 (design 5.1): the reward accumulator - Distribute, Settle,
// Accrued - in exact integers at scale 2^64, checked against math/big.

import (
	"math"
	mb "math/big"
	"math/rand"
	"reflect"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func u128BigOf(u U128) *mb.Int {
	b := new(mb.Int).SetUint64(u.Hi)
	b.Lsh(b, 64)
	return b.Or(b, new(mb.Int).SetUint64(u.Lo))
}

var two64 = new(mb.Int).Lsh(mb.NewInt(1), 64)

func TestAccumulatorWorkedExample(t *testing.T) {
	d := &Delegated{}
	a := &StakingEntry{Staker: [common.AddressLength]byte{0xa}}
	b := &StakingEntry{Staker: [common.AddressLength]byte{0xb}}
	o := &StakingEntry{Staker: [common.AddressLength]byte{0xc}} // the operator, without stake
	if err := EntryStakeChange(d, a, 1, 3, 3, nil); err != nil {
		t.Fatal(err)
	}
	if err := EntryStakeChange(d, b, 1, 4, 4, nil); err != nil {
		t.Fatal(err)
	}
	wantRem := []uint64{6, 5, 4, 3, 2, 1, 0}
	for i := 0; i < 7; i++ {
		cut, rest, err := RewardCut(100, 200)
		if err != nil || cut != 20 || rest != 80 {
			t.Fatalf("RewardCut(100, 200) = %d, %d, %v", cut, rest, err)
		}
		if err := d.Distribute(rest); err != nil {
			t.Fatal(err)
		}
		if err := Credit(o, cut); err != nil {
			t.Fatal(err)
		}
		if d.Rem != (U128{Lo: wantRem[i]}) {
			t.Fatalf("block %d: rem %v, want %d", i+1, d.Rem, wantRem[i])
		}
		if !AccumulatorInvariantHolds(*d, []StakingEntry{*a, *b, *o}) {
			t.Fatalf("block %d: invariant broken", i+1)
		}
	}
	if d.Acc != (U128{Hi: 80}) {
		t.Fatalf("acc %v, want 80 * 2^64", d.Acc)
	}
	if Accrued(*d, *a) != 240 || Accrued(*d, *b) != 320 || o.Rewards != 140 {
		t.Fatalf("A %d, B %d, operator %d; want 240, 320, 140", Accrued(*d, *a), Accrued(*d, *b), o.Rewards)
	}
	if got := Accrued(*d, *a) + Accrued(*d, *b) + o.Rewards; got != 700 || d.Unsettled != 560 {
		t.Fatalf("total %d (unsettled %d), want 700 (560)", got, d.Unsettled)
	}
	if err := Settle(d, a); err != nil {
		t.Fatal(err)
	}
	if a.Rewards != 240 || Accrued(*d, *a) != 0 || d.Unsettled != 320 || d.Rem != (U128{}) {
		t.Fatalf("after Settle: %+v %+v", a, d)
	}
	if err := WithdrawSettled(d, a, 240); err != nil || a.Rewards != 0 {
		t.Fatalf("withdraw: %v %+v", err, a)
	}
	if err := WithdrawSettled(d, a, 1); err == nil {
		t.Fatal("a withdrawal above the rewards was accepted")
	}
}

// accSim drives one delegated record and its entries.
type accSim struct {
	d       Delegated
	entries []StakingEntry
	h       int64
}

func (s *accSim) step(t testing.TB, r *rand.Rand) {
	s.h++
	switch op := r.Intn(5); op {
	case 0, 1: // a reward
		if s.d.Total > 0 {
			if err := s.d.Distribute(r.Int63n(1 << uint(1+r.Intn(40)))); err != nil {
				t.Fatal(err)
			}
		}
	case 2: // a stake change with Settle first (EntryStakeChange settles)
		i := r.Intn(len(s.entries))
		e := &s.entries[i]
		newStake := e.Stake
		dep := int64(0)
		if r.Intn(2) == 0 || e.Stake == 0 {
			dep = 1 + r.Int63n(1<<uint(1+r.Intn(40)))
			newStake += dep
		} else {
			newStake -= r.Int63n(e.Stake + 1)
		}
		if err := EntryStakeChange(&s.d, e, s.h, newStake, dep, nil); err != nil {
			t.Fatal(err)
		}
	case 3: // a withdrawal
		i := r.Intn(len(s.entries))
		e := &s.entries[i]
		w := EntryWithdrawable(s.d, *e)
		if w > 0 {
			if err := WithdrawSettled(&s.d, e, 1+r.Int63n(w)); err != nil {
				t.Fatal(err)
			}
		}
	case 4: // a credit to an entry (the operator's cut)
		if err := Credit(&s.entries[r.Intn(len(s.entries))], r.Int63n(1000)); err != nil {
			t.Fatal(err)
		}
	}
	if !AccumulatorInvariantHolds(s.d, s.entries) {
		t.Fatalf("invariant broken at step %d: %+v", s.h, s.d)
	}
	sum := int64(0)
	for _, e := range s.entries {
		sum += Accrued(s.d, e)
		EncodeStakingEntry(e)
	}
	EncodeDelegated(s.d)
	if s.d.Unsettled < sum {
		t.Fatalf("unsettled %d below the accrued sum %d", s.d.Unsettled, sum)
	}
}

func newAccSim(n int) *accSim {
	s := &accSim{entries: make([]StakingEntry, n)}
	for i := range s.entries {
		s.entries[i].Staker = [common.AddressLength]byte{byte(i + 1)}
	}
	return s
}

func TestAccumulatorInvariant(t *testing.T) {
	r := rand.New(rand.NewSource(34))
	s := newAccSim(5)
	for i := 0; i < 10000; i++ {
		s.step(t, r)
	}
}

func FuzzAccumulator(f *testing.F) {
	f.Add(int64(1), uint16(200))
	f.Add(int64(7), uint16(2000))
	f.Fuzz(func(t *testing.T, seed int64, steps uint16) {
		r := rand.New(rand.NewSource(seed))
		s := newAccSim(1 + int(seed&3))
		for i := 0; i < int(steps); i++ {
			s.step(t, r)
		}
	})
}

func TestSettleBeforeStakeChange(t *testing.T) {
	mk := func() (*Delegated, []StakingEntry) {
		d := &Delegated{}
		es := []StakingEntry{{Staker: [common.AddressLength]byte{1}}, {Staker: [common.AddressLength]byte{2}}}
		_ = EntryStakeChange(d, &es[0], 1, 3, 3, nil)
		_ = EntryStakeChange(d, &es[1], 1, 4, 4, nil)
		_ = d.Distribute(100)
		return d, es
	}
	// without Settle: S changes, accPaid stays - the invariant breaks
	d, es := mk()
	es[0].Stake += 5
	d.Total += 5
	if AccumulatorInvariantHolds(*d, es) {
		t.Fatal("a stake change without Settle kept the invariant")
	}
	// with Settle first
	d, es = mk()
	if err := Settle(d, &es[0]); err != nil {
		t.Fatal(err)
	}
	es[0].Stake += 5
	d.Total += 5
	if !AccumulatorInvariantHolds(*d, es) {
		t.Fatal("a stake change after Settle broke the invariant")
	}
}

func TestAccumulatorBounds(t *testing.T) {
	M := common.MaxTotalSupply
	// the largest supply in one Distribute at total 1, then the staker settles
	d := &Delegated{}
	e := &StakingEntry{Staker: [common.AddressLength]byte{1}}
	if err := EntryStakeChange(d, e, 1, 1, 1, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.Distribute(M); err != nil {
		t.Fatal(err)
	}
	want := new(mb.Int).Mul(mb.NewInt(M), two64)
	if u128BigOf(d.Acc).Cmp(want) != 0 || !d.Rem.IsZero() {
		t.Fatalf("acc %v rem %v", d.Acc, d.Rem)
	}
	if err := Settle(d, e); err != nil || e.Rewards != M || d.Unsettled != 0 {
		t.Fatalf("settle: %v rewards %d unsettled %d", err, e.Rewards, d.Unsettled)
	}
	// a 2^58 stake settling after the largest supply
	d, e = &Delegated{}, &StakingEntry{Staker: [common.AddressLength]byte{2}}
	S := int64(1) << 58
	if err := EntryStakeChange(d, e, 1, S, S, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.Distribute(M); err != nil {
		t.Fatal(err)
	}
	q, rm := new(mb.Int).QuoRem(new(mb.Int).Mul(mb.NewInt(M), two64), mb.NewInt(S), new(mb.Int))
	if u128BigOf(d.Acc).Cmp(q) != 0 || u128BigOf(d.Rem).Cmp(rm) != 0 {
		t.Fatalf("acc %v rem %v, want %v %v", d.Acc, d.Rem, q, rm)
	}
	r := new(mb.Int).Mul(mb.NewInt(S), q)
	if err := Settle(d, e); err != nil {
		t.Fatal(err)
	}
	if e.Rewards != new(mb.Int).Rsh(r, 64).Int64() || e.Rewards != M {
		t.Fatalf("rewards %d, want %v", e.Rewards, new(mb.Int).Rsh(r, 64))
	}
	// a settlement whose fraction is 2^64 - 1: total 3, Distribute(1)
	d, e = &Delegated{}, &StakingEntry{Staker: [common.AddressLength]byte{3}}
	if err := EntryStakeChange(d, e, 1, 3, 3, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.Distribute(1); err != nil {
		t.Fatal(err)
	}
	if d.Rem != (U128{Lo: 1}) || d.Acc != (U128{Lo: 6148914691236517205}) {
		t.Fatalf("acc %v rem %v", d.Acc, d.Rem)
	}
	if err := Settle(d, e); err != nil {
		t.Fatal(err)
	}
	if e.Rewards != 0 || d.Rem != (U128{Hi: 1, Lo: 0}) || d.Unsettled != 1 {
		t.Fatalf("after a fraction of 2^64-1: rewards %d rem %v unsettled %d", e.Rewards, d.Rem, d.Unsettled)
	}
	if !AccumulatorInvariantHolds(*d, []StakingEntry{*e}) {
		t.Fatal("invariant")
	}
	// the carried unit waits in rem: Distribute(1) makes num = 2 * 2^64, not
	// a multiple of 3, so the staker settles 1 and 2^64 stays carried
	if err := d.Distribute(1); err != nil {
		t.Fatal(err)
	}
	if err := Settle(d, e); err != nil || e.Rewards != 1 || d.Unsettled != 1 || d.Rem != (U128{Hi: 1}) {
		t.Fatalf("carried fraction: rewards %d unsettled %d rem %v (%v)", e.Rewards, d.Unsettled, d.Rem, err)
	}
	// Distribute(2): num = 3 * 2^64, exact - the carried unit is paid
	if err := d.Distribute(2); err != nil {
		t.Fatal(err)
	}
	if err := Settle(d, e); err != nil || e.Rewards != 4 || d.Unsettled != 0 || !d.Rem.IsZero() {
		t.Fatalf("carried fraction paid: rewards %d unsettled %d rem %v (%v)", e.Rewards, d.Unsettled, d.Rem, err)
	}

	// Out of range is a refusal, never a wrap and never a panic; d and e stay.
	d = &Delegated{Total: 1, Stakers: 1, Acc: U128{Hi: math.MaxUint64, Lo: math.MaxUint64 - 5}}
	before := *d
	if err := d.Distribute(1); err == nil || !reflect.DeepEqual(*d, before) {
		t.Fatalf("an acc overflow was accepted: %v %+v", err, d)
	}
	d = &Delegated{Total: 1, Stakers: 1, Acc: U128{Hi: 1 << 60}, Unsettled: math.MaxInt64}
	e = &StakingEntry{Staker: [common.AddressLength]byte{4}, Stake: math.MaxInt64}
	bd, be := *d, *e
	if err := Settle(d, e); err == nil || d.Acc != bd.Acc || d.Unsettled != bd.Unsettled || e.Rewards != be.Rewards || e.AccPaid != be.AccPaid {
		t.Fatalf("a product beyond int64 was accepted: %v", err)
	}
	d = &Delegated{Total: 1, Stakers: 1, Acc: U128{Lo: 5}}
	e = &StakingEntry{Staker: [common.AddressLength]byte{5}, Stake: 1, AccPaid: U128{Lo: 6}}
	if err := Settle(d, e); err == nil {
		t.Fatal("accPaid above acc was accepted")
	}
	if err := (&Delegated{}).Distribute(1); err == nil {
		t.Fatal("Distribute at total 0 was accepted")
	}
	if err := (&Delegated{Total: 1}).Distribute(-1); err == nil {
		t.Fatal("a negative Distribute was accepted")
	}
	z := &Delegated{}
	if err := z.Distribute(0); err != nil || !delegatedIsDefault(*z) {
		t.Fatalf("Distribute(0) changed the record: %v %+v", err, z)
	}
	if _, _, err := RewardCut(M, 1001); err == nil {
		t.Fatal("a per-mille above 1000 was accepted")
	}
	if cut, rest, err := RewardCut(M, 500); err != nil || cut != M/2 || rest != M-M/2 {
		t.Fatalf("RewardCut(MaxTotalSupply, 500) = %d %d %v", cut, rest, err)
	}
	if cut, rest, err := RewardCut(math.MaxInt64, 999); err != nil ||
		mb.NewInt(cut).Cmp(new(mb.Int).Quo(new(mb.Int).Mul(mb.NewInt(math.MaxInt64), mb.NewInt(999)), mb.NewInt(1000))) != 0 ||
		cut+rest != math.MaxInt64 {
		t.Fatalf("RewardCut(MaxInt64, 999) = %d %d %v", cut, rest, err)
	}
}

// TestAccumulatorAgainstBig: every Distribute and Settle equals the design's
// formulas computed in math/mb.
func TestAccumulatorAgainstBig(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	for i := 0; i < 20000; i++ {
		total := 1 + r.Int63n(1<<uint(r.Intn(62)+1))
		d := Delegated{Total: total, Stakers: 1, Acc: U128{Hi: uint64(r.Int63n(1 << 40)), Lo: r.Uint64()},
			Rem: U128{Lo: uint64(r.Int63n(total))}, Unsettled: r.Int63n(1 << 60)}
		D := r.Int63n(1 << uint(r.Intn(58)+1))
		num := new(mb.Int).Add(new(mb.Int).Mul(mb.NewInt(D), two64), u128BigOf(d.Rem))
		q, rm := new(mb.Int).QuoRem(num, mb.NewInt(total), new(mb.Int))
		acc := new(mb.Int).Add(u128BigOf(d.Acc), q)
		if err := d.Distribute(D); err != nil {
			t.Fatal(err)
		}
		if u128BigOf(d.Acc).Cmp(acc) != 0 || u128BigOf(d.Rem).Cmp(rm) != 0 {
			t.Fatalf("Distribute(%d) at total %d", D, total)
		}
		S := r.Int63n(total + 1)
		paid := new(mb.Int).Sub(acc, new(mb.Int).Rand(r, new(mb.Int).Add(new(mb.Int).Div(acc, mb.NewInt(1+r.Int63n(1<<20))), mb.NewInt(1))))
		e := StakingEntry{Stake: S, AccPaid: U128{Hi: new(mb.Int).Rsh(paid, 64).Uint64(), Lo: paid.Uint64()}}
		prod := new(mb.Int).Mul(mb.NewInt(S), new(mb.Int).Sub(acc, paid))
		whole := new(mb.Int).Rsh(prod, 64)
		if want := whole; Accrued(d, e) != want.Int64() && want.IsInt64() {
			t.Fatalf("Accrued %d, want %v", Accrued(d, e), want)
		}
		unsettledBefore, remBefore := d.Unsettled, u128BigOf(d.Rem)
		err := Settle(&d, &e)
		if !whole.IsInt64() || whole.Int64() > unsettledBefore {
			if err == nil {
				t.Fatal("an out-of-range settlement was accepted")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		frac := new(mb.Int).Mod(prod, two64)
		if e.Rewards != whole.Int64() || d.Unsettled != unsettledBefore-whole.Int64() ||
			u128BigOf(d.Rem).Cmp(new(mb.Int).Add(remBefore, frac)) != 0 {
			t.Fatalf("Settle differs from the formula")
		}
		if (S > 0 && e.AccPaid != d.Acc) || (S == 0 && !e.AccPaid.IsZero()) {
			t.Fatalf("accPaid %v after Settle of stake %d", e.AccPaid, S)
		}
	}
}
