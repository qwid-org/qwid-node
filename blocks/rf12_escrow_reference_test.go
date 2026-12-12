package blocks

import (
	"bytes"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// processTransactionsEscrowBefore is ProcessTransactionsEscrow as it was
// before RF-12, kept verbatim as the reference the settlement is compared
// against: it sorted every pooled entry and read the sender of each before
// skipping those not due.
func processTransactionsEscrowBefore(height, blockTime int64, tree *transactionsPool.MerkleTree) error {
	// INVARIANT (EVM Phase 3a / DB-C2): matured txs settled here move value
	// natively and UNCONDITIONALLY. This is correct only because these pooled
	// txs are never re-added to a block's TransactionsHashes and therefore never
	// re-dispatched through EvaluateSCForBlock — so the EVM never moves their
	// value. If block assembly ever re-includes a pooled tx hash, this native
	// settlement plus the EVM entry-value move (blocks/evaluate.go) would
	// DOUBLE-MOVE the amount. Do not break that invariant.

	txs := transactionsPool.PoolTxEscrow.PeekTransactions(common.MaxTransactionInPool, height)
	// AUD5-STATE-04: the pool hands its entries out in heap-array order, which
	// depends on insertion order - block order on a continuous node, DB-key
	// order after a restart. Settle in an order taken from chain data only.
	sortEscrowSettlementOrder(txs)

	// Counted, not narrated. This loop used to emit three to five lines PER
	// TRANSACTION, and it walks the whole escrow pool — up to
	// MaxTransactionInPool entries — on EVERY block, whether or not anything is
	// due. At any real escrow throughput that is hundreds of thousands of lines
	// per block, and since the logger writes synchronously it was contending
	// with block production itself.
	//
	// The per-transaction facts are all recoverable from the transaction
	// itself; what an operator cannot reconstruct is how the batch was
	// disposed of, so that is what gets reported.
	var settled, notReady, movedToMultisig, delegatedSkipped, failed int
	var settledAmount int64

	for _, tx := range txs {

		amount := tx.TxData.Amount
		address := tx.GetSenderAddress()
		addressRecipient := tx.TxData.Recipient
		var err error
		var n int
		if tx.GetLockedAmount() > 0 {
			n, err = account.IntDelegatedAccountFromAddress(tx.TxData.DelegatedAccountForLocking)
			if n <= 0 || n >= 256 || err != nil {
				// AUD5-STATE-04: a failed entry is skipped (it stays in the
				// pool, as before); it no longer ends the batch, so what
				// settles does not depend on its position.
				failed++
				continue
			}
		} else {
			n, err = account.IntDelegatedAccountFromAddress(addressRecipient)
		}
		if err == nil { // delegated account any transfer should be processed for staking unstaking and reward withdrawal
			// AC-M7: skip this escrow tx but keep processing the rest of the
			// batch. The previous `return nil` abandoned all remaining escrow
			// transactions on the first delegated-account match.
			delegatedSkipped++
			continue
		} else { // this is not delegated account so standard transaction
			// Escrow settlement judges an absent sender on the default account.
			senderAcc := account.GetAccount(address.ByteValue, height)
			if senderAcc.TransactionDelay > 0 && tx.GetHeight()+senderAcc.TransactionDelay > height && bytes.Equal(tx.TxParam.MultiSignTx.GetBytes(), ZerosHash) {
				// Skip this one and keep going, as the delegated-account branch
				// above already does (AC-M7). Returning here abandoned every
				// remaining entry in the batch, and the pool is a max-heap keyed
				// on the height an entry was pooled at, so the newest — and
				// therefore least mature — transaction is served first. One
				// fresh escrow transfer was enough to hold every older, already
				// due transfer past its promised delay.
				notReady++
				continue
			} else if senderAcc.MultiSignNumber > 0 && bytes.Equal(tx.TxParam.MultiSignTx.GetBytes(), ZerosHash) {
				movedToMultisig++
				if transactionsPool.AddMultiSignTransaction(tx) {
					leaveEscrow(tx.Hash.GetBytes())
				}
			} else if tx.IsCommitmentRegistration() {
				// The escrow delay is over: the commitment change now takes
				// effect, its maturity counting from here.
				if err := settleCommitment(tx, height); err != nil {
					// Skipped, stays in the pool (AUD5-STATE-04).
					logger.GetLogger().Printf("escrow commitment %x not settled: %v", tx.Hash.GetBytes()[:8], err)
					failed++
					continue
				}
				leaveEscrow(tx.Hash.GetBytes())
				settled++
			} else {
				if bytes.Equal(tx.TxParam.MultiSignTx.GetBytes(), ZerosHash) == false {
					transactionsPool.AddMultiSignTransaction(tx)
				}
				err = AddBalance(address.ByteValue, -amount)
				if err != nil {
					// The sender no longer holds the amount: nothing moves.
					// AUD5-STATE-04: it leaves the pool, as before, and the
					// batch goes on. It is voided like an expiry, so DETS and
					// VOID report it voided at this block, never settled
					// (review sale02-followup N4); a rewind clears the marker
					// with the pool entry it restores.
					leaveEscrow(tx.Hash.GetBytes())
					markVoided(tx.Hash.GetBytes(), height, common.VoidedExpired)
					if transactionsPool.PoolTxMultiSign.HasTransaction(tx.Hash.GetBytes()) {
						transactionsPool.RemoveMultiSignTransaction(tx.Hash.GetBytes())
					}
					transactionsPool.RemoveBadTransactionByHash(tx.Hash.GetBytes(), height, tree)
					failed++
					continue
				}

				// amount is always >= 0, so no error here will be
				err = AddBalance(addressRecipient.ByteValue, amount)
				if err != nil {
					// Unreachable while amounts are bounded by the supply
					// (AUD5-COORD-06). Skipped, stays in the pool, as before.
					logger.GetLogger().Printf("escrow transfer %x: recipient not credited: %v", tx.Hash.GetBytes()[:8], err)
					failed++
					continue
				}
				transactionsPool.RemoveEscrowTransaction(tx.Hash.GetBytes())
				creditEscrow(tx.Hash.GetBytes(), height, blockTime)
				settled++
				settledAmount += amount
			}
		}
	}

	// Silence when nothing happened. A pool full of entries that are merely not
	// due yet is the steady state between settlements, repeated every ten
	// seconds; reporting it says only that time passed.
	if settled > 0 || movedToMultisig > 0 || delegatedSkipped > 0 || failed > 0 {
		logger.GetLogger().Printf("escrow at height %d: %d settled (%d total), %d moved to multisig, %d skipped as delegated, %d failed, %d not due yet (%d in pool)",
			height, settled, settledAmount, movedToMultisig, delegatedSkipped, failed, notReady, len(txs))
	}
	return nil
}
