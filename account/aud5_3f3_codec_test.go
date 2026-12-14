package account

// Stage 3F Task 3: the native records' canonical codecs (design 2.1, 2.2).
// Canonical: Decode(Encode(v)) == v for every valid v, Encode(Decode(b)) == b
// for every b that decodes, and every default value encodes to nil (a default
// record has no key, 2.3).

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"math/rand"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// ---- seeded generators of valid, non-default records ----

func randAddr(r *rand.Rand) (a [common.AddressLength]byte) {
	r.Read(a[:])
	return a
}

// randI64: a value of the codec's domain (every i64 field is >= 0, R18).
func randI64(r *rand.Rand) int64 {
	switch r.Intn(6) {
	case 0:
		return 0
	case 1:
		return math.MaxInt64
	case 2:
		return r.Int63n(1000)
	default:
		return r.Int63()
	}
}

func randPos(r *rand.Rand) int64 { return 1 + r.Int63n(math.MaxInt64-1) }

func randSigners(r *rand.Rand, max int) [][common.AddressLength]byte {
	n := r.Intn(max + 1)
	if n == 0 {
		return nil
	}
	out := make([][common.AddressLength]byte, n)
	for i := range out {
		out[i] = randAddr(r)
	}
	return out
}

// randHeightAmounts: strictly ascending heights > 0, amounts > 0, at most n.
func randHeightAmounts(r *rand.Rand, n int) []HeightAmount {
	k := r.Intn(n + 1)
	if k == 0 {
		return nil
	}
	out := make([]HeightAmount, k)
	h := int64(0)
	for i := range out {
		h += 1 + r.Int63n(5)
		out[i] = HeightAmount{Height: h, Amount: 1 + r.Int63n(1<<40)}
	}
	return out
}

func randAccount(r *rand.Rand) Account {
	for {
		a := Account{Address: randAddr(r), Balance: randI64(r)}
		if r.Intn(2) == 0 {
			a.TransactionDelay = randI64(r)
			a.MultiSignNumber = uint8(r.Intn(256))
			a.MultiSignAddresses = randSigners(r, 6)
		}
		if r.Intn(2) == 0 {
			a.RecoveryCommit = randAddr(r)
		}
		if r.Intn(2) == 0 {
			a.SpareCommit = randAddr(r)
		}
		if r.Intn(2) == 0 {
			a.RecoveryPendingCommit = randAddr(r)
			if r.Intn(2) == 0 {
				a.SparePendingCommit = randAddr(r)
			}
			a.RecoveryPendingHeight = randI64(r)
		}
		if r.Intn(2) == 0 {
			a.PendingTransactionDelay = randI64(r)
			a.PendingMultiSignNumber = uint8(r.Intn(256))
			a.PendingMultiSignAddresses = randSigners(r, 6)
			a.PolicyPendingHeight = randI64(r)
		}
		if EncodeAccount(a) != nil {
			return a
		}
	}
}

func randBind(r *rand.Rand) RecoveryBind {
	b := RecoveryBind{Identity: randAddr(r), Height: randPos(r)}
	r.Read(b.Payload[:])
	return b
}

func randU128(r *rand.Rand) U128 {
	switch r.Intn(4) {
	case 0:
		return U128{}
	case 1:
		return U128{Hi: math.MaxUint64, Lo: math.MaxUint64}
	default:
		return U128{Hi: r.Uint64() >> uint(r.Intn(64)), Lo: r.Uint64()}
	}
}

func randDelegated(r *rand.Rand) Delegated {
	for {
		d := Delegated{}
		if r.Intn(4) != 0 {
			d.Total = randI64(r)
			d.Stakers = r.Uint32()
			d.StakeChangedAt = randI64(r)
		}
		if r.Intn(2) == 0 {
			d.Operator = randAddr(r)
		}
		if r.Intn(2) == 0 {
			d.PendingOperator = randAddr(r)
			d.PendingSince = randI64(r)
		}
		if r.Intn(2) == 0 {
			r.Read(d.RandCommit[:])
			d.RandCommitHeight = randI64(r)
		}
		d.Acc, d.Rem, d.Unsettled = randU128(r), randU128(r), randI64(r)
		d.Schedule = randHeightAmounts(r, maxMaturityItems)
		if EncodeDelegated(d) != nil {
			return d
		}
	}
}

func randStakingEntry(r *rand.Rand) StakingEntry {
	for {
		e := StakingEntry{Staker: randAddr(r), Rewards: randI64(r), LastStakeHeight: randI64(r)}
		if r.Intn(4) != 0 {
			e.Stake = randPos(r)
			e.AccPaid = randU128(r)
			e.Operational = r.Intn(2) == 0
			e.OperationalSince = randI64(r)
			e.Deposits = randHeightAmounts(r, maxMaturityItems)
		}
		if n := r.Intn(4); n > 0 && e.Stake > 0 {
			e.Locks = make([]Lock, n)
			for i := range e.Locks {
				amount := randPos(r)
				e.Locks[i] = Lock{Amount: amount, Release: r.Int63n(amount + 1), InitBlock: randI64(r),
					Sender: randAddr(r), Slots: uint8(r.Intn(4))}
			}
		}
		if EncodeStakingEntry(e) != nil {
			return e
		}
	}
}

func randPool(r *rand.Rand) Pool {
	for {
		p := Pool{CoinPool: randI64(r), TokenPool: randI64(r), TotalShares: randI64(r)}
		if EncodePool(p) != nil {
			return p
		}
	}
}

func randTotals(r *rand.Rand) SupplyTotals {
	for {
		s := SupplyTotals{Balances: randI64(r), Staked: randI64(r), Rewards: randI64(r)}
		if EncodeSupplyTotals(s) != nil {
			return s
		}
	}
}

func randCounters(r *rand.Rand) Counters {
	for {
		c := Counters{Sent: randI64(r), Received: randI64(r), StakeEvents: randI64(r)}
		if EncodeCounters(c) != nil {
			return c
		}
	}
}

func randBreaks(r *rand.Rand) []int64 {
	n := 1 + r.Intn(20)
	out := make([]int64, n)
	h := int64(0)
	for i := range out {
		h += 1 + r.Int63n(1000)
		out[i] = h
	}
	return out
}

// ---- round trip ----

func roundTrip[T any](t *testing.T, name string, v T, enc func(T) []byte, dec func([]byte) (T, error)) {
	t.Helper()
	b := enc(v)
	if len(b) == 0 {
		t.Fatalf("%s: a non-default value encoded to nothing: %+v", name, v)
	}
	got, err := dec(b)
	if err != nil {
		t.Fatalf("%s: decode of its own encoding: %v (%x)", name, err, b)
	}
	if !reflect.DeepEqual(got, v) {
		t.Fatalf("%s: Decode(Encode(v)) != v\n got %+v\nwant %+v", name, got, v)
	}
	if b2 := enc(got); !bytes.Equal(b2, b) {
		t.Fatalf("%s: Encode(Decode(b)) != b", name)
	}
}

func TestCodecRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(3003))
	for i := 0; i < 500; i++ {
		a := randAccount(r)
		roundTrip(t, "account", a, EncodeAccount, func(b []byte) (Account, error) { return DecodeAccount(a.Address, b) })
		roundTrip(t, "bind", randBind(r), EncodeRecoveryBind, DecodeRecoveryBind)
		roundTrip(t, "delegated", randDelegated(r), EncodeDelegated, DecodeDelegated)
		e := randStakingEntry(r)
		roundTrip(t, "entry", e, EncodeStakingEntry, func(b []byte) (StakingEntry, error) { return DecodeStakingEntry(e.Staker, b) })
		roundTrip(t, "pool", randPool(r), EncodePool, DecodePool)
		roundTrip(t, "shares", randPos(r), EncodeShares, DecodeShares)
		roundTrip(t, "totals", randTotals(r), EncodeSupplyTotals, DecodeSupplyTotals)
		roundTrip(t, "breaks", randBreaks(r), EncodeSchemeBreaks, DecodeSchemeBreaks)
		roundTrip(t, "counters", randCounters(r), EncodeCounters, DecodeCounters)
	}
	// Every default value encodes to nil (no key, 2.3).
	defaults := map[string][]byte{
		"account":                     EncodeAccount(Account{}),
		"account with only its key":   EncodeAccount(Account{Address: [common.AddressLength]byte{1}}),
		"account with transport only": EncodeAccount(Account{SentCount: 5, ReceivedCount: 7}),
		"account with empty lists":    EncodeAccount(Account{MultiSignAddresses: [][common.AddressLength]byte{}, PendingMultiSignAddresses: [][common.AddressLength]byte{}}),
		"delegated":                   EncodeDelegated(Delegated{}),
		"delegated empty schedule":    EncodeDelegated(Delegated{Schedule: []HeightAmount{}}),
		"entry":                       EncodeStakingEntry(StakingEntry{}),
		"entry with only its key":     EncodeStakingEntry(StakingEntry{Staker: [common.AddressLength]byte{9}}),
		"entry empty lists":           EncodeStakingEntry(StakingEntry{Locks: []Lock{}, Deposits: []HeightAmount{}}),
		"pool":                        EncodePool(Pool{}),
		"shares":                      EncodeShares(0),
		"totals":                      EncodeSupplyTotals(SupplyTotals{}),
		"breaks nil":                  EncodeSchemeBreaks(nil),
		"breaks empty":                EncodeSchemeBreaks([]int64{}),
		"counters":                    EncodeCounters(Counters{}),
	}
	for name, b := range defaults {
		if b != nil {
			t.Errorf("default %s encoded to %x, want nil", name, b)
		}
	}
	// A bind is never default (2.3): the smallest bind has its 60 bytes.
	if b := EncodeRecoveryBind(RecoveryBind{Height: 1}); len(b) != 40+common.AddressLength {
		t.Errorf("bind encoded to %d bytes, want %d", len(b), 40+common.AddressLength)
	}
	// The decoder sets the key fields and nothing outside the record.
	a, err := DecodeAccount([common.AddressLength]byte{7}, EncodeAccount(Account{Balance: 1, SentCount: 3}))
	if err != nil || a.Address != [common.AddressLength]byte{7} || a.SentCount != 0 || a.Balance != 1 {
		t.Errorf("DecodeAccount: %+v %v", a, err)
	}
	e, err := DecodeStakingEntry([common.AddressLength]byte{8}, EncodeStakingEntry(StakingEntry{Stake: 1}))
	if err != nil || e.Staker != [common.AddressLength]byte{8} || e.Stake != 1 {
		t.Errorf("DecodeStakingEntry: %+v %v", e, err)
	}
}

// ---- hand-built bytes ----

type byteBuilder struct{ b []byte }

func (w *byteBuilder) u8(v uint8) *byteBuilder { w.b = append(w.b, v); return w }
func (w *byteBuilder) u16(v uint16) *byteBuilder {
	w.b = binary.LittleEndian.AppendUint16(w.b, v)
	return w
}
func (w *byteBuilder) u32(v uint32) *byteBuilder {
	w.b = binary.LittleEndian.AppendUint32(w.b, v)
	return w
}
func (w *byteBuilder) i64(v int64) *byteBuilder {
	w.b = binary.LittleEndian.AppendUint64(w.b, uint64(v))
	return w
}
func (w *byteBuilder) u128(hi, lo uint64) *byteBuilder { return w.i64(int64(lo)).i64(int64(hi)) }
func (w *byteBuilder) addr(v byte) *byteBuilder {
	var a [common.AddressLength]byte
	if v != 0 {
		for i := range a {
			a[i] = v
		}
	}
	w.b = append(w.b, a[:]...)
	return w
}
func (w *byteBuilder) zeros(n int) *byteBuilder  { w.b = append(w.b, make([]byte, n)...); return w }
func (w *byteBuilder) raw(b []byte) *byteBuilder { w.b = append(w.b, b...); return w }
func (w *byteBuilder) bytes() []byte             { return append([]byte(nil), w.b...) }

func bb() *byteBuilder { return &byteBuilder{} }

// delegatedHead: the 150-byte fixed part with total = 1 and stakers = 1, the
// schedule count left to the caller.
func delegatedHead() *byteBuilder {
	return bb().i64(1).u32(1).i64(0).addr(0).addr(0).i64(0).zeros(32).i64(0).u128(0, 0).u128(0, 0).i64(0)
}

// entryHead: stake, rewards, accPaid, lastStakeHeight, flags, opSince.
func entryHead(stake int64, accPaidLo uint64, flags uint8, opSince int64) *byteBuilder {
	return bb().i64(stake).i64(1).u128(0, accPaidLo).i64(0).u8(flags).i64(opSince)
}

func TestCodecRejectsNonCanonical(t *testing.T) {
	plain := bb().u8(0).i64(1).bytes()
	sched := func(items ...[2]int64) []byte {
		w := delegatedHead().u16(uint16(len(items)))
		for _, it := range items {
			w.i64(it[0]).i64(it[1])
		}
		return w.bytes()
	}
	deps := func(items ...[2]int64) []byte {
		w := entryHead(10, 0, 0, 0).u32(0).u16(uint16(len(items)))
		for _, it := range items {
			w.i64(it[0]).i64(it[1])
		}
		return w.bytes()
	}
	many := make([][2]int64, maxMaturityItems+1)
	for i := range many {
		many[i] = [2]int64{int64(i + 1), 1}
	}
	lock := func(amount int64, slots uint8) []byte {
		return entryHead(10, 0, 0, 0).u32(1).i64(amount).i64(1).i64(1).addr(3).u8(slots).u16(0).bytes()
	}
	lockWith := func(stake, amount, release, initBlock int64) []byte {
		return entryHead(stake, 0, 0, 0).u32(1).i64(amount).i64(release).i64(initBlock).addr(3).u8(1).u16(0).bytes()
	}
	delegatedWith := func(total, changedAt, pendingSince, randHeight, unsettled int64) []byte {
		return bb().i64(total).u32(1).i64(changedAt).addr(0).addr(0).i64(pendingSince).zeros(32).i64(randHeight).
			u128(0, 0).u128(0, 0).i64(unsettled).u16(0).bytes()
	}
	cases := []struct {
		name string
		dec  func([]byte) error
		b    []byte
	}{
		// the value domain (R18): every i64 >= 0, bind height >= 1,
		// 0 <= release <= amount, stake 0 => no lock (R19)
		{"account negative balance", decAcc, bb().u8(0).i64(-1).bytes()},
		{"account negative delay", decAcc, bb().u8(0x01).i64(1).i64(-1).u8(0).u8(0).bytes()},
		{"account negative pending height", decAcc, bb().u8(0x08).i64(1).addr(1).addr(0).i64(-1).bytes()},
		{"account negative pending delay", decAcc, bb().u8(0x10).i64(1).i64(-1).u8(0).u8(0).i64(1).bytes()},
		{"account negative policy pending height", decAcc, bb().u8(0x10).i64(1).i64(1).u8(0).u8(0).i64(-1).bytes()},
		{"bind height 0", decBind, bb().addr(1).zeros(32).i64(0).bytes()},
		{"bind negative height", decBind, bb().addr(1).zeros(32).i64(-1).bytes()},
		{"delegated negative total", decDel, delegatedWith(-1, 0, 0, 0, 0)},
		{"delegated negative stakeChangedAt", decDel, delegatedWith(1, -1, 0, 0, 0)},
		{"delegated negative pendingSince", decDel, delegatedWith(1, 0, -1, 0, 0)},
		{"delegated negative randCommitHeight", decDel, delegatedWith(1, 0, 0, -1, 0)},
		{"delegated negative unsettled", decDel, delegatedWith(1, 0, 0, 0, -1)},
		{"entry negative stake", decEntry, entryHead(-1, 0, 0, 0).u32(0).u16(0).bytes()},
		{"entry negative rewards", decEntry, bb().i64(10).i64(-1).u128(0, 0).i64(0).u8(0).i64(0).u32(0).u16(0).bytes()},
		{"entry negative lastStakeHeight", decEntry, bb().i64(10).i64(0).u128(0, 0).i64(-1).u8(0).i64(0).u32(0).u16(0).bytes()},
		{"entry negative operationalSince", decEntry, entryHead(10, 0, 0, -1).u32(0).u16(0).bytes()},
		{"entry stake 0 with a lock", decEntry, lockWith(0, 5, 1, 1)},
		{"entry release above amount", decEntry, lockWith(10, 5, 6, 1)},
		{"entry negative release", decEntry, lockWith(10, 5, -1, 1)},
		{"entry negative lock initBlock", decEntry, lockWith(10, 5, 1, -1)},
		{"pool negative coin", decPool, bb().i64(-1).i64(1).i64(1).bytes()},
		{"pool negative shares", decPool, bb().i64(1).i64(1).i64(-1).bytes()},
		{"totals negative", decTotals, bb().i64(1).i64(-1).i64(0).bytes()},
		{"counters negative", decCounters, bb().i64(0).i64(0).i64(-1).bytes()},
		// account
		{"account empty", decAcc, nil},
		{"account short", decAcc, plain[:8]},
		{"account trailing byte", decAcc, append(append([]byte{}, plain...), 0)},
		{"account encoded default", decAcc, make([]byte, 9)},
		{"account unknown mask bit 6", decAcc, bb().u8(0x40).i64(1).bytes()},
		{"account unknown mask bit 7", decAcc, bb().u8(0x80).i64(1).bytes()},
		{"account policy group all zero", decAcc, bb().u8(0x01).i64(1).i64(0).u8(0).u8(0).bytes()},
		{"account recovery group zero", decAcc, bb().u8(0x02).i64(1).addr(0).bytes()},
		{"account spare group zero", decAcc, bb().u8(0x04).i64(1).addr(0).bytes()},
		{"account pending commit group zero", decAcc, bb().u8(0x08).i64(1).addr(0).addr(0).i64(0).bytes()},
		{"account pending policy group zero", decAcc, bb().u8(0x10).i64(1).i64(0).u8(0).u8(0).i64(0).bytes()},
		{"account signer count beyond bytes", decAcc, bb().u8(0x01).i64(1).i64(1).u8(1).u8(5).addr(1).bytes()},
		{"account group missing", decAcc, bb().u8(0x02).i64(1).bytes()},
		{"account group short", decAcc, bb().u8(0x02).i64(1).zeros(19).bytes()},
		// bind
		{"bind empty", decBind, nil},
		{"bind short", decBind, make([]byte, 59)},
		{"bind long", decBind, make([]byte, 61)},
		// delegated
		{"delegated empty", decDel, nil},
		{"delegated encoded default", decDel, make([]byte, 150)},
		{"delegated short", decDel, sched()[:149]},
		{"delegated trailing", decDel, append(sched(), 0)},
		{"delegated schedule descending", decDel, sched([2]int64{5, 1}, [2]int64{4, 1})},
		{"delegated schedule duplicate height", decDel, sched([2]int64{5, 1}, [2]int64{5, 1})},
		{"delegated schedule height 0", decDel, sched([2]int64{0, 1})},
		{"delegated schedule negative height", decDel, sched([2]int64{-1, 1})},
		{"delegated schedule amount 0", decDel, sched([2]int64{3, 0})},
		{"delegated schedule amount negative", decDel, sched([2]int64{3, -2})},
		{"delegated schedule 38 items", decDel, sched(many...)},
		{"delegated schedule count beyond bytes", decDel, delegatedHead().u16(2).i64(1).i64(1).bytes()},
		// staking entry
		{"entry empty", decEntry, nil},
		{"entry encoded default", decEntry, bb().zeros(55).bytes()},
		{"entry short", decEntry, deps()[:54]},
		{"entry trailing", decEntry, append(deps(), 0)},
		{"entry stake 0 with accPaid", decEntry, entryHead(0, 1, 0, 0).u32(0).u16(0).bytes()},
		{"entry stake 0 operational", decEntry, entryHead(0, 0, 1, 0).u32(0).u16(0).bytes()},
		{"entry stake 0 operationalSince", decEntry, entryHead(0, 0, 0, 7).u32(0).u16(0).bytes()},
		{"entry stake 0 with deposits", decEntry, entryHead(0, 0, 0, 0).u32(0).u16(1).i64(1).i64(1).bytes()},
		{"entry reserved flag bit", decEntry, entryHead(10, 0, 2, 0).u32(0).u16(0).bytes()},
		{"entry lock amount 0", decEntry, lock(0, 1)},
		{"entry lock amount negative", decEntry, lock(-5, 1)},
		{"entry lock reserved slot bit", decEntry, lock(5, 4)},
		{"entry lock count huge", decEntry, entryHead(10, 0, 0, 0).u32(math.MaxUint32).u16(0).bytes()},
		{"entry deposits descending", decEntry, deps([2]int64{9, 1}, [2]int64{8, 1})},
		{"entry deposits duplicate", decEntry, deps([2]int64{9, 1}, [2]int64{9, 1})},
		{"entry deposit height 0", decEntry, deps([2]int64{0, 1})},
		{"entry deposit amount 0", decEntry, deps([2]int64{4, 0})},
		{"entry deposit amount negative", decEntry, deps([2]int64{4, -1})},
		{"entry 38 deposits", decEntry, deps(many...)},
		{"entry deposit count beyond bytes", decEntry, entryHead(10, 0, 0, 0).u32(0).u16(3).i64(1).i64(1).bytes()},
		// pool, shares, totals, counters
		{"pool empty", decPool, nil},
		{"pool encoded default", decPool, make([]byte, 24)},
		{"pool short", decPool, bb().i64(1).i64(1).bytes()},
		{"pool trailing", decPool, bb().i64(1).i64(1).i64(1).u8(0).bytes()},
		{"shares empty", decShares, nil},
		{"shares 0", decShares, bb().i64(0).bytes()},
		{"shares negative", decShares, bb().i64(-1).bytes()},
		{"shares short", decShares, []byte{1, 0, 0}},
		{"shares trailing", decShares, bb().i64(1).u8(0).bytes()},
		{"totals encoded default", decTotals, make([]byte, 24)},
		{"totals short", decTotals, make([]byte, 23)},
		{"counters encoded default", decCounters, make([]byte, 24)},
		{"counters trailing", decCounters, bb().i64(1).i64(0).i64(0).u8(0).bytes()},
		// breaks
		{"breaks empty", decBreaks, nil},
		{"breaks encoded default", decBreaks, bb().u32(0).bytes()},
		{"breaks descending", decBreaks, bb().u32(2).i64(5).i64(4).bytes()},
		{"breaks duplicate", decBreaks, bb().u32(2).i64(5).i64(5).bytes()},
		{"breaks height 0", decBreaks, bb().u32(1).i64(0).bytes()},
		{"breaks count beyond bytes", decBreaks, bb().u32(math.MaxUint32).i64(1).bytes()},
		{"breaks trailing", decBreaks, bb().u32(1).i64(1).u8(0).bytes()},
	}
	for _, c := range cases {
		if err := c.dec(c.b); err == nil {
			t.Errorf("%s: %x decoded without an error", c.name, c.b)
		}
	}
	// The hand-built heads are valid where nothing is wrong (the table tests
	// one fault at a time).
	for name, b := range map[string][]byte{"plain": plain, "sched": sched([2]int64{1, 1}), "deps": deps([2]int64{1, 1}),
		"lock": lock(5, 3), "lockWith": lockWith(10, 5, 5, 0), "delegatedWith": delegatedWith(1, 0, 0, 0, 0)} {
		dec := map[string]func([]byte) error{"plain": decAcc, "sched": decDel, "deps": decEntry, "lock": decEntry,
			"lockWith": decEntry, "delegatedWith": decDel}[name]
		if err := dec(b); err != nil {
			t.Errorf("valid %s refused: %v", name, err)
		}
	}
}

func decAcc(b []byte) error  { _, err := DecodeAccount([common.AddressLength]byte{}, b); return err }
func decBind(b []byte) error { _, err := DecodeRecoveryBind(b); return err }
func decDel(b []byte) error  { _, err := DecodeDelegated(b); return err }
func decEntry(b []byte) error {
	_, err := DecodeStakingEntry([common.AddressLength]byte{}, b)
	return err
}
func decPool(b []byte) error     { _, err := DecodePool(b); return err }
func decShares(b []byte) error   { _, err := DecodeShares(b); return err }
func decTotals(b []byte) error   { _, err := DecodeSupplyTotals(b); return err }
func decCounters(b []byte) error { _, err := DecodeCounters(b); return err }
func decBreaks(b []byte) error   { _, err := DecodeSchemeBreaks(b); return err }

// TestEncodeRefusesInvalidValue: an encoder never emits bytes its decoder
// refuses - a value no rule may produce is a caller bug and panics, before
// anything is written.
func TestEncodeRefusesInvalidValue(t *testing.T) {
	many := make([]HeightAmount, maxMaturityItems+1)
	for i := range many {
		many[i] = HeightAmount{Height: int64(i + 1), Amount: 1}
	}
	signers := make([][common.AddressLength]byte, 256)
	for name, f := range map[string]func(){
		"account negative balance": func() { EncodeAccount(Account{Balance: -1}) },
		"account negative delay":   func() { EncodeAccount(Account{Balance: 1, TransactionDelay: -1}) },
		"account negative pending height": func() {
			EncodeAccount(Account{RecoveryPendingCommit: [common.AddressLength]byte{1}, RecoveryPendingHeight: -1})
		},
		"account negative policy height":  func() { EncodeAccount(Account{PendingTransactionDelay: 1, PolicyPendingHeight: -1}) },
		"bind height 0":                   func() { EncodeRecoveryBind(RecoveryBind{}) },
		"bind negative height":            func() { EncodeRecoveryBind(RecoveryBind{Height: -1}) },
		"delegated negative total":        func() { EncodeDelegated(Delegated{Total: -1}) },
		"delegated negative changedAt":    func() { EncodeDelegated(Delegated{Total: 1, StakeChangedAt: -1}) },
		"delegated negative unsettled":    func() { EncodeDelegated(Delegated{Unsettled: -1}) },
		"delegated negative randHeight":   func() { EncodeDelegated(Delegated{RandCommitHeight: -1}) },
		"delegated negative pendingSince": func() { EncodeDelegated(Delegated{PendingSince: -1}) },
		"entry negative stake":            func() { EncodeStakingEntry(StakingEntry{Stake: -1}) },
		"entry negative rewards":          func() { EncodeStakingEntry(StakingEntry{Rewards: -1}) },
		"entry negative lastStake":        func() { EncodeStakingEntry(StakingEntry{Stake: 1, LastStakeHeight: -1}) },
		"entry negative opSince":          func() { EncodeStakingEntry(StakingEntry{Stake: 1, OperationalSince: -1}) },
		"entry stake 0 with a lock":       func() { EncodeStakingEntry(StakingEntry{Rewards: 1, Locks: []Lock{{Amount: 1}}}) },
		"entry release above amount":      func() { EncodeStakingEntry(StakingEntry{Stake: 9, Locks: []Lock{{Amount: 1, Release: 2}}}) },
		"entry negative release":          func() { EncodeStakingEntry(StakingEntry{Stake: 9, Locks: []Lock{{Amount: 1, Release: -1}}}) },
		"entry negative initBlock":        func() { EncodeStakingEntry(StakingEntry{Stake: 9, Locks: []Lock{{Amount: 1, InitBlock: -1}}}) },
		"pool negative":                   func() { EncodePool(Pool{CoinPool: -1}) },
		"totals negative":                 func() { EncodeSupplyTotals(SupplyTotals{Rewards: -1}) },
		"counters negative":               func() { EncodeCounters(Counters{Sent: -1}) },
		"shares negative":                 func() { EncodeShares(-1) },
		"entry stake 0 accPaid":           func() { EncodeStakingEntry(StakingEntry{Rewards: 1, AccPaid: U128{Lo: 1}}) },
		"entry lock amount 0":             func() { EncodeStakingEntry(StakingEntry{Stake: 1, Locks: []Lock{{}}}) },
		"entry 38 deposits":               func() { EncodeStakingEntry(StakingEntry{Stake: 1, Deposits: many}) },
		"delegated schedule order":        func() { EncodeDelegated(Delegated{Schedule: []HeightAmount{{2, 1}, {1, 1}}}) },
		"breaks unsorted":                 func() { EncodeSchemeBreaks([]int64{3, 2}) },
		"account 256 signers":             func() { EncodeAccount(Account{MultiSignNumber: 1, MultiSignAddresses: signers}) },
	} {
		func() {
			defer func() {
				r := recover()
				bug, ok := r.(EncodeBug)
				if !ok {
					t.Errorf("%s: recovered %#v, want an EncodeBug", name, r)
					return
				}
				if bug.Record == "" || bug.Err == nil || !strings.Contains(bug.Error(), bug.Record) ||
					errors.Unwrap(bug) != bug.Err {
					t.Errorf("%s: EncodeBug %+v", name, bug)
				}
			}()
			f()
		}()
	}
}

// TestMaxMaturityItemsIsWindowPlusOne pins the derivation of the list bound
// (design 4.2: the heights h-W..h of the last cut).
func TestMaxMaturityItemsIsWindowPlusOne(t *testing.T) {
	if maxMaturityItems != int(common.MinNumberOfBlocksInStake)+1 || maxMaturityItems != 37 {
		t.Fatalf("maxMaturityItems %d, W %d", maxMaturityItems, common.MinNumberOfBlocksInStake)
	}
}

func TestRecordSizes(t *testing.T) {
	sizes := []struct {
		name string
		b    []byte
		want int
	}{
		{"plain account", EncodeAccount(Account{Balance: 1}), 9},
		{"bind", EncodeRecoveryBind(RecoveryBind{Height: 1}), 40 + common.AddressLength},
		{"delegated empty schedule", EncodeDelegated(Delegated{Total: 1}), 110 + 2*common.AddressLength},
		{"pool", EncodePool(Pool{CoinPool: 1}), 24},
		{"share", EncodeShares(1), 8},
		{"totals", EncodeSupplyTotals(SupplyTotals{Staked: 1}), 24},
		{"counters", EncodeCounters(Counters{Sent: 1}), 24},
		{"entry", EncodeStakingEntry(StakingEntry{Stake: 1}), 55},
		{"breaks of 3", EncodeSchemeBreaks([]int64{1, 2, 3}), 4 + 24},
	}
	full := make([]HeightAmount, maxMaturityItems)
	for i := range full {
		full[i] = HeightAmount{Height: int64(i + 1), Amount: 1}
	}
	sizes = append(sizes, struct {
		name string
		b    []byte
		want int
	}{"delegated 37 items", EncodeDelegated(Delegated{Total: 1, Schedule: full}), 110 + 2*common.AddressLength + 37*16})
	for locks := 0; locks <= 3; locks++ {
		for dep := 0; dep <= 37; dep += 37 {
			e := StakingEntry{Stake: 1, Deposits: full[:dep]}
			if dep == 0 {
				e.Deposits = nil
			}
			for i := 0; i < locks; i++ {
				e.Locks = append(e.Locks, Lock{Amount: 1})
			}
			sizes = append(sizes, struct {
				name string
				b    []byte
				want int
			}{"entry", EncodeStakingEntry(e), 55 + (25+common.AddressLength)*locks + 16*dep})
		}
	}
	// Account groups: policy 10 + 20n, recovery 20, spare 20, pending pair 48,
	// pending policy 18 + 20n.
	acc := Account{Balance: 1, TransactionDelay: 1, MultiSignAddresses: make([][common.AddressLength]byte, 2),
		RecoveryCommit: [common.AddressLength]byte{1}, SpareCommit: [common.AddressLength]byte{1}, RecoveryPendingCommit: [common.AddressLength]byte{1},
		PendingTransactionDelay: 1, PendingMultiSignAddresses: make([][common.AddressLength]byte, 3)}
	sizes = append(sizes, struct {
		name string
		b    []byte
		want int
	}{"account all groups", EncodeAccount(acc), 9 + 10 + 8 + 18 + 9*common.AddressLength})
	for _, s := range sizes {
		if len(s.b) != s.want {
			t.Errorf("%s: %d bytes, want %d", s.name, len(s.b), s.want)
		}
	}
}

func TestKeyBuildersAreInjectiveAndSorted(t *testing.T) {
	lengths := map[string]int{
		"delegated":  len(KeyDelegated(1)),
		"entry":      len(KeyStakingEntry(1, [common.AddressLength]byte{})),
		"share":      len(KeyDexShare([common.AddressLength]byte{}, [common.AddressLength]byte{})),
		"policyDue":  len(KeyPolicyDue(1, [common.AddressLength]byte{})),
		"bindExpiry": len(KeyBindExpiry(1, [32]byte{})),
		"youngLock":  len(KeyYoungLock(1, 1, [common.AddressLength]byte{})),
		"candidate":  len(KeyOperatorCandidate(1, 1, 1, [common.AddressLength]byte{})),
		"pacing":     len(KeyPacingExpiry(1, 1, [common.AddressLength]byte{})),
	}
	want := map[string]int{"delegated": 1, "entry": 1 + common.AddressLength, "share": 2 * common.AddressLength, "policyDue": 8 + common.AddressLength, "bindExpiry": 40,
		"youngLock": 9 + common.AddressLength, "candidate": 17 + common.AddressLength, "pacing": 9 + common.AddressLength}
	if !reflect.DeepEqual(lengths, want) {
		t.Fatalf("key lengths %v, want %v", lengths, want)
	}
	if !bytes.Equal(KeyDelegated(255), []byte{255}) || !bytes.Equal(IndexValue(), []byte{1}) {
		t.Fatal("KeyDelegated(255) or IndexValue")
	}
	iv := IndexValue()
	iv[0] = 9
	if IndexValue()[0] != 1 {
		t.Fatal("IndexValue is shared and mutable")
	}
	if k := KeyStakingEntry(7, [common.AddressLength]byte{1, 2}); k[0] != 7 || k[1] != 1 || k[2] != 2 {
		t.Fatalf("KeyStakingEntry layout %x", k)
	}
	if k := KeyDexShare([common.AddressLength]byte{1}, [common.AddressLength]byte{2}); k[0] != 1 || k[common.AddressLength] != 2 {
		t.Fatalf("KeyDexShare layout %x", k)
	}
	if k := KeyOperatorCandidate(3, 0, 1, [common.AddressLength]byte{}); k[0] != 3 ||
		binary.BigEndian.Uint64(k[1:9]) != math.MaxInt64 || binary.BigEndian.Uint64(k[9:17]) != 1 {
		t.Fatalf("KeyOperatorCandidate layout %x", k)
	}

	r := rand.New(rand.NewSource(3033))
	type cand struct {
		stake, since int64
		staker       [common.AddressLength]byte
	}
	var cs []cand
	for i := 0; i < 100; i++ {
		c := cand{stake: r.Int63n(5), since: r.Int63n(5), staker: [common.AddressLength]byte{byte(r.Intn(3))}}
		if i%10 == 0 {
			c.stake = math.MaxInt64 - r.Int63n(2)
		}
		cs = append(cs, c)
	}
	sort.Slice(cs, func(i, j int) bool {
		return bytes.Compare(KeyOperatorCandidate(9, cs[i].stake, cs[i].since, cs[i].staker),
			KeyOperatorCandidate(9, cs[j].stake, cs[j].since, cs[j].staker)) < 0
	})
	for i := 1; i < len(cs); i++ {
		a, b := cs[i-1], cs[i]
		ok := a.stake > b.stake || (a.stake == b.stake && (a.since < b.since ||
			(a.since == b.since && bytes.Compare(a.staker[:], b.staker[:]) <= 0)))
		if !ok {
			t.Fatalf("candidate order: %+v before %+v", a, b)
		}
	}

	heightKeys := map[string]func(h int64, x byte) []byte{
		"policyDue":  func(h int64, x byte) []byte { return KeyPolicyDue(h, [common.AddressLength]byte{x}) },
		"bindExpiry": func(h int64, x byte) []byte { return KeyBindExpiry(h, [32]byte{x}) },
		"youngLock":  func(h int64, x byte) []byte { return KeyYoungLock(h, int(x%255)+1, [common.AddressLength]byte{x}) },
		"pacing":     func(h int64, x byte) []byte { return KeyPacingExpiry(h, int(x%255)+1, [common.AddressLength]byte{x}) },
	}
	for name, f := range heightKeys {
		for i := 0; i < 200; i++ {
			h1, h2 := r.Int63n(1<<40), r.Int63n(1<<40)
			if i%7 == 0 {
				h1, h2 = 255, 256 // a carry between bytes
			}
			if h1 == h2 {
				continue
			}
			k1, k2 := f(h1, byte(r.Intn(256))), f(h2, byte(r.Intn(255)))
			if (h1 < h2) != (bytes.Compare(k1, k2) < 0) {
				t.Fatalf("%s: height %d vs %d sorts the other way", name, h1, h2)
			}
		}
	}

	// Injective: distinct arguments, distinct keys.
	seen := map[string]string{}
	add := func(what string, k []byte) {
		if prev, dup := seen[string(k)]; dup && prev != what {
			t.Fatalf("key %x for %s and %s", k, prev, what)
		}
		seen[string(k)] = what
	}
	for n := 1; n <= 255; n++ {
		add("d"+string(rune(n)), append([]byte("d"), KeyDelegated(n)...))
		for s := 0; s < 3; s++ {
			st := [common.AddressLength]byte{byte(s)}
			add("e"+string(rune(n))+string(rune(s)), append([]byte("e"), KeyStakingEntry(n, st)...))
			add("c"+string(rune(n))+string(rune(s)), append([]byte("c"), KeyOperatorCandidate(n, int64(s), int64(n), st)...))
			add("p"+string(rune(n))+string(rune(s)), append([]byte("p"), KeyPacingExpiry(int64(s), n, st)...))
			add("y"+string(rune(n))+string(rune(s)), append([]byte("y"), KeyYoungLock(int64(s), n, st)...))
		}
	}
}

// TestKeyBuildersRefuseOutOfRange: an id outside 1..255 or a negative number
// in a big-endian index field is a caller bug (it would sort wrongly).
func TestKeyBuildersRefuseOutOfRange(t *testing.T) {
	for name, f := range map[string]func(){
		"delegated 0":        func() { KeyDelegated(0) },
		"delegated 256":      func() { KeyDelegated(256) },
		"entry 0":            func() { KeyStakingEntry(0, [common.AddressLength]byte{}) },
		"policy negative":    func() { KeyPolicyDue(-1, [common.AddressLength]byte{}) },
		"bind negative":      func() { KeyBindExpiry(-1, [32]byte{}) },
		"young negative":     func() { KeyYoungLock(-1, 1, [common.AddressLength]byte{}) },
		"candidate negative": func() { KeyOperatorCandidate(1, -1, 0, [common.AddressLength]byte{}) },
		"candidate since":    func() { KeyOperatorCandidate(1, 0, -1, [common.AddressLength]byte{}) },
		"pacing id 300":      func() { KeyPacingExpiry(1, 300, [common.AddressLength]byte{}) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			f()
		}()
	}
}

func TestNativeTypeNames(t *testing.T) {
	names := NativeTypeNames()
	want := map[byte]string{TypeAccount: "account", TypeRecoveryBind: "recovery-bind", TypeDelegated: "delegated-account",
		TypeStakingEntry: "staking-entry", TypeDexPool: "dex-pool", TypeDexShare: "dex-share",
		TypeSupplyTotals: "supply-totals", TypeSchemeBreaks: "scheme-breaks"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("NativeTypeNames %v", names)
	}
	committed := []byte{TypeAccount, TypeRecoveryBind, TypeDelegated, TypeStakingEntry, TypeDexPool, TypeDexShare, TypeSupplyTotals, TypeSchemeBreaks}
	for i, typ := range committed {
		if typ != byte(i+1) {
			t.Errorf("committed type %d is %#x", i, typ)
		}
	}
	for _, typ := range []byte{TypeHistoryCounters, TypePolicyDueIndex, TypeBindExpiryIndex, TypeYoungLockIndex, TypeOperatorCandidateIndex, TypePacingExpiryIndex} {
		if typ < 0x40 {
			t.Errorf("local type %#x in the committed range", typ)
		}
		if _, ok := names[typ]; ok {
			t.Errorf("local type %#x named as committed", typ)
		}
	}
	if TypeHistoryCounters != 0x40 || TypePolicyDueIndex != 0x80 || TypePacingExpiryIndex != 0x84 ||
		TypeBindExpiryIndex != 0x81 || TypeYoungLockIndex != 0x82 || TypeOperatorCandidateIndex != 0x83 {
		t.Error("local type bytes")
	}
}

// TestRaiseStorageFault: account raises the store's fault type.
func TestRaiseStorageFault(t *testing.T) {
	defer func() {
		r := recover()
		se, ok := r.(interface{ Unwrap() error })
		if !ok || !strings.Contains(se.Unwrap().Error(), "disk") {
			t.Fatalf("recovered %#v", r)
		}
	}()
	raiseStorageFault(errDiskForTest)
}

var errDiskForTest = &diskErr{}

type diskErr struct{}

func (*diskErr) Error() string { return "disk gone" }

// FuzzNativeDecoders: no decoder panics or allocates from an unchecked
// count, and whatever decodes re-encodes to the same bytes.
func FuzzNativeDecoders(f *testing.F) {
	r := rand.New(rand.NewSource(3))
	for i := 0; i < 20; i++ {
		f.Add(byte(0), EncodeAccount(randAccount(r)))
		f.Add(byte(1), EncodeRecoveryBind(randBind(r)))
		f.Add(byte(2), EncodeDelegated(randDelegated(r)))
		f.Add(byte(3), EncodeStakingEntry(randStakingEntry(r)))
		f.Add(byte(4), EncodePool(randPool(r)))
		f.Add(byte(5), EncodeShares(randPos(r)))
		f.Add(byte(6), EncodeSupplyTotals(randTotals(r)))
		f.Add(byte(7), EncodeSchemeBreaks(randBreaks(r)))
		f.Add(byte(8), EncodeCounters(randCounters(r)))
	}
	f.Fuzz(func(t *testing.T, which byte, b []byte) {
		var re []byte
		var err error
		switch which % 9 {
		case 0:
			var v Account
			if v, err = DecodeAccount([common.AddressLength]byte{}, b); err == nil {
				re = EncodeAccount(v)
			}
		case 1:
			var v RecoveryBind
			if v, err = DecodeRecoveryBind(b); err == nil {
				re = EncodeRecoveryBind(v)
			}
		case 2:
			var v Delegated
			if v, err = DecodeDelegated(b); err == nil {
				re = EncodeDelegated(v)
			}
		case 3:
			var v StakingEntry
			if v, err = DecodeStakingEntry([common.AddressLength]byte{}, b); err == nil {
				re = EncodeStakingEntry(v)
			}
		case 4:
			var v Pool
			if v, err = DecodePool(b); err == nil {
				re = EncodePool(v)
			}
		case 5:
			var v int64
			if v, err = DecodeShares(b); err == nil {
				re = EncodeShares(v)
			}
		case 6:
			var v SupplyTotals
			if v, err = DecodeSupplyTotals(b); err == nil {
				re = EncodeSupplyTotals(v)
			}
		case 7:
			var v []int64
			if v, err = DecodeSchemeBreaks(b); err == nil {
				re = EncodeSchemeBreaks(v)
			}
		case 8:
			var v Counters
			if v, err = DecodeCounters(b); err == nil {
				re = EncodeCounters(v)
			}
		}
		if err == nil && !bytes.Equal(re, b) {
			t.Fatalf("type %d: %x decodes but re-encodes to %x", which%9, b, re)
		}
	})
}
