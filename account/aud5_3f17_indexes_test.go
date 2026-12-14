package account

import (
	"fmt"
	"github.com/qwid-org/qwid-node/common"
	"math/rand"
	"slices"
	"testing"
)

func TestOperatorCandidateByIndexEqualsWalk(t *testing.T) {
	defer TakeWriterForTest()()

	r := rand.New(rand.NewSource(317))
	for trial := 0; trial < 300; trial++ {
		UseMemStoreForTest()
		f := &liveStaking
		for i := 1; i <= 32; i++ {
			e := StakingEntry{Staker: [common.AddressLength]byte{byte(i)}, Stake: int64(1 + r.Intn(5)), Operational: r.Intn(5) > 0, OperationalSince: int64(r.Intn(3))}
			if trial%3 != 0 && r.Intn(2) == 0 {
				e.Locks = []Lock{{Amount: int64(1 + r.Intn(int(e.Stake))), InitBlock: 70, Sender: [common.AddressLength]byte{99}, Slots: 1}}
			}
			f.putEntry(2, e)
		}
		g := f.group(2)
		want, _ := operatorCandidateOf(&g, 72)
		before := EntryReadsForTest()
		if got := f.candidate(2, 72); got != want {
			t.Fatalf("trial %d selected %x want %x", trial, got, want)
		}
		if trial%3 == 0 && EntryReadsForTest()-before != 1 {
			t.Fatalf("trial %d read %d", trial, EntryReadsForTest()-before)
		}
	}
}

func TestStakingIndexMatchesEntries(t *testing.T) {
	defer TakeWriterForTest()()

	r := rand.New(rand.NewSource(3172000))
	UseMemStoreForTest()
	f := &liveStaking
	for i := 0; i < 2000; i++ {
		n := 1 + r.Intn(3)
		e := StakingEntry{Staker: [common.AddressLength]byte{byte(r.Intn(20))}, LastStakeHeight: int64(r.Intn(50))}
		switch r.Intn(4) {
		case 0:
			e.LastStakeHeight = 0
		case 1:
			e.Rewards = 3
		case 2:
			e.Stake = 200
			e.Operational = r.Intn(2) == 0
			e.OperationalSince = int64(r.Intn(10))
			for j := 0; j < 2; j++ {
				e.Locks = append(e.Locks, Lock{Amount: 4, InitBlock: int64(r.Intn(10)), Slots: byte(r.Intn(4))})
			}
		}
		f.putEntry(n, e)
		if i%100 == 99 {
			BindStore(f.kv)
			ReloadMirrors()
		}
		var want [3][]string
		for key, b := range f.records(TypeStakingEntry, nil) {
			id := int(key[0])
			addr := [common.AddressLength]byte([]byte(key[1:]))
			v := decoded(DecodeStakingEntry(addr, b))
			if v.Stake == 0 && v.Rewards == 0 && v.LastStakeHeight > 0 {
				want[0] = append(want[0], string(KeyPacingExpiry(v.LastStakeHeight, id, addr)))
			}
			if v.Operational {
				want[1] = append(want[1], string(KeyOperatorCandidate(id, v.Stake, v.OperationalSince, addr)))
			}
			for _, l := range v.Locks {
				if l.Slots != 0 {
					want[2] = append(want[2], string(KeyYoungLock(l.InitBlock, id, addr)))
				}
			}
		}
		for j, idx := range []*orderedIndex{&f.pacing, &f.candidates, &f.young} {
			var got []string
			idx.from("", func(k string) bool { got = append(got, k); return true })
			slices.Sort(want[j])
			if !slices.Equal(got, slices.Compact(want[j])) {
				t.Fatalf("step %d index %d", i, j)
			}
		}
	}
}

func TestCleanYoungLockIndexOldestFirst(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	for i := 0; i < 70; i++ {
		liveStaking.putEntry(1, StakingEntry{Staker: [common.AddressLength]byte{byte(i)}, Stake: 1, Locks: []Lock{{Amount: 1, InitBlock: int64(i), Slots: 1}}})
	}
	if got := CleanYoungLockIndex(common.RecoveryCommitMaturityBlocks + 65); got != 64 {
		t.Fatalf("cleaned %d", got)
	}
	var heights []int64
	liveStaking.young.from("", func(k string) bool { heights = append(heights, int64(k[7])); return true })
	if fmt.Sprint(heights) != "[64 65 66 67 68 69]" {
		t.Fatal(heights)
	}
	if got := CleanYoungLockIndex(common.RecoveryCommitMaturityBlocks + 65); got != 2 {
		t.Fatalf("cleaned %d", got)
	}
}

func TestVoidLocksByIndexEqualsWalk(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	r := rand.New(rand.NewSource(31703))
	const h = int64(200000)
	for trial := 0; trial < 30; trial++ {
		ResetStateForTest()
		mask := byte(1 + r.Intn(3))
		var payouts int64
		payer := [common.AddressLength]byte{99}
		for i := 1; i <= 16; i++ {
			addr := [common.AddressLength]byte{byte(i)}
			e := StakingEntry{Staker: addr, Stake: 2000000}
			for j := 0; j < 4; j++ {
				age := common.RecoveryCommitMaturityBlocks + int64(r.Intn(3)) - 1
				sender := addr
				if r.Intn(2) == 0 {
					sender = payer
				}
				e.Locks = append(e.Locks, Lock{Amount: 300000, Release: 1, InitBlock: h - age, Slots: byte(r.Intn(4)), Sender: sender})
			}
			SetStakingEntryForTest(i%3+1, e)
		}
		type expected struct {
			n int
			e StakingEntry
		}
		var states []expected
		for n := 1; n <= 3; n++ {
			for _, e := range ScanStakers(n, [common.AddressLength]byte{}, 1000) {
				var kept []Lock
				for j, l := range e.Locks {
					if l.Slots&mask == 0 || h-l.InitBlock >= common.RecoveryCommitMaturityBlocks {
						kept = append(kept, l)
						continue
					}
					if l.Sender == payer {
						amt := e.LockedRemainder(j, h)
						payouts += amt
						e.Stake -= amt
					}
				}
				e.Locks = kept
				states = append(states, expected{n, e})
			}
		}
		if _, err := VoidLocks(mask, h, 1234); err != nil {
			t.Fatal(err)
		}
		if got := GetBalance(payer); got != payouts {
			t.Fatalf("trial %d credited %d want %d", trial, got, payouts)
		}
		for _, s := range states {
			got := GetStakingEntry(s.n, s.e.Staker)
			if got.Stake != s.e.Stake || !slices.Equal(got.Locks, s.e.Locks) {
				t.Fatalf("trial %d position %x", trial, s.e.Staker)
			}
		}
	}
}

func TestReleasedLocksCleanupBudgetAndNextExpiry(t *testing.T) {
	defer TakeWriterForTest()()
	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	for i := 0; i <= common.LockExpiryCleanupPerBlock; i++ {
		staker := [common.AddressLength]byte{byte(i)}
		SetStakingEntryForTest(1, StakingEntry{Staker: staker, Stake: 4, Locks: []Lock{
			{Amount: 1, Release: 1, InitBlock: 100, Sender: staker},
			{Amount: 3, Release: 1, InitBlock: 100, Sender: staker},
		}})
	}
	CleanReleasedLocks(101)
	last := [common.AddressLength]byte{byte(common.LockExpiryCleanupPerBlock)}
	e := GetStakingEntry(1, last)
	if len(e.Locks) != 2 || e.ActiveLocks(101).Total != 1 {
		t.Fatal("backlog changed available slots")
	}
	CleanReleasedLocks(102)
	if len(GetStakingEntry(1, last).Locks) != 1 {
		t.Fatal("expiry cursor lost during cleanup")
	}
	before := Totals()
	CleanReleasedLocks(103)
	CleanReleasedLocks(104)
	if len(GetStakingEntry(1, last).Locks) != 0 || before != Totals() {
		t.Fatal("cleanup failed or changed supply")
	}
}
