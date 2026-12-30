package transactionsPool

import (
	"fmt"
	"sync/atomic"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Invalid candidates can change local admission policy only. The escrow and
// multisig queues change when their creating or settling block is applied.
func RemoveBadTransactionByHash(hash []byte, height int64, tree *MerkleTree) error {
	PoolsTx.RemoveTransactionByHash(hash)

	// Try to load transaction from pool or confirmed DB before removing
	tx, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], hash)
	if err != nil {
		tx, err = transactionsDefinition.LoadFromDBPoolTx(common.TransactionDBPrefix[:], hash)
	}

	// Store to bad transaction DB so other nodes can still sync it
	if err == nil && len(tx.GetBytes()) > 0 {
		err = tx.StoreToDBPoolTx(common.BadTransactionDBPrefix[:])
		if err != nil {
			logger.GetLogger().Println("failed to store bad transaction:", err)
		}
	}

	err = transactionsDefinition.RemoveTransactionFromDBbyHash(common.TransactionPoolHashesDBPrefix[:], hash)
	if err != nil {
		logger.GetLogger().Println(err)
	}
	// NOTE: Do NOT delete from confirmed DB (TransactionDBPrefix) - other nodes need these
	// transactions for sync. Only remove from pool DB.
	PoolsTx.BanTransactionByHash(hash)
	return nil
}

// RemoveBlockBreakingTransactionByHash removes a transaction whose execution
// made its block invalid and bans it outright, so neither gossip nor its
// sender can put it back into a block (pool hygiene). It stays in the bad
// transaction DB for sync, like any removed one.
func RemoveBlockBreakingTransactionByHash(hash []byte, height int64) {
	RemoveBadTransactionByHash(hash, height, nil)
	PoolsTx.BlockTransactionByHash(hash)
}

// RemoveDuplicateTransactionByHash evicts the stale main-pool entry. The
// inclusion index protects against replay until the committing block is rewound.
func RemoveDuplicateTransactionByHash(hash []byte) {
	PoolsTx.RemoveTransactionByHash(hash)
}

// MarkTxIncluded records that hash was committed in the block at height. Called
// once per transaction when a block is applied (QWID-2026-19).
func MarkTxIncluded(hash []byte, height int64) {
	if err := database.MainDB.Put(append(common.IncludedTxDBPrefix[:], hash...), common.GetByteInt64(height)); err != nil {
		logger.GetLogger().Println("cannot mark transaction as included:", err)
	}
}

// UnmarkTxIncluded removes the included mark for hash. Called for every
// transaction of a block that a rewind removes, so a genuinely reverted
// transaction becomes re-appliable on the canonical chain.
func UnmarkTxIncluded(hash []byte) {
	_ = database.MainDB.Delete(append(common.IncludedTxDBPrefix[:], hash...))
	NoteInclusionsUndone()
}

var inclusionsUndone atomic.Uint64

// NoteInclusionsUndone is called AFTER inclusion marks were deleted, and
// InclusionsUndone read BEFORE marks are: what was read under an unchanged
// number still holds.
func NoteInclusionsUndone()    { inclusionsUndone.Add(1) }
func InclusionsUndone() uint64 { return inclusionsUndone.Load() }

// IncludedTxHeight returns the height at which hash was committed, and whether
// it is currently marked as included.
func IncludedTxHeight(hash []byte) (int64, bool) {
	height, found, _ := LookupIncludedTxHeight(hash)
	return height, found
}

// LookupIncludedTxHeight distinguishes an absent inclusion mark from a local
// storage failure. Consensus checks must stop on the latter.
func LookupIncludedTxHeight(hash []byte) (int64, bool, error) {
	b, found, err := database.MainDB.GetOptional(append(common.IncludedTxDBPrefix[:], hash...))
	if err != nil || !found {
		return 0, false, err
	}
	if len(b) != 8 {
		return 0, false, fmt.Errorf("invalid included height length %d", len(b))
	}
	return common.GetInt64FromByte(b), true, nil
}

// CheckTransactionInDBAndInMarkleTrie rejects a transaction that is already
// committed in a block on the current canonical chain.
//
// A transaction is a duplicate iff the included-index holds it — the index is
// written at block commit and cleared for any block a rewind removes, so its
// presence is authoritative REGARDLESS of the transaction's sender-declared
// height. The previous check searched only that declared height, and its merkle
// fallback compared raw hashes against hashed node data and so was structurally
// dead, so it never detected a replayed confirmed transaction: a producer could
// re-include any past transfer and every validator would re-execute it
// (QWID-2026-19). The tree parameter is retained for call-site compatibility;
// the answer no longer depends on it.
func CheckTransactionInDBAndInMarkleTrie(hash []byte, tree *MerkleTree) error {
	h, ok, err := LookupIncludedTxHeight(hash)
	if err != nil {
		return common.StorageError{Err: err}
	}
	if ok {
		return fmt.Errorf("transaction was already included in block %d: checkTransactionInDBAndInMarkleTrie", h)
	}
	return nil
}
