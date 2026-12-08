package blocks

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// processRecoveryTransaction applies the transactions sent to the reserved
// addresses (CLAUDE.md "Recovery commitment"): binds, reveals, commitment
// registrations and vouched key registrations. None moves coins beyond its
// fee, none touches its Recipient's account, a reserved address.
func processRecoveryTransaction(tx transactionsDefinition.Transaction, height, fee int64) (bool, error) {
	sender := tx.GetSenderAddress()
	switch {
	case tx.IsRecoveryBind():
		identity, tag, payload, err := transactionsDefinition.ParseRecoveryBind(tx.TxData.OptData)
		if err != nil {
			return true, err
		}
		account.AddTransactionsSender(sender.ByteValue, tx.GetHash())
		// A repeated bind changes nothing but still pays.
		account.AddRecoveryBind(common.RecoveryBindKey(identity, tag, payload),
			account.RecoveryBind{Identity: identity.ByteValue, Payload: payload, Height: height})
		return true, AddBalance(sender.ByteValue, -fee)

	case tx.IsAddressReveal():
		r, err := transactionsDefinition.ParseAddressReveal(tx.TxData.OptData)
		if err != nil {
			return true, err
		}
		acc, ok := account.GetAccountByAddressBytes(sender.GetBytes())
		if !ok || acc.HasCommitments() {
			return true, fmt.Errorf("%s was opened before its address reveal applied", sender.GetHex())
		}
		tag, err := common.RecoveryTag(r.OldPub)
		if err != nil {
			return true, err
		}
		payload, err := common.AddressOpenPayload(sender, tx.TxData.Pubkey.Address, r.Next, r.Spare, r.OldPub)
		if err != nil {
			return true, err
		}
		account.AddTransactionsSender(sender.ByteValue, tx.GetHash())
		// An address reveal opens the account (no key of it was registered,
		// checked against the parent): its commitments apply at once.
		if err := account.SetAccountCommitments(sender.ByteValue, r.Spare.ByteValue, r.Next.ByteValue, height, true); err != nil {
			return true, err
		}
		account.DeleteRecoveryBind(common.RecoveryBindKey(sender, tag, payload))
		return true, AddBalance(sender.ByteValue, -fee)

	case tx.IsRecoveryReveal():
		secret, next, err := transactionsDefinition.ParseRecoveryReveal(tx.TxData.OptData)
		if err != nil {
			return true, err
		}
		acc, ok := account.GetAccountByAddressBytes(sender.GetBytes())
		c, err := common.RecoveryCommitment(secret)
		if err != nil {
			return true, err
		}
		// Verified against the parent; re-check against the state this block
		// has built so far.
		if !ok || c.ByteValue != acc.EffectiveRecoveryCommit(height) {
			return true, fmt.Errorf("recovery commitment of %s changed before its reveal applied", sender.GetHex())
		}
		tag, err := common.RecoveryTag(secret)
		if err != nil {
			return true, err
		}
		payload, err := common.RecoveryPayload(sender, tx.TxData.Pubkey.Address, next, secret)
		if err != nil {
			return true, err
		}
		account.AddTransactionsSender(sender.ByteValue, tx.GetHash())
		if err := account.ConsumeAccountRecoveryCommit(sender.ByteValue, next.ByteValue); err != nil {
			return true, err
		}
		account.DeleteRecoveryBind(common.RecoveryBindKey(sender, tag, payload))
		return true, AddBalance(sender.ByteValue, -fee)

	case tx.IsVouchedRegistration():
		// KEYS-09: the key registers in ProcessBlockPubKey; the transaction
		// pays its fee and does nothing else. Never held - the key it adds is
		// voidable by a break of its voucher's scheme, as a held commitment
		// change is - and never a transfer to the reserved address.
		account.AddTransactionsSender(sender.ByteValue, tx.GetHash())
		return true, AddBalance(sender.ByteValue, -fee)

	case tx.IsCommitmentRegistration():
		// An opening (stage 2B, design section 2) is never held: the address
		// proved its spare, which is in force at once, and only its recovery
		// commitment is pending. A commitment change hands control of the
		// account over after a scheme break, so it is held exactly like a
		// transfer: an escrow account's waits out its delay (and can be
		// cancelled meanwhile), a multisig account's needs its approvals. Its
		// maturity then counts from settlement (settleCommitment), not from
		// inclusion. The fee is paid up front, as for every escrow and
		// multisig transaction.
		acc, ok := account.GetAccountByAddressBytes(sender.GetBytes())
		if !ok {
			return true, fmt.Errorf("no account %s for a recovery commitment", sender.GetHex())
		}
		account.AddTransactionsSender(sender.ByteValue, tx.GetHash())
		switch {
		case opensAccount(sender, height):
			spare, recovery := tx.CommitmentValues()
			if err := account.OpenAccountCommitments(sender.ByteValue, spare, recovery, height); err != nil {
				return true, err
			}
		case acc.TransactionDelay > 0:
			tx.Height = height
			if !transactionsPool.AddEscrowTransaction(tx) {
				return true, fmt.Errorf("%w: commitment change %x", errPendingPoolFull, tx.Hash.GetBytes()[:8])
			}
		case acc.MultiSignNumber > 0:
			tx.Height = height
			if !transactionsPool.AddMultiSignTransaction(tx) {
				return true, fmt.Errorf("%w: commitment change %x", errPendingPoolFull, tx.Hash.GetBytes()[:8])
			}
		default:
			if err := settleCommitment(tx, height); err != nil {
				return true, err
			}
		}
		return true, AddBalance(sender.ByteValue, -fee)
	}
	return false, nil
}

// opensAccount reports whether a commitment registration included at height
// is the opening of sender's account: no key of the identity was in force by
// the parent block. Verify judged it against the same parent, and an identity
// without a key in force can send no other commitment registration (a
// commitment change carries a registered key), so this is exactly the
// registrations Verify accepted as openings - every one of a block, whatever
// the earlier ones of the block applied. A failed read of the registry is a
// local fault (AUD5-3A-2), never an answer: the opening decides the key's
// voidability and where the commitments go.
func opensAccount(sender common.Address, height int64) bool {
	_, err := pubkeys.LoadAddressesAsOf(sender, height-1)
	transactionsDefinition.RaiseRegistryFault(err)
	return errors.Is(err, pubkeys.ErrKeyNotFound)
}

// raiseRegistryWriterFault fails the block being applied as a local storage
// fault when a writer of the key registry could not read its record
// (pubkeys.ErrRegistryRead): it wrote nothing, and a block applied without
// its scheme break or retired scheme would leave this node's registry apart
// from the chain's. CheckBlockAndTransferFunds recovers the panic, the state
// goes back to the parent, and nobody is judged (AUD5-3A-1).
func raiseRegistryWriterFault(err error) {
	transactionsDefinition.RaiseRegistryFault(err)
}

// settleCommitment makes a commitment change take effect: its spare address
// and recovery commitment become the sender's pending change, maturing from
// height (account.SetCommitments). Openings never get here
// (account.OpenAccountCommitments).
func settleCommitment(tx transactionsDefinition.Transaction, height int64) error {
	spare, recovery := tx.CommitmentValues()
	return account.SetAccountCommitments(tx.GetSenderAddress().ByteValue, spare, recovery, height, false)
}

// applyRecoveryMaintenance runs after a block's transfers: expired binds go,
// and a block that marks a scheme as broken voids every commitment that had
// not matured, and every key that was vouched for as recently by a signature
// of a broken slot - either may have been written with a key of that scheme.
func applyRecoveryMaintenance(newBlock, lastBlock Block) {
	h := newBlock.GetHeader().Height
	account.PruneRecoveryBinds(h)
	recordRetiredSchemes(newBlock, lastBlock)
	recordSchemeChange(newBlock, lastBlock)
	if slots := brokenSlots(newBlock, lastBlock); slots != 0 {
		// Keys that joined an identity on a signature of a broken slot within
		// the same period are void from this block on (P-01, KEYS-13).
		if err := pubkeys.RecordSchemeBreak(h, slots); err != nil {
			raiseRegistryWriterFault(err)
			logger.GetLogger().Printf("ERROR: cannot record the scheme break at block %d: %v", h, err)
		}
		// Commitments do not record the slot that signed them: any break
		// voids the unmatured ones (conservative; nobody halts on a voided
		// commitment).
		if n := account.VoidPendingRecoveryCommits(h); n > 0 {
			logger.GetLogger().Printf("signature scheme marked broken at block %d: voided %d unmatured recovery commitment(s)", h, n)
		}
		if n := voidHeldCommitmentRegistrations(h); n > 0 {
			logger.GetLogger().Printf("signature scheme marked broken at block %d: voided %d commitment change(s) held in escrow or awaiting approvals", h, n)
		}
		// Stage 2C (spec section 5): young locks a signature of a broken
		// slot made are void - a third party's remainder returns to its
		// sender, an own lock is unlocked in place. Young is the window
		// keys use (pubkeys.voidedBy, account.lockYoungAt). Marks the
		// accounts it changes for this block's operator step; never fails
		// the block.
		touched, err := account.VoidLocks(slots, h, newBlock.GetBlockTimeStamp())
		if err != nil {
			logger.GetLogger().Printf("ERROR: voiding locks at block %d: %v", h, err)
		}
		if len(touched) > 0 {
			logger.GetLogger().Printf("signature scheme marked broken at block %d: voided young locks in delegated account(s) %v", h, touched)
		}
		// Stage 2C: a stake a forger placed gets no head start over the
		// owners' reaction - every pending operator change counts its day
		// from the break. Before this block's operator step, so a change
		// due at its end is not promoted.
		if n := account.RestartPendingOperatorChanges(h); n > 0 {
			logger.GetLogger().Printf("signature scheme marked broken at block %d: restarted %d pending operator change(s)", h, n)
		}
	}
}

// applyPolicyMaintenance is the end-of-block step for account policies
// (stage 2C, spec section 4). In a normal block the pending policies whose
// last waiting block this is (recorded RecoveryCommitMaturityBlocks - 1
// blocks before it, or earlier) take force. A block that marks a scheme as
// broken promotes NONE: every policy still pending is voided, also one whose
// last waiting block is the break block - the boundary of recovery
// commitments and pending operator changes (fix round 1, I1). A pending
// policy may have been signed with a key of the broken scheme; the account
// stays a plain account. A policy in force - promoted at the end of an
// earlier block - is never touched. Nothing here is journalled: the policies
// live in the account state, which a rewind restores from its snapshot. It
// never fails the block.
func applyPolicyMaintenance(newBlock, lastBlock Block) {
	h := newBlock.GetHeader().Height
	if brokenSlots(newBlock, lastBlock) == 0 {
		account.PromoteDuePolicies(h)
		return
	}
	if n := account.VoidPendingPolicies(h); n > 0 {
		logger.GetLogger().Printf("signature scheme marked broken at block %d: voided %d pending account policy(ies)", h, n)
	}
}

// voidHeldCommitmentRegistrations removes, at a scheme break, the commitment
// changes still waiting in the escrow and multisig pools (P-04). They are
// pending in every sense that matters - not in force, and possibly signed with
// the scheme just exposed - but live outside the account state that
// VoidPendingRecoveryCommits clears, so they used to settle after the break
// and mature a week later. The approvals collected for a multisig one go with
// it. Removals are journalled under the block's height, like every pool
// change, so a rewind returns them.
func voidHeldCommitmentRegistrations(height int64) int {
	transactionsPool.ResumePendingPoolJournal(height)
	defer transactionsPool.EndPendingPoolJournal()
	n := 0
	for _, e := range transactionsPool.PoolTxEscrow.PeekEntries(transactionsPool.PoolTxEscrow.NumberOfTransactions()) {
		if e.Transaction.IsCommitmentRegistration() {
			transactionsPool.RemoveEscrowTransaction(e.Transaction.Hash.GetBytes())
			n++
		}
	}
	held := transactionsPool.PoolTxMultiSign.PeekEntries(transactionsPool.PoolTxMultiSign.NumberOfTransactions())
	voided := map[common.Hash]bool{}
	for _, e := range held {
		if bytes.Equal(e.Transaction.TxParam.MultiSignTx.GetBytes(), ZerosHash) && e.Transaction.IsCommitmentRegistration() {
			voided[e.Transaction.Hash] = true
			n++
		}
	}
	for _, e := range held {
		if voided[e.Transaction.Hash] || voided[e.Transaction.TxParam.MultiSignTx] {
			transactionsPool.RemoveMultiSignTransaction(e.Transaction.Hash.GetBytes())
		}
	}
	return n
}

// recordRetiredSchemes notes every scheme newBlock replaces in a slot (P-08):
// addresses derived from its keys can still be opened by revealing the key
// (verifyAddressOpening), which accepts schemes in force or retired only.
func recordRetiredSchemes(newBlock, lastBlock Block) {
	nh, lh := newBlock.GetHeader(), lastBlock.GetHeader()
	for _, slot := range [][2][]byte{{lh.Encryption1, nh.Encryption1}, {lh.Encryption2, nh.Encryption2}} {
		if bytes.Equal(slot[0], slot[1]) {
			continue
		}
		cur, cerr := oqs.FromBytesToEncryptionConfig(slot[0])
		next, nerr := oqs.FromBytesToEncryptionConfig(slot[1])
		if cerr != nil || nerr != nil || cur.SigName == next.SigName {
			continue
		}
		if err := pubkeys.RecordRetiredScheme(nh.Height, cur.SigName); err != nil {
			raiseRegistryWriterFault(err)
			logger.GetLogger().Printf("ERROR: cannot record the retired scheme %q at block %d: %v", cur.SigName, nh.Height, err)
		}
	}
}

// recordSchemeChange notes the slot change of newBlock, if any, in the PC
// record (stage 3E section 7): a spare replacement is spaced after it. A
// block changes at most one slot (checkEncryptionSlotChanges); a slot whose
// config cannot be read records nothing (such a block is refused by the
// shape rule before it is applied).
func recordSchemeChange(newBlock, lastBlock Block) {
	nh, lh := newBlock.GetHeader(), lastBlock.GetHeader()
	for _, primary := range []bool{true, false} {
		curB, nextB := lh.Encryption1, nh.Encryption1
		if !primary {
			curB, nextB = lh.Encryption2, nh.Encryption2
		}
		if bytes.Equal(curB, nextB) {
			continue
		}
		cur, cerr := oqs.FromBytesToEncryptionConfig(curB)
		next, nerr := oqs.FromBytesToEncryptionConfig(nextB)
		if cerr != nil || nerr != nil {
			continue
		}
		kind := schemeChangeKind(cur, next, primary)
		if kind == 0 {
			continue
		}
		if err := pubkeys.RecordSchemeChange(nh.Height, kind); err != nil {
			raiseRegistryWriterFault(err)
			logger.GetLogger().Printf("ERROR: cannot record the scheme change at block %d: %v", nh.Height, err)
		}
	}
}

// schemeChangeKind classifies one slot's change from cur to next
// (pubkeys.SchemeChange*), 0 when it is none of them. The secondary's pause
// flag is derived from the primary's, so the spare changes only by a
// replacement.
func schemeChangeKind(cur, next oqs.ConfigEnc, primary bool) byte {
	switch {
	case !primary && next.SigName != cur.SigName:
		return pubkeys.SchemeChangeReplaceSpare
	case !primary:
		return 0
	case next.SigName != cur.SigName:
		return pubkeys.SchemeChangeReplacePrimary
	case next.IsPaused && !cur.IsPaused:
		return pubkeys.SchemeChangePausePrimary
	case !next.IsPaused && cur.IsPaused:
		return pubkeys.SchemeChangeUnpausePrimary
	}
	return 0
}

// schemeBroken reports whether newBlock marks a scheme as broken
// (brokenSlots is not empty).
func schemeBroken(newBlock, lastBlock Block) bool {
	return brokenSlots(newBlock, lastBlock) != 0
}

// brokenSlots is the mask of the slots whose scheme newBlock marks as broken
// (KEYS-13): pubkeys.Slot1 when it pauses the live primary,
// pubkeys.Slot2 when it replaces the spare, pubkeys.BothSlots when a slot's
// config cannot be read. Those are the only changes after which a recent
// signature may be a forgery. Replacing an already-paused primary, or
// un-pausing one, breaks nothing new - voiding there would destroy the
// commitments users set with the live spare right after the break, since
// those changes can follow it within blocks.
func brokenSlots(newBlock, lastBlock Block) byte {
	nh, lh := newBlock.GetHeader(), lastBlock.GetHeader()
	slots := byte(0)
	for _, primary := range []bool{true, false} {
		curB, nextB := lh.Encryption1, nh.Encryption1
		if !primary {
			curB, nextB = lh.Encryption2, nh.Encryption2
		}
		if bytes.Equal(curB, nextB) {
			continue
		}
		cur, cerr := oqs.FromBytesToEncryptionConfig(curB)
		next, nerr := oqs.FromBytesToEncryptionConfig(nextB)
		if cerr != nil || nerr != nil {
			return pubkeys.BothSlots // unreadable: assume the worst
		}
		slots |= slotChangeBreaks(cur, next, primary)
	}
	return slots
}

// slotChangeBreaks is the break mask of one slot's change from cur to next:
// a pause of the live primary breaks slot 1, a replacement of the spare slot
// 2, anything else nothing.
func slotChangeBreaks(cur, next oqs.ConfigEnc, primary bool) byte {
	if primary {
		if next.SigName == cur.SigName && next.IsPaused && !cur.IsPaused {
			return pubkeys.Slot1
		}
		return 0
	}
	if next.SigName != cur.SigName {
		return pubkeys.Slot2
	}
	return 0
}
