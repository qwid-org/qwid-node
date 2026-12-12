package transactionsPool

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// NETWORK-02 (rest): each producing delegated account may hold one batch
// of maximal blocks' run bodies, and nothing bounds their sum: 128 accounts
// hold 128 batches. The shared run tally holds at most three batches.
func TestRunBodiesTotalCeiling(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	first := storableCopy(1, 1)
	size := len(first.GetBytes())
	withRunPayerBytes(t, size)
	stored := 0
	for id := 1; id <= account.MaxActiveStakingNodes; id++ {
		if ok, _ := storeRun(t, storableCopy(byte(id), 1), []int{id}, false); ok {
			stored++
		}
	}
	if ceiling := 3 * RunPayerBytes(); PoolsTx.runTotal > ceiling {
		t.Fatalf("%d accounts stored %d run bodies of one account's budget each (%d bytes), want at most %d bytes",
			account.MaxActiveStakingNodes, stored, PoolsTx.runTotal, ceiling)
	}
}

// NETWORK-02 (rest): the run's provisional marks are one share for every
// account, so one account's provisional bodies refuse another's. Each
// account holds at most one share; the share of every account together is
// larger.
func TestProvisionalRunShareIsPerAccount(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	withRunShare(t, 2)
	for i, marker := range []byte{0x91, 0x92} {
		if stored, full := storeRun(t, storableCopy(marker, 1), []int{3}, false); !stored {
			t.Fatalf("account 3's provisional body %d: stored %v full %v", i+1, stored, full)
		}
	}
	if stored, full := storeRun(t, storableCopy(0x93, 1), []int{5}, false); !stored {
		t.Fatalf("account 3's provisional run bodies refused account 5's: stored %v full %v", stored, full)
	}
	if stored, full := storeRun(t, storableCopy(0x94, 1), []int{3}, false); stored || !full {
		t.Fatalf("account 3's third provisional body past its share: stored %v full %v, want full", stored, full)
	}
}

// The floor of the run's bytes: three accounts fill the shared part with one
// batch each; a fourth account's body is refused, while one batch listed by
// a configured server's run is still stored, and nothing past it.
func TestRunBytesFloorForConfiguredServer(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	probe := storableCopy(1, 1)
	withRunPayerBytes(t, 2*len(probe.GetBytes()))
	marker := byte(0x40)
	next := func() transactionsDefinition.Transaction { marker++; return storableCopy(marker, 1) }
	for id := 1; id <= runSharedBatches; id++ {
		for i := 0; i < 2; i++ {
			if stored, full := storeRun(t, next(), []int{id}, true); !stored {
				t.Fatalf("account %d's body %d within the shared part: stored %v full %v", id, i+1, stored, full)
			}
		}
	}
	if stored, full := storeRun(t, next(), []int{4}, true); stored || !full {
		t.Fatalf("a fourth account past the shared part: stored %v full %v, want full", stored, full)
	}
	if !PoolsTx.RunRoomShort(false) || PoolsTx.RunRoomShort(true) {
		t.Fatalf("shared part full: RunRoomShort %v, with the floor %v - want true, false", PoolsTx.RunRoomShort(false), PoolsTx.RunRoomShort(true))
	}
	for i := 0; i < 2; i++ {
		if stored, full := storeRunFloor(t, next(), []int{9}, true, true); !stored {
			t.Fatalf("a configured server's batch, body %d: stored %v full %v - the floor did not hold", i+1, stored, full)
		}
	}
	if stored, full := storeRunFloor(t, next(), []int{10}, true, true); stored || !full {
		t.Fatalf("past the floor: stored %v full %v, want full", stored, full)
	}
	if got, want := PoolsTx.runTotal, runTotalBytes(); got != want {
		t.Fatalf("run total %d, want the whole bound %d", got, want)
	}
	if !PoolsTx.RunRoomShort(true) {
		t.Fatal("whole bound full: RunRoomShort(true) false")
	}
	// The fallback tally is its own: a full run takes nothing from it.
	f := next()
	if stored, _, err := PoolsTx.StoreFallbackBody(f, []FallbackPayer{{Payer: 9, Slot: [4]byte{1}}}, ProvisionalOrigin{FromSlot: true, SourceIP: [4]byte{1}}, true, 10, time.Now()); !stored || err != nil {
		t.Fatalf("a fallback body with the run full: stored %v err %v", stored, err)
	}
	if got, want := PoolsTx.fallbackTotal, len(f.GetBytes()); got != want || PoolsTx.runTotal != runTotalBytes() {
		t.Fatalf("fallback total %d (want %d), run total %d (want %d unchanged)", got, want, PoolsTx.runTotal, runTotalBytes())
	}
}

// The floor of the run's provisional marks, as of its bytes.
func TestRunMarksFloorForConfiguredServer(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	withRunShare(t, 2)
	marker := byte(0x60)
	next := func() transactionsDefinition.Transaction { marker++; return storableCopy(marker, 1) }
	for id := 1; id <= runSharedBatches; id++ {
		for i := 0; i < 2; i++ {
			if stored, full := storeRun(t, next(), []int{id}, false); !stored {
				t.Fatalf("account %d's provisional body %d within the shared part: stored %v full %v", id, i+1, stored, full)
			}
		}
	}
	if stored, full := storeRun(t, next(), []int{4}, false); stored || !full {
		t.Fatalf("a fourth account past the shared marks: stored %v full %v, want full", stored, full)
	}
	for i := 0; i < 2; i++ {
		if stored, full := storeRunFloor(t, next(), []int{9}, true, false); !stored {
			t.Fatalf("a configured server's provisional body %d: stored %v full %v - the floor did not hold", i+1, stored, full)
		}
	}
	if stored, full := storeRunFloor(t, next(), []int{10}, true, false); stored || !full {
		t.Fatalf("past the marks' floor: stored %v full %v, want full", stored, full)
	}
	if run, _ := PoolsTx.ProvisionalShares(); run != (runSharedBatches+1)*2 {
		t.Fatalf("%d run marks, want %d", run, (runSharedBatches+1)*2)
	}
}

// A body two run headers list is charged to the first listing account with
// room for it - in bytes and, for a provisional body, in marks: another
// listing account's full share of marks does not refuse it.
func TestProvisionalRunBodyTakesNextListingAccount(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	withRunShare(t, 2)
	for _, marker := range []byte{0xA1, 0xA2} {
		if stored, full := storeRun(t, storableCopy(marker, 1), []int{3}, false); !stored {
			t.Fatalf("fixture: stored %v full %v", stored, full)
		}
	}
	both := storableCopy(0xA3, 1)
	if stored, full := storeRun(t, both, []int{3, 5}, false); !stored {
		t.Fatalf("a body listed by accounts 3 and 5, 3's marks full: stored %v full %v", stored, full)
	}
	if got, want := PoolsTx.RunCharged(5), len(both.GetBytes()); got != want {
		t.Fatalf("account 5 is charged %d bytes, want %d", got, want)
	}
	PoolsTx.rwmutex.RLock()
	marks3, marks5 := PoolsTx.provisionalRunByPayer[3], PoolsTx.provisionalRunByPayer[5]
	PoolsTx.rwmutex.RUnlock()
	if marks3 != 2 || marks5 != 1 {
		t.Fatalf("marks: account 3 %d, account 5 %d; want 2 and 1", marks3, marks5)
	}
}

// wantRunMarksCounted checks that the per-account counts of the run's marks
// add up to the run's marks, with no account left at zero.
func wantRunMarksCounted(t *testing.T) {
	t.Helper()
	run, _ := PoolsTx.ProvisionalShares()
	PoolsTx.rwmutex.RLock()
	defer PoolsTx.rwmutex.RUnlock()
	sum := 0
	for id, n := range PoolsTx.provisionalRunByPayer {
		if n <= 0 {
			t.Fatalf("account %d holds %d run marks", id, n)
		}
		sum += n
	}
	if sum != run {
		t.Fatalf("the accounts' run marks add up to %d, the run holds %d", sum, run)
	}
}
