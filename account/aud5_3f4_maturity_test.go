package account

// Stage 3F Task 4 (design 4.2): the unmaturing schedule. Today's
// maturedStakeOf over the staking maps is the oracle: every history of
// stakes, unstakes, third-party locks and lock voids run on today's maps is
// mirrored into the Task 3 records with the rule library, and MaturedAt of
// the mirror must equal maturedStakeOf at every height a reader may ask.

import (
	"bytes"
	"math"
	"math/rand"
	"reflect"
	"sort"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// mustEncodeEntry / mustEncodeDelegated: the property that every result of
// the rule library is inside the records' value domain (the encoders panic
// with EncodeBug otherwise).
func mustEncodeEntry(t *testing.T, e StakingEntry) []byte {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("entry %+v outside the value domain: %v", e, r)
		}
	}()
	return EncodeStakingEntry(e)
}

func mustEncodeDelegated(t *testing.T, d Delegated) []byte {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("delegated %+v outside the value domain: %v", d, r)
		}
	}()
	return EncodeDelegated(d)
}

// maturityMirror holds the Task 3 records of the delegated accounts a
// history touches.
type maturityMirror struct {
	del     map[int]*Delegated
	entries map[int]map[[common.AddressLength]byte]*StakingEntry
}

func newMaturityMirror() *maturityMirror {
	return &maturityMirror{del: map[int]*Delegated{}, entries: map[int]map[[common.AddressLength]byte]*StakingEntry{}}
}

func (m *maturityMirror) entry(n int, a [common.AddressLength]byte) (*Delegated, *StakingEntry) {
	if m.del[n] == nil {
		m.del[n] = &Delegated{}
		m.entries[n] = map[[common.AddressLength]byte]*StakingEntry{}
	}
	e := m.entries[n][a]
	if e == nil {
		e = &StakingEntry{Staker: a}
		m.entries[n][a] = e
	}
	return m.del[n], e
}

// follow mirrors one stake-changing operation of today's maps on entry (n,
// a) at h: the stake today's entry holds after it, deposit the amount it
// added (0 for an unstake or a void), returned the (lock height, amount)
// items a void took back. Locks, pacing and the operational fields are
// copied from today's entry.
func (m *maturityMirror) follow(t *testing.T, n int, a [common.AddressLength]byte, h, deposit int64, returned []HeightAmount) {
	t.Helper()
	d, e := m.entry(n, a)
	today := liveStaking.group(n).AllStakingAccounts[a]
	// the caller sets the entry's locks as the operation leaves them (a
	// void's returned lock gone, a new lock added) before the stake change:
	// EntryStakeChange refuses a stake of 0 under an unreleased lock
	e.Locks = nil
	for i := range today.LockedAmount {
		e.Locks = append(e.Locks, Lock{Amount: today.LockedAmount[i], Release: today.ReleasePerBlock[i],
			InitBlock: today.LockedInitBlock[i], Sender: today.LockSenderOf(i), Slots: today.LockSlotsOf(i)})
	}
	if err := EntryStakeChange(d, e, h, today.StakedBalance, deposit, returned); err != nil {
		t.Fatalf("EntryStakeChange(%d, %x, h=%d, stake %d, deposit %d): %v", n, a[:2], h, today.StakedBalance, deposit, err)
	}
	if e.Stake != today.StakedBalance {
		t.Fatalf("mirror stake %d, today %d", e.Stake, today.StakedBalance)
	}
	e.LastStakeHeight = today.LastStakeHeight
	if e.Stake > 0 {
		e.Operational, e.OperationalSince = today.OperationalAccount, today.OperationalSince
	} else if e.Operational || e.OperationalSince != 0 || len(e.Locks) != 0 || len(e.Deposits) != 0 {
		t.Fatalf("an entry at stake 0 kept operational fields, locks or deposits: %+v", e)
	}
	mustEncodeEntry(t, *e)
	mustEncodeDelegated(t, *d)
}

// check: for every id of the mirror and every p in [h, h+W], MaturedAt of
// the delegated record equals today's maturedStakeOf; total and stakers are
// today's sums; the record and its entries encode.
func (m *maturityMirror) check(t *testing.T, h int64, where string) {
	t.Helper()
	W := common.MinNumberOfBlocksInStake
	for n, d := range m.del {
		total, stakers := int64(0), uint32(0)
		entries := liveStaking.group(n).AllStakingAccounts
		for _, sa := range entries {
			total += sa.StakedBalance
			if sa.StakedBalance > 0 {
				stakers++
			}
		}
		if d.Total != total || d.Stakers != stakers {
			t.Fatalf("%s: id %d total/stakers %d/%d, today %d/%d", where, n, d.Total, d.Stakers, total, stakers)
		}
		if len(d.Schedule) > maxMaturityItems {
			t.Fatalf("%s: id %d schedule of %d items", where, n, len(d.Schedule))
		}
		for p := h; p <= h+W; p++ {
			got, want := MaturedAt(d.Total, d.Schedule, p), naiveLiveMaturity(entries, p, W)
			if got != want {
				t.Fatalf("%s: id %d MaturedAt(p=%d) = %d, today's maturedStakeOf %d (schedule %v)", where, n, p, got, want, d.Schedule)
			}
		}
		for _, e := range m.entries[n] {
			if len(e.Deposits) > maxMaturityItems {
				t.Fatalf("%s: entry of %d deposits", where, len(e.Deposits))
			}
			mustEncodeEntry(t, *e)
		}
		mustEncodeDelegated(t, *d)
	}
}

// voidReturns is what today's VoidLocks takes back from each entry at h for
// brokenSlots: per (id, staker) the (lock height, remainder) items, computed
// from the entries before the void exactly as VoidLocks does.
func voidReturns(brokenSlots byte, h int64) map[int]map[[common.AddressLength]byte][]HeightAmount {
	out := map[int]map[[common.AddressLength]byte][]HeightAmount{}
	for n := 1; n < len(liveStaking.delegated); n++ {
		for a, sa := range liveStaking.group(n).AllStakingAccounts {
			moved := int64(0)
			var ret []HeightAmount
			touched := false
			for i := range sa.LockedAmount {
				if sa.LockSlotsOf(i)&brokenSlots == 0 || !lockYoungAt(sa.LockedInitBlock[i], h) {
					continue
				}
				touched = true
				if sa.LockSenderOf(i) == sa.Address {
					continue
				}
				r := sa.LockedRemainder(i, h)
				if left := sa.StakedBalance - moved; r > left {
					r = left
				}
				if r > 0 {
					moved += r
					ret = append(ret, HeightAmount{Height: sa.LockedInitBlock[i], Amount: r})
				}
			}
			if touched {
				if out[n] == nil {
					out[n] = map[[common.AddressLength]byte][]HeightAmount{}
				}
				out[n][a] = ret
			}
		}
	}
	return out
}

func maturityAddr(i int) common.Address {
	var a common.Address
	a.ByteValue[0], a.ByteValue[1] = 0x3f, byte(i)
	return a
}

// runMaturityHistory runs one seeded history on today's maps and the mirror.
func runMaturityHistory(t *testing.T, seed int64) {
	defer TakeWriterForTest()()

	r := rand.New(rand.NewSource(seed))
	initTestStakingAccounts()
	ResetOperatorTriggers()
	m := newMaturityMirror()
	ids := []int{1 + r.Intn(3), 4 + r.Intn(3)}
	stakers := make([]common.Address, 4)
	for i := range stakers {
		stakers[i] = maturityAddr(i)
	}
	payers := []common.Address{maturityAddr(10), maturityAddr(11)}
	unit := int64(1 + r.Intn(1000))
	// a genesis entry at height 0: stake without a deposit item (matured at once)
	if r.Intn(2) == 0 {
		n, a := ids[0], stakers[0].ByteValue
		g := unit * int64(10+r.Intn(100))
		if err := SetGenesisStake(a, n, g, 0, 0, 0, false); err != nil {
			t.Fatal(err)
		}
		m.follow(t, n, a, 0, g, nil)
	}
	m.check(t, 0, "genesis")
	for h := int64(1); h <= 200; h++ {
		ResetOperatorTriggers()
		for k := r.Intn(4); k > 0; k-- {
			n := ids[r.Intn(len(ids))]
			who := stakers[r.Intn(len(stakers))]
			a := who.ByteValue
			switch op := r.Intn(10); {
			case op < 3: // own stake
				amt := unit * int64(1+r.Intn(50))
				locked, release := int64(0), int64(0)
				if r.Intn(3) == 0 {
					locked = amt / int64(1+r.Intn(3))
					release = 1 + r.Int63n(locked)
				}
				if StakeChangeRefusal(a, n, amt, h) != nil {
					continue
				}
				if err := StakeLocked(a, n, amt, locked, release, h, 1000+h, r.Intn(2) == 0, byte(r.Intn(4))); err != nil {
					t.Fatal(err)
				}
				m.follow(t, n, a, h, amt, nil)
			case op < 6: // a third-party lock
				amt := unit * int64(1+r.Intn(50))
				locked := amt - r.Int63n(amt)
				release := 1 + r.Int63n(locked)
				p := payers[r.Intn(len(payers))]
				if err := StakeLockedFor(a, p.ByteValue, n, amt, locked, release, h, 1000+h, byte(1+r.Intn(3))); err != nil {
					t.Fatal(err)
				}
				m.follow(t, n, a, h, amt, nil)
			case op < 9: // unstake, all of it now and then
				sa := liveStaking.group(n).AllStakingAccounts[a]
				if sa.StakedBalance <= 0 {
					continue
				}
				amt := -(1 + r.Int63n(sa.StakedBalance))
				if r.Intn(3) == 0 {
					amt = -sa.StakedBalance
				}
				if StakeChangeRefusal(a, n, amt, h) != nil {
					continue
				}
				if err := Unstake(a, n, amt, h, 1000+h); err != nil {
					t.Fatal(err)
				}
				m.follow(t, n, a, h, 0, nil)
			default: // a scheme break voids young locks of the broken slot
				slots := byte(1 + r.Intn(3))
				ret := voidReturns(slots, h)
				if _, err := VoidLocks(slots, h, 1000+h); err != nil {
					t.Fatal(err)
				}
				for n, es := range ret {
					for a, items := range es {
						if m.del[n] == nil {
							continue
						}
						m.follow(t, n, a, h, 0, items)
					}
				}
			}
			m.check(t, h, "after an operation")
		}
		m.check(t, h, "end of block")
	}
}

func TestMaturedScheduleEqualsWindowDeposits(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	defer SnapshotStateForTest()()
	for seed := int64(1); seed <= 300; seed++ {
		runMaturityHistory(t, seed)
	}
}

func TestMaturityBytesIndependentOfReadHeight(t *testing.T) {
	d := &Delegated{}
	e := &StakingEntry{Staker: [common.AddressLength]byte{1}}
	if err := EntryStakeChange(d, e, 100, 500, 500, nil); err != nil {
		t.Fatal(err)
	}
	if err := EntryStakeChange(d, e, 110, 900, 400, nil); err != nil {
		t.Fatal(err)
	}
	if err := EntryStakeChange(d, e, 120, 300, 0, nil); err != nil {
		t.Fatal(err)
	}
	db, eb := EncodeDelegated(*d), EncodeStakingEntry(*e)
	prev := int64(-1)
	for p := int64(120); p <= 400; p++ {
		got := MaturedAt(d.Total, d.Schedule, p)
		if got < prev {
			t.Fatalf("matured stake fell from %d to %d at %d", prev, got, p)
		}
		prev = got
		if !bytes.Equal(EncodeDelegated(*d), db) || !bytes.Equal(EncodeStakingEntry(*e), eb) {
			t.Fatalf("a read at %d changed the record bytes", p)
		}
	}
	if prev != 300 {
		t.Fatalf("everything matured gives %d, want 300", prev)
	}
}

func TestStakeZeroDropsDeposits(t *testing.T) {
	defer TakeWriterForTest()()

	logger.InitLogger()
	defer logger.CloseLogger()
	defer SnapshotStateForTest()()
	initTestStakingAccounts()
	ResetOperatorTriggers()
	m := newMaturityMirror()
	a, b := maturityAddr(1), maturityAddr(2)
	const n = 7
	if err := Stake(a.ByteValue, n, 1000, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	m.follow(t, n, a.ByteValue, 40, 1000, nil)
	if err := StakeLockedFor(b.ByteValue, a.ByteValue, n, 300, 300, 300, 41, 2, 1); err != nil {
		t.Fatal(err)
	}
	m.follow(t, n, b.ByteValue, 41, 300, nil)
	if err := StakeLockedFor(b.ByteValue, a.ByteValue, n, 200, 0, 0, 43, 3, 0); err != nil {
		t.Fatal(err)
	}
	m.follow(t, n, b.ByteValue, 43, 200, nil)
	m.check(t, 43, "before the exit")
	if err := Unstake(b.ByteValue, n, -500, 44, 4); err != nil {
		t.Fatal(err)
	}
	m.follow(t, n, b.ByteValue, 44, 0, nil)
	_, e := m.entry(n, b.ByteValue)
	if e.Stake != 0 || len(e.Deposits) != 0 || len(e.Locks) != 0 || !e.AccPaid.IsZero() {
		t.Fatalf("an exited entry keeps %+v", e)
	}
	if s := EntrySteps(e.Stake, e.Deposits); len(s) != 0 {
		t.Fatalf("an exited entry has steps %v", s)
	}
	m.check(t, 44, "after the exit")
	// a later deposit within the window of the dropped ones
	if err := StakeLockedFor(b.ByteValue, a.ByteValue, n, 50, 0, 0, 46, 5, 0); err != nil {
		t.Fatal(err)
	}
	m.follow(t, n, b.ByteValue, 46, 50, nil)
	m.check(t, 46, "after a new deposit")
}

func TestGenesisDepositNotRecorded(t *testing.T) {
	if got, err := AddDeposit(nil, 0, 12345); err != nil || len(got) != 0 {
		t.Fatalf("AddDeposit at height 0 gives %v", got)
	}
	for p := int64(0); p <= 40; p++ {
		if got := MaturedAt(777, nil, p); got != 777 {
			t.Fatalf("MaturedAt(777, nil, %d) = %d", p, got)
		}
	}
	d, e := &Delegated{}, &StakingEntry{Staker: [common.AddressLength]byte{9}}
	if err := EntryStakeChange(d, e, 0, 777, 777, nil); err != nil {
		t.Fatal(err)
	}
	if len(e.Deposits) != 0 || len(d.Schedule) != 0 || d.Total != 777 || d.Stakers != 1 {
		t.Fatalf("genesis stake recorded %+v / %+v", e, d)
	}
	if got := MaturedAt(d.Total, d.Schedule, 1); got != 777 {
		t.Fatalf("genesis stake matured at block 1: %d", got)
	}
}

// TestMaturityItemsBound: a deposit in each of W+1 consecutive blocks, then
// more: the deposits and the schedule never exceed maxMaturityItems (37).
func TestMaturityItemsBound(t *testing.T) {
	W := common.MinNumberOfBlocksInStake
	d, e := &Delegated{}, &StakingEntry{Staker: [common.AddressLength]byte{3}}
	stake := int64(0)
	for h := int64(100); h <= 100+3*W; h++ {
		stake += 10
		if err := EntryStakeChange(d, e, h, stake, 10, nil); err != nil {
			t.Fatal(err)
		}
		want := int(h - 100 + 1)
		if want > maxMaturityItems {
			want = maxMaturityItems
		}
		if len(e.Deposits) != want || len(d.Schedule) != want {
			t.Fatalf("h=%d: %d deposits, %d schedule items, want %d", h, len(e.Deposits), len(d.Schedule), want)
		}
		mustEncodeEntry(t, *e)
		mustEncodeDelegated(t, *d)
	}
	if maxMaturityItems != int(W)+1 {
		t.Fatalf("maxMaturityItems %d", maxMaturityItems)
	}
}

func TestMaturityPrimitives(t *testing.T) {
	W := common.MinNumberOfBlocksInStake
	items := []HeightAmount{{10, 5}, {20, 6}, {30, 7}}
	// CutBelow drops heights <= h - 1 - W
	if got := CutBelow(items, 20+1+W); !reflect.DeepEqual(got, []HeightAmount{{30, 7}}) {
		t.Fatalf("CutBelow: %v", got)
	}
	if got := CutBelow(items, 10+W); !reflect.DeepEqual(got, items) {
		t.Fatalf("CutBelow keeps h-W: %v", got)
	}
	if got := CutBelow(items, 1000); got != nil {
		t.Fatalf("CutBelow of everything: %v", got)
	}
	// AddDeposit sums at one height, keeps order, ignores height 0 and amount <= 0
	got := mustAddDeposit(t, items, 30, 3)
	if !reflect.DeepEqual(got, []HeightAmount{{10, 5}, {20, 6}, {30, 10}}) || items[2].Amount != 7 {
		t.Fatalf("AddDeposit: %v (input %v)", got, items)
	}
	if got := mustAddDeposit(t, items, 40, 0); !reflect.DeepEqual(got, items) {
		t.Fatalf("AddDeposit of 0: %v", got)
	}
	if got := mustAddDeposit(t, items, 40, 1); !reflect.DeepEqual(got, append(append([]HeightAmount(nil), items...), HeightAmount{40, 1})) {
		t.Fatalf("AddDeposit new height: %v", got)
	}
	// ReturnDeposit floors at 0 and drops the item at 0
	if got := ReturnDeposit(items, 20, 4); !reflect.DeepEqual(got, []HeightAmount{{10, 5}, {20, 2}, {30, 7}}) {
		t.Fatalf("ReturnDeposit: %v", got)
	}
	if got := ReturnDeposit(items, 20, 100); !reflect.DeepEqual(got, []HeightAmount{{10, 5}, {30, 7}}) {
		t.Fatalf("ReturnDeposit to 0: %v", got)
	}
	if got := ReturnDeposit(items, 25, 1); !reflect.DeepEqual(got, items) {
		t.Fatalf("ReturnDeposit without an item: %v", got)
	}
	// EntrySteps: S = 10, deposits 5, 6, 7 (u = 18, 13, 7, 0):
	// step(10) = max(0,10-13) - max(0,10-18) = 0, step(20) = 3 - 0 = 3, step(30) = 10 - 3 = 7
	if got := EntrySteps(10, items); !reflect.DeepEqual(got, []HeightAmount{{20, 3}, {30, 7}}) {
		t.Fatalf("EntrySteps: %v", got)
	}
	if got := EntrySteps(100, items); !reflect.DeepEqual(got, items) {
		t.Fatalf("EntrySteps above every deposit: %v", got)
	}
	// ApplyScheduleDelta
	sch, err := ApplyScheduleDelta([]HeightAmount{{20, 3}, {30, 9}}, []HeightAmount{{20, 3}, {30, 7}}, []HeightAmount{{30, 1}, {31, 4}})
	if err != nil || !reflect.DeepEqual(sch, []HeightAmount{{30, 3}, {31, 4}}) {
		t.Fatalf("ApplyScheduleDelta: %v %v", sch, err)
	}
	if _, err := ApplyScheduleDelta([]HeightAmount{{20, 3}}, []HeightAmount{{20, 4}}, nil); err == nil {
		t.Fatal("a negative schedule item was accepted")
	}
	// MaturedAt: heights > p - W count as unmatured
	if got := MaturedAt(100, []HeightAmount{{20, 3}, {30, 7}}, 30+W-1); got != 93 {
		t.Fatalf("MaturedAt: %d", got)
	}
	if got := MaturedAt(100, []HeightAmount{{20, 3}, {30, 7}}, 30+W); got != 100 {
		t.Fatalf("MaturedAt after the window: %d", got)
	}
	if got := MaturedAt(5, []HeightAmount{{20, 30}}, 20); got != 0 {
		t.Fatalf("MaturedAt not floored: %d", got)
	}
	if got := MaturedAt(math.MaxInt64, []HeightAmount{{20, math.MaxInt64}, {21, math.MaxInt64}}, 21); got != 0 {
		t.Fatalf("MaturedAt of a huge schedule: %d", got)
	}
}

// FuzzMaturity: random stake changes on two entries of one record keep the
// value domain, the item bound and MaturedAt equal to the per-entry formula
// of today (max(0, S_e - window deposits), summed).
func FuzzMaturity(f *testing.F) {
	f.Add(int64(1), []byte{1, 2, 3, 4, 5, 6, 7, 8})
	f.Fuzz(func(t *testing.T, seed int64, ops []byte) {
		r := rand.New(rand.NewSource(seed))
		W := common.MinNumberOfBlocksInStake
		d := &Delegated{}
		es := []*StakingEntry{{Staker: [common.AddressLength]byte{1}}, {Staker: [common.AddressLength]byte{2}}}
		all := [][]HeightAmount{nil, nil} // every deposit ever, uncut
		h := int64(1)
		for _, op := range ops {
			h += int64(op % 5)
			i := int(op/5) % 2
			e := es[i]
			newStake, dep := e.Stake, int64(0)
			var ret []HeightAmount
			switch (op / 10) % 3 {
			case 0:
				dep = 1 + r.Int63n(1<<40)
				newStake += dep
				all[i] = mustAddDeposit(t, all[i], h, dep)
			case 1:
				if e.Stake > 0 {
					newStake -= 1 + r.Int63n(e.Stake)
				}
			case 2:
				if len(e.Deposits) > 0 && e.Stake > 0 {
					it := e.Deposits[r.Intn(len(e.Deposits))]
					x := 1 + r.Int63n(it.Amount)
					if x > e.Stake {
						x = e.Stake
					}
					newStake -= x
					ret = []HeightAmount{{it.Height, x}}
					all[i] = ReturnDeposit(all[i], it.Height, x)
				}
			}
			if err := EntryStakeChange(d, e, h, newStake, dep, ret); err != nil {
				t.Fatal(err)
			}
			if newStake == 0 {
				all[i] = nil
			}
			EncodeStakingEntry(*e)
			EncodeDelegated(*d)
			if len(d.Schedule) > maxMaturityItems || len(e.Deposits) > maxMaturityItems {
				t.Fatalf("items above the bound")
			}
			for p := h; p <= h+W; p++ {
				want := int64(0)
				for j, x := range es {
					m := x.Stake
					for _, it := range all[j] {
						if it.Height > p-W && it.Height <= p {
							m -= it.Amount
						}
					}
					if m > 0 {
						want += m
					}
				}
				if got := MaturedAt(d.Total, d.Schedule, p); got != want {
					keys := make([]int64, 0)
					for _, it := range d.Schedule {
						keys = append(keys, it.Height)
					}
					sort.Slice(keys, func(a, b int) bool { return keys[a] < keys[b] })
					t.Fatalf("p=%d: MaturedAt %d, want %d (schedule heights %v)", p, got, want, keys)
				}
			}
		}
	})
}

func mustAddDeposit(t *testing.T, items []HeightAmount, h, amount int64) []HeightAmount {
	t.Helper()
	out, err := AddDeposit(items, h, amount)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestAddDepositOverflowRefused (ruling R21 b): a deposit sum beyond int64 is
// an error, never a saturated item; the input is not changed.
func TestAddDepositOverflowRefused(t *testing.T) {
	items := []HeightAmount{{5, math.MaxInt64 - 1}}
	if got, err := AddDeposit(items, 5, 1); err != nil || got[0].Amount != math.MaxInt64 {
		t.Fatalf("a sum of exactly MaxInt64: %v %v", got, err)
	}
	if got, err := AddDeposit(items, 5, 2); err == nil {
		t.Fatalf("an overflowing deposit sum was accepted: %v", got)
	}
	if items[0].Amount != math.MaxInt64-1 {
		t.Fatal("input changed")
	}
	// EntryStakeChange passes the refusal on and changes nothing
	d, e := &Delegated{Total: 10, Stakers: 1}, &StakingEntry{Staker: [common.AddressLength]byte{4}, Stake: 10, Deposits: []HeightAmount{{5, math.MaxInt64 - 1}}}
	d0, e0 := *d, *e
	if err := EntryStakeChange(d, e, 5, 10, 2, nil); err == nil {
		t.Fatal("EntryStakeChange accepted an overflowing deposit")
	}
	if !reflect.DeepEqual(*d, d0) || !reflect.DeepEqual(*e, e0) {
		t.Fatal("a refused stake change changed the records")
	}
}

// TestEntryStakeChangeRefusesUnreleasedLock (ruling R21 a): an entry whose
// stake would reach 0 while a lock it holds still has a remainder at h is an
// error (never an unreleased lock dropped); once every lock has released,
// the stake goes to 0 and the locks go with it (R19). The remainder is
// today's LockedRemainder.
func TestEntryStakeChangeRefusesUnreleasedLock(t *testing.T) {
	lock := Lock{Amount: 100, Release: 1, InitBlock: 10, Sender: [common.AddressLength]byte{7}, Slots: 1}
	d := &Delegated{Total: 100, Stakers: 1}
	e := &StakingEntry{Staker: [common.AddressLength]byte{6}, Stake: 100, Locks: []Lock{lock}}
	d0, e0 := *d, *e
	for _, h := range []int64{10, 11, 109} {
		if err := EntryStakeChange(d, e, h, 0, 0, nil); err == nil {
			t.Fatalf("h=%d: a stake of 0 under an unreleased lock was accepted", h)
		}
		if !reflect.DeepEqual(*d, d0) || !reflect.DeepEqual(*e, e0) {
			t.Fatalf("h=%d: a refused change changed the records", h)
		}
	}
	// a stake above 0 keeps its locks (the caller's)
	if err := EntryStakeChange(d, e, 50, 60, 0, nil); err != nil || len(e.Locks) != 1 {
		t.Fatalf("a partial unstake under a lock: %v %+v", err, e)
	}
	if err := EntryStakeChange(d, e, 110, 0, 0, nil); err != nil || len(e.Locks) != 0 || e.Stake != 0 {
		t.Fatalf("an exit after the lock released: %v %+v", err, e)
	}
	// the remainder equals today's LockedRemainder over random locks and heights
	r := rand.New(rand.NewSource(21))
	for i := 0; i < 100000; i++ {
		amount := 1 + r.Int63n(1<<uint(1+r.Intn(62)))
		release := r.Int63n(amount + 1)
		l := Lock{Amount: amount, Release: release, InitBlock: r.Int63n(1 << 30)}
		h := l.InitBlock - 5 + r.Int63n(1<<uint(1+r.Intn(40)))
		sa := StakingAccount{LockedAmount: []int64{amount}, ReleasePerBlock: []int64{release}, LockedInitBlock: []int64{l.InitBlock}}
		if got, want := LockRemainder(l, h), sa.LockedRemainder(0, h); got != want {
			t.Fatalf("LockRemainder(%+v, %d) = %d, today %d", l, h, got, want)
		}
	}
}

func naiveLiveMaturity(entries map[[common.AddressLength]byte]legacyStakingAccount, p, w int64) int64 {
	var sum int64
	for _, sa := range entries {
		mature := sa.StakedBalance
		for _, v := range MaturityWindowDeposits(sa, p, w) {
			mature -= v.Amount
		}
		if mature > 0 {
			sum += mature
		}
	}
	return sum
}
