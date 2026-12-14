package account

// Stage 3F Task 4 (design 7.1, ruling R8): scheme breaks without a walk. The
// oracle is today's eager maintenance on the account map -
// VoidPendingRecoveryCommits and VoidPendingPolicies in a break block,
// PromoteDuePolicies otherwise - run block by block; the lazy side stores
// the accounts as the operations leave them, keeps the list of break
// heights and normalises on every read (NormaliseAccount) and before every
// commitment or policy operation (N2). At every compared height both sides
// must show the same policy in force, the same pending policy and the same
// effective recovery and spare commitments.

import (
	"math/rand"
	"reflect"
	"sort"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

func TestVoidedByBreakBoundaries(t *testing.T) {
	M := common.RecoveryCommitMaturityBlocks
	tp := int64(1000)
	for _, c := range []struct {
		b    int64
		want bool
	}{{tp - 1, false}, {tp, true}, {tp + 1, true}, {tp + M - 2, true}, {tp + M - 1, true}, {tp + M, false}} {
		if got := VoidedByBreak(tp, []int64{c.b}); got != c.want {
			t.Errorf("break at t%+d: voided %v, want %v", c.b-tp, got, c.want)
		}
	}
	if VoidedByBreak(tp, nil) || VoidedByBreak(tp, []int64{1, 2, tp - 1, tp + M, tp + 2*M}) {
		t.Error("a list without a break in the interval voids")
	}
	if !VoidedByBreak(tp, []int64{1, tp - 1, tp + M - 1, tp + 2*M}) {
		t.Error("a break inside the interval among others does not void")
	}
}

// pendingSnapshot is what the readers see of an account at a height.
type pendingSnapshot struct {
	Delay, PendingDelay       int64
	Number, PendingNumber     uint8
	Signers, PendingSigners   [][common.AddressLength]byte
	PolicyPendingHeight       int64
	Recovery, Spare           [common.AddressLength]byte
	HasPendingPolicy, HasComm bool
}

func snapshotOf(a Account, h int64) pendingSnapshot {
	s := pendingSnapshot{Delay: a.TransactionDelay, PendingDelay: a.PendingTransactionDelay, Number: a.MultiSignNumber,
		PendingNumber: a.PendingMultiSignNumber, PolicyPendingHeight: a.PolicyPendingHeight,
		Recovery: a.EffectiveRecoveryCommit(h), Spare: a.EffectiveSpareCommit(h), HasPendingPolicy: a.HasPendingPolicy(),
		HasComm: a.HasCommitments()}
	if len(a.MultiSignAddresses) > 0 {
		s.Signers = a.MultiSignAddresses
	}
	if len(a.PendingMultiSignAddresses) > 0 {
		s.PendingSigners = a.PendingMultiSignAddresses
	}
	return s
}

type breakEvent struct {
	h    int64
	addr int // -1: a break
	op   int
	a, b [common.AddressLength]byte
	n    uint8
	sent int64 // op 6: the height the held commitment change was sent at
}

func breakAddr(run, i int) [common.AddressLength]byte {
	var a [common.AddressLength]byte
	a[0], a[1], a[2] = 0x5b, byte(run), byte(i)
	return a
}

func commitOf(r *rand.Rand) (c [common.AddressLength]byte) {
	r.Read(c[:])
	return c
}

// lazyOp applies one commitment or policy operation to the normalised
// stored account (N2), as the 3F setters will.
func lazyOp(acc Account, ev breakEvent) Account {
	switch ev.op {
	case 0: // a commitment registration (change, or opening when the identity has none)
		acc.SetCommitments(ev.a, ev.b, ev.h, ev.n == 1)
	case 1: // an opening with a pending recovery commitment
		acc.SetOpeningSpare(common.Address{ByteValue: ev.a})
		acc.SetCommitments(ev.a, ev.b, ev.h, false)
	case 2: // a reveal consuming the recovery commitment
		acc.ConsumeRecoveryCommit(ev.a)
	case 3: // a policy transaction
		if PolicyShapeRefusal(int64(ev.n), 0, nil) == nil && !acc.PolicyInForce() {
			acc.PendingTransactionDelay, acc.PendingMultiSignNumber = int64(ev.n), 0
			acc.PendingMultiSignAddresses = nil
			acc.PolicyPendingHeight = ev.h
		}
	case 4: // a multisig policy transaction
		signers := [][common.AddressLength]byte{ev.a, ev.b}
		if !acc.PolicyInForce() {
			acc.PendingTransactionDelay, acc.PendingMultiSignNumber = 0, 1+ev.n%2
			acc.PendingMultiSignAddresses = signers
			acc.PolicyPendingHeight = ev.h
		}
	case 5: // the policy cancel
		if acc.HasPendingPolicy() {
			acc.clearPendingPolicy()
		}
	case 6: // a commitment change held by an escrow/multisig pool, settled now
		acc.SetCommitments(ev.a, ev.b, ev.h, false)
	}
	return acc
}

// eagerOp applies the same operation through today's functions.
func eagerOp(t *testing.T, addr [common.AddressLength]byte, ev breakEvent) {
	defer TakeWriterForTest()()

	t.Helper()
	switch ev.op {
	case 0:
		if err := SetAccountCommitments(addr, ev.a, ev.b, ev.h, ev.n == 1); err != nil {
			t.Fatal(err)
		}
	case 1:
		if err := OpenAccountCommitments(addr, ev.a, ev.b, ev.h); err != nil {
			t.Fatal(err)
		}
	case 2:
		if err := ConsumeAccountRecoveryCommit(addr, ev.a, ev.h); err != nil {
			t.Fatal(err)
		}
	case 3:
		_ = SetPendingPolicy(addr, int64(ev.n), 0, nil, ev.h)
	case 4:
		_ = SetPendingPolicy(addr, 0, 1+ev.n%2, [][common.AddressLength]byte{ev.a, ev.b}, ev.h)
	case 5:
		CancelPendingPolicy(addr, ev.h)
	case 6: // settleCommitment: SetAccountCommitments at the settlement height
		if err := SetAccountCommitments(addr, ev.a, ev.b, ev.h, false); err != nil {
			t.Fatal(err)
		}
	}
}

// runBreakScenario: accounts with pending groups set at random heights,
// breaks at random heights and at every boundary of one chosen pending
// group, both sides compared at every boundary height of every group and of
// every break.
func runBreakScenario(t *testing.T, run int, r *rand.Rand, nAccounts int, useBreakRecord bool) {
	defer TakeWriterForTest()()

	M := common.RecoveryCommitMaturityBlocks
	addrs := make([][common.AddressLength]byte, nAccounts)
	for i := range addrs {
		addrs[i] = breakAddr(run, i)
	}
	ResetStateForTest()
	for _, a := range addrs {
		SetAccountForTest(Account{Address: a, Balance: 1})
	}
	stored := map[[common.AddressLength]byte]Account{}
	for _, a := range addrs {
		stored[a] = Account{Address: a, Balance: 1}
	}

	// events: operations in [1, 3M], breaks: random plus a boundary of a
	// chosen operation (t-1, t, t+M-2, t+M-1, t+M)
	var evs []breakEvent
	for i, a := range addrs {
		_ = a
		for k := 1 + r.Intn(3); k > 0; k-- {
			ev := breakEvent{h: 1 + r.Int63n(3*M), addr: i, op: r.Intn(7), a: commitOf(r), b: commitOf(r),
				n: uint8(1 + r.Intn(200))}
			if ev.op == 6 { // held for the account's delay (escrow) or until approved (multisig)
				ev.sent = max(1, ev.h-1-r.Int63n(M))
			}
			evs = append(evs, ev)
		}
	}
	chosen := evs[r.Intn(len(evs))].h
	offsets := []int64{-1, 0, M - 2, M - 1, M, M + 1}
	breakSet := map[int64]bool{}
	breakSet[chosen+offsets[r.Intn(len(offsets))]] = true
	for k := r.Intn(3); k > 0; k-- {
		breakSet[1+r.Int63n(4*M)] = true
	}
	for b := range breakSet {
		if b >= 1 {
			evs = append(evs, breakEvent{h: b, addr: -1})
		}
	}
	// operations of a height first, then its break (end of block)
	sort.SliceStable(evs, func(i, j int) bool {
		if evs[i].h != evs[j].h {
			return evs[i].h < evs[j].h
		}
		return evs[i].addr >= 0 && evs[j].addr < 0
	})
	// heights to compare: around every event and every group boundary
	cmp := map[int64]bool{}
	for _, ev := range evs {
		for _, o := range offsets {
			for _, d := range []int64{-1, 0, 1} {
				if h := ev.h + o + d; h >= 1 {
					cmp[h] = true
				}
			}
		}
	}
	var events []int64
	for _, ev := range evs {
		events = append(events, ev.h)
	}
	for h := range cmp {
		events = append(events, h)
	}
	sort.Slice(events, func(i, j int) bool { return events[i] < events[j] })

	var breaks []int64
	done := int64(0) // every block up to done has run its end-of-block step
	ei := 0
	// catchUp runs the end-of-block steps of blocks (done, h] that hold no
	// event: PromoteDuePolicies on both sides (equivalent to once at h,
	// since the promotion of one account does not depend on another's).
	catchUp := func(h int64) {
		defer TakeWriterForTest()()

		if h <= done {
			return
		}
		PromoteDuePolicies(h)
		for a, s := range stored {
			n := NormaliseAccount(s, breaks, h)
			if n.HasPendingPolicy() && policyDue(n, h) {
				n.promotePendingPolicy()
				stored[a] = n
			} else if s.HasPendingPolicy() && !n.HasPendingPolicy() && s.PolicyPendingHeight+M-1 <= h {
				stored[a] = n // a voided policy's due block cleans it (7.2)
			}
		}
		done = h
	}
	compare := func(h int64, where string) {
		for _, a := range addrs {
			eager := snapshotOf(GetAccount(a, 0), h+1)
			lazy := snapshotOf(NormaliseAccount(stored[a], breaks, h+1), h+1)
			if !reflect.DeepEqual(eager, lazy) {
				t.Fatalf("run %d, %s after block %d (breaks %v): account %x\n eager %+v\n lazy  %+v\n stored %+v",
					run, where, h, breaks, a[:3], eager, lazy, stored[a])
			}
		}
	}
	for _, h := range events {
		if h > done {
			catchUp(h - 1)
		}
		for ei < len(evs) && evs[ei].h == h {
			ev := evs[ei]
			ei++
			if ev.addr < 0 {
				// end of a break block: the break is recorded first (2.5 6a),
				// then today's walks instead of PromoteDuePolicies
				breaks = append(breaks, h)
				if useBreakRecord {
					RecordSchemeBreak(h)
					PromoteDuePolicies(h)
				} else {
					VoidPendingPolicies(h)
					VoidPendingRecoveryCommits(h)
				}
				for a, s := range stored {
					n := NormaliseAccount(s, breaks, h)
					if s.HasPendingPolicy() && !n.HasPendingPolicy() && s.PolicyPendingHeight+M-1 <= h {
						stored[a] = n
					}
				}
				done = h
				continue
			}
			a := addrs[ev.addr]
			if ev.op == 1 {
				// an opening needs an identity without commitments as of
				// the parent (OpensAccount): never applied otherwise
				has := GetAccount(a, 0).HasCommitments()
				if has != NormaliseAccount(stored[a], breaks, h).HasCommitments() {
					t.Fatalf("run %d: HasCommitments differs at %d", run, h)
				}
				if has {
					continue
				}
			}
			if ev.op == 6 {
				// a break while it was held voided it in the pool on both
				// sides (P-04, voidHeldCommitmentRegistrations): no settlement
				voided := false
				for _, b := range breaks {
					voided = voided || (ev.sent <= b && b < h)
				}
				if voided {
					continue
				}
			}
			if err := AddBalance(a, 1); err != nil {
				t.Fatal(err)
			}
			s := stored[a]
			s.Balance++
			stored[a] = s
			eagerOp(t, a, ev)
			stored[a] = lazyOp(NormaliseAccount(stored[a], breaks, h), ev)
		}
		if h > done {
			catchUp(h)
		}
		compare(h, "compare")
	}
}

func TestLazyBreakVoidEqualsEagerWalk(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	restore := SnapshotStateForTest()
	defer restore()
	for _, useBreakRecord := range []bool{false, true} {
		r := rand.New(rand.NewSource(8))
		total := 0
		for run := 0; total < 500; run++ {
			n := 5 + r.Intn(6)
			runBreakScenario(t, run, r, n, useBreakRecord)
			total += n
		}
	}
}

func TestVoidedPendingNotPromoted(t *testing.T) {
	M := common.RecoveryCommitMaturityBlocks
	tp := int64(500)
	rec, spare := [common.AddressLength]byte{1}, [common.AddressLength]byte{2}
	a := Account{Address: [common.AddressLength]byte{9}, Balance: 1, RecoveryPendingCommit: rec, SparePendingCommit: spare,
		RecoveryPendingHeight: tp, PendingTransactionDelay: 10, PolicyPendingHeight: tp}
	breaks := []int64{tp + M - 1}
	n := NormaliseAccount(a, breaks, tp+M)
	if n.EffectiveRecoveryCommit(tp+M) == rec || n.EffectiveSpareCommit(tp+M) == spare || n.RecoveryCommit == rec ||
		n.HasPendingPolicy() || n.PolicyInForce() {
		t.Fatalf("a voided pending group is in force or pending: %+v", n)
	}
	// without the break it matures (the pair is promoted on read)
	n = NormaliseAccount(a, nil, tp+M)
	if n.RecoveryCommit != rec || n.SpareCommit != spare || n.RecoveryPendingHeight != 0 || !n.HasPendingPolicy() {
		t.Fatalf("an unvoided group: %+v", n)
	}
	// a break after maturity does not void
	n = NormaliseAccount(a, []int64{tp + M}, tp+M+5)
	if n.RecoveryCommit != rec || !n.HasPendingPolicy() {
		t.Fatalf("a break after maturity voided: %+v", n)
	}
	// NormaliseAccount does not change its input
	if a.RecoveryPendingCommit != rec || a.PendingTransactionDelay != 10 {
		t.Fatal("input changed")
	}
}
