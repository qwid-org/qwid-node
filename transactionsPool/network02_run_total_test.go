package transactionsPool

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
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
