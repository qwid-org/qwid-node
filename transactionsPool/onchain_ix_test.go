package transactionsPool

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// R2-COORD-01: a persisted escrow entry reloads only when a block of OUR
// chain carried it - its inclusion mark IX - not merely when its body is in
// the TT archive, which a rewind keeps.
func TestPersistedHeldEntryNeedsInclusion(t *testing.T) {
	logger.InitLogger()
	defer withInMemoryDB(t)()
	saved := PoolTxEscrow
	defer func() { PoolTxEscrow = saved }()

	tx := buildEscrowTx(31)
	h := tx.GetHash().GetBytes()
	if err := tx.StoreToDBPoolTx(common.EscrowPoolDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	if err := tx.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	reload := func() bool {
		t.Helper()
		PoolTxEscrow = NewTransactionPool(common.MaxTransactionInPool, 1)
		if err := LoadEscrowPoolFromDB(); err != nil {
			t.Fatal(err)
		}
		return PoolTxEscrow.HasTransaction(h)
	}
	if reload() {
		t.Error("R2-COORD-01: an escrow entry whose block is not on our chain (TT body, no IX) was reloaded")
	}
	if !transactionsDefinition.CheckFromDBPoolTx(common.EscrowPoolDBPrefix[:], h) {
		t.Error("the entry was deleted, want it quarantined")
	}
	MarkTxIncluded(h, 7)
	if !reload() {
		t.Error("an escrow entry with its inclusion mark was not reloaded")
	}
}
