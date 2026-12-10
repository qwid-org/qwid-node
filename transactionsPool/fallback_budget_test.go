package transactionsPool

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

func TestFallbackStorageBudgetAndExpiry(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	tx := pricedTx(73, 1)
	size := len(tx.GetBytes())
	h := [common.HashLength]byte(tx.Hash)
	source := [4]byte{127, 0, 0, 1}
	listing := []FallbackPayer{{Payer: 1, Slot: source}}
	now := time.Now()
	for _, verified := range []bool{false, true} {
		origin := ProvisionalOrigin{FromSlot: true, SourceIP: source}
		store := func() (bool, bool, error) { return PoolsTx.StoreFallbackBody(tx, listing, origin, verified, 10, now) }
		PoolsTx.fallbackByPayer[1] = FallbackPayerBytes() - size + 1
		if stored, full, err := store(); stored || !full || err != nil {
			t.Fatalf("payer budget: %v %v %v", stored, full, err)
		}
		delete(PoolsTx.fallbackByPayer, 1)
		PoolsTx.fallbackTotal = fallbackTotalBytes() - size + 1
		if stored, full, err := store(); stored || !full || err != nil {
			t.Fatalf("global budget: %v %v %v", stored, full, err)
		}
		PoolsTx.fallbackTotal = 0
		if stored, full, err := store(); !stored || full || err != nil {
			t.Fatalf("store: %v %v %v", stored, full, err)
		}
		if PoolsTx.fallbackTotal != size || PoolsTx.fallbackByPayer[1] != size {
			t.Fatal("incorrect stored byte count")
		}
		PoolsTx.RenewSolicitedBodies([]common.Hash{tx.Hash}, now.Add(common.SolicitedBodyWindow/2), false)
		if kept, gone := PoolsTx.sweepReleased(h, now.Add(common.SolicitedBodyWindow)); kept || !gone {
			t.Fatalf("sweep: kept %v, deleted %v", kept, gone)
		}
		if PoolsTx.fallbackTotal != 0 || len(PoolsTx.fallbackByPayer) != 0 {
			t.Fatal("sweep retained the reservation")
		}
	}
}
