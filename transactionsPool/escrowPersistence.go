package transactionsPool

import (
	"bytes"
	"fmt"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// onChain is the reload check of a persisted escrow or multisig entry: a block
// of our stored chain carried it - its inclusion mark IX (R2-COORD-01; the TT
// body archive outlives a rewind). It returns that block's height. A failed
// read does not load it: the entry stays quarantined. Its signature is NOT
// re-verified. It was verified when its block was applied, and re-judging it
// under the node's scheme of the moment made a node that restarted after a
// scheme change skip settlements every other node performs (audit 2026-11-12
// F-POOL-02).
func onChain(tx *transactionsDefinition.Transaction) (int64, bool, error) {
	return LookupIncludedTxHeight(tx.GetHash().GetBytes())
}

var verifyPersistedEscrow = onChain

// AddEscrowTransaction adds a delayed transaction to the escrow pool and mirrors
// it to the database. Escrow transactions can mature up to ~one week after being
// accepted, so the in-memory pool alone would lose pending escrows on a node
// restart and fail to settle them (a consensus divergence).
func AddEscrowTransaction(tx transactionsDefinition.Transaction) bool {
	return addPending(PoolTxEscrow, tx, tx.GetHash(), journalEscrow, common.EscrowPoolDBPrefix)
}

// RemoveEscrowTransaction removes a transaction from the escrow pool and the
// database, used on settlement and on owner-authorized cancellation.
func RemoveEscrowTransaction(hash []byte) {
	removePending(PoolTxEscrow, hash, journalEscrow, common.EscrowPoolDBPrefix)
}

// Outcome of checking one persisted pending-pool entry.
const (
	pendingEntryLoad       = iota // valid: load it
	pendingEntryDrop              // malformed: delete it
	pendingEntryQuarantine        // unverifiable now: keep it, do not load it
)

// checkPersistedPendingTx checks a persisted escrow or multisig entry stored
// under key (prefix + transaction hash).
//
// Block application resets a held transaction's Height to its inclusion block
// (S4-02, so the delay counts from inclusion) and keeps its original hash. The
// loaders used to recompute the hash from that modified body, found it
// different from the key and DELETED the entry - every pending escrow and
// multisig transfer was erased on every restart, and the node diverged from
// the network at the next settlement (audit 2026-10-07 F3-08). An entry whose
// body is not the signed one is now checked against the signed original, kept
// in the confirmed-transaction DB: the two may differ in Height and nothing
// else. A main entry is loaded at the inclusion height, whatever height the
// record holds. An approval is loaded only when the record is its signed
// body; any other body, a different height included, is kept and not loaded.
func checkPersistedPendingTx(key, bt []byte, prefixLen int, verify func(*transactionsDefinition.Transaction) (int64, bool, error)) (transactionsDefinition.Transaction, int, string, error) {
	mt := &transactionsDefinition.Transaction{}
	tx, rest, err := mt.GetFromBytes(bt)
	if err != nil {
		return tx, pendingEntryDrop, fmt.Sprintf("cannot decode: %v", err), nil
	}
	if len(rest) != 0 {
		return tx, pendingEntryDrop, "trailing bytes", nil
	}
	if len(key) != prefixLen+common.HashLength || !bytes.Equal(key[prefixLen:], tx.GetHash().GetBytes()) {
		return tx, pendingEntryDrop, "hash does not match database key", nil
	}
	if tx.IsApproval() && !tx.HashMatchesBody() {
		if _, _, verr := verify(&tx); verr != nil {
			return tx, 0, "", verr
		}
		return tx, pendingEntryQuarantine, "approval body differs from its signed original", nil
	}
	if tx.HashMatchesBody() {
		included, on, verr := verify(&tx)
		if verr != nil {
			return tx, 0, "", verr
		}
		if !on {
			return tx, pendingEntryQuarantine, "no block carried it", nil
		}
		if !tx.IsApproval() {
			tx = loadAtInclusion(tx, included)
		}
		return tx, pendingEntryLoad, "", nil
	}
	raw, found, rerr := database.MainDB.GetOptional(append(append([]byte{}, common.TransactionDBPrefix[:]...), key[prefixLen:]...))
	if rerr != nil {
		return tx, 0, "", rerr
	}
	if !found || len(raw) == 0 {
		return tx, pendingEntryQuarantine, "signed original not found", nil
	}
	ot := &transactionsDefinition.Transaction{}
	orig, orest, derr := ot.GetFromBytes(raw)
	if derr != nil || len(orest) != 0 {
		return tx, pendingEntryQuarantine, fmt.Sprintf("signed original not found: %v", derr), nil
	}
	held := tx
	held.Height = orig.Height
	if !bytes.Equal(held.GetBytes(), orig.GetBytes()) {
		return tx, pendingEntryQuarantine, "differs from its signed original in more than its height", nil
	}
	included, on, verr := verify(&orig)
	if verr != nil {
		return tx, 0, "", verr
	}
	if !on {
		return tx, pendingEntryQuarantine, "no block carried it", nil
	}
	return loadAtInclusion(tx, included), pendingEntryLoad, "", nil
}

// loadAtInclusion returns tx at the height of the block that carried it.
// The record's own height is not used. A record that says otherwise is left
// as stored; the next load reads the inclusion height again.
func loadAtInclusion(tx transactionsDefinition.Transaction, included int64) transactionsDefinition.Transaction {
	if tx.Height != included {
		logger.GetLogger().Printf("WARNING: pending pool entry %x is stored at height %d, the block that carried it is %d",
			tx.GetHash().GetBytes(), tx.Height, included)
		tx.Height = included
	}
	return tx
}

// LoadEscrowPoolFromDB repopulates the in-memory escrow pool from persisted
// entries at node startup, so pending escrows survive restarts.
func LoadEscrowPoolFromDB() error {
	if database.MainDB == nil {
		return nil
	}
	keys, err := database.MainDB.LoadAllKeys(common.EscrowPoolDBPrefix[:])
	if err != nil {
		return err
	}
	values, err := database.MainDB.LoadAll(common.EscrowPoolDBPrefix[:])
	if err != nil {
		return err
	}
	if len(keys) != len(values) {
		return fmt.Errorf("escrow persistence key/value count mismatch: %d/%d", len(keys), len(values))
	}
	for i, bt := range values {
		tx, verdict, why, err := checkPersistedPendingTx(keys[i], bt, len(common.EscrowPoolDBPrefix), verifyPersistedEscrow)
		if err != nil {
			return fmt.Errorf("reading the persisted escrow pool: %w", err)
		}
		switch verdict {
		case pendingEntryDrop:
			logger.GetLogger().Println("persisted escrow transaction dropped:", why)
			_ = database.MainDB.Delete(keys[i])
			continue
		case pendingEntryQuarantine:
			// QUARANTINE, do not delete. A signature that fails to verify here
			// is not necessarily corrupt: after a voted scheme replacement every
			// entry signed under the superseded scheme fails verification under
			// the now-current scheme, and deleting it permanently erased pending
			// settlements that still-running nodes go on to perform — a silent,
			// unrecoverable balance divergence (QWID-2026-36). Leaving it in the
			// pool DB unloaded preserves it until a restart with the correct
			// scheme installed can verify and load it.
			logger.GetLogger().Println("persisted escrow transaction quarantined (kept, not loaded):", why)
			continue
		}
		PoolTxEscrow.AddTransaction(tx, tx.GetHash())
	}
	return nil
}
