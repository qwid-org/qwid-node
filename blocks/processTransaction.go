package blocks

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

var ZerosHash = make([]byte, common.HashLength)

// ErrEscrowAlreadyMatured marks a cancellation that comes too late: once the
// chain passes the escrow's maturity height it never goes back. The producer
// filter evicts it like every other cancellation the check refuses
// (R2-CONSENSUS-03).
var ErrEscrowAlreadyMatured = errors.New("escrow transaction has already matured")

// markVoided records that a transaction is on the chain but its value never
// moved. A failed write is a local fault and the block is not applied. The
// marker is its own write, after the pool removal, so a reset of that removal
// clears a marker this write managed to store.
func markVoided(hash []byte, height int64, reason byte) {
	if err := putVoidMarker(append(common.VoidedTxDBPrefix[:], hash...),
		common.VoidedRecord(height, reason)); err != nil {
		panic(common.StorageError{Err: err})
	}
}

// putVoidMarker writes a CX marker; a test stands in for a failing write.
var putVoidMarker = func(key, value []byte) error { return database.MainDB.Put(key, value) }

// leaveEscrow removes an escrow entry that will not credit its recipient,
// and its node-local escrow record (account.EscrowCredit, R3-WEB-02).
func leaveEscrow(hash []byte) {
	transactionsPool.RemoveEscrowTransaction(hash)
	account.SetEscrowCredit([32]byte(hash), account.EscrowCredit{})
}

// creditEscrow records that block height, stamped blockTime, credited the
// recipient of the escrow transfer hash (R3-WEB-02). It completes the record
// its inclusion wrote and never guesses: without one nothing is written.
func creditEscrow(hash []byte, height, blockTime int64) {
	c, ok := account.GetEscrowCredit([32]byte(hash))
	if !ok || c.IsSettled() || height <= c.Included || blockTime < 0 {
		logger.GetLogger().Printf("WARNING: escrow transfer %x credited at %d without its inclusion record: no credit record", hash[:8], height)
		return
	}
	c.Settled, c.SettledTime = height, blockTime
	account.SetEscrowCredit([32]byte(hash), c)
}

func validateEscrowCancellation(tx transactionsDefinition.Transaction, height int64) (transactionsDefinition.Transaction, error) {
	targetHash, ok := tx.CancellationTarget()
	if !ok {
		return transactionsDefinition.Transaction{}, fmt.Errorf("not a cancellation transaction")
	}
	senderAddress := tx.GetSenderAddress()
	if tx.TxData.Amount != 0 || !bytes.Equal(tx.TxData.Recipient.GetBytes(), senderAddress.GetBytes()) ||
		tx.TxData.LockedAmount != 0 || tx.TxData.MultiSignNumber != 0 ||
		!bytes.Equal(tx.TxParam.MultiSignTx.GetBytes(), ZerosHash) {
		return transactionsDefinition.Transaction{}, fmt.Errorf("cancellation must have zero amount and target the sender account")
	}
	target, exists := transactionsPool.PoolTxEscrow.GetTransactionByHash(targetHash.GetBytes())
	if !exists {
		return transactionsDefinition.Transaction{}, fmt.Errorf("escrow transaction is not pending")
	}
	targetSender := target.GetSenderAddress()
	if !bytes.Equal(targetSender.GetBytes(), senderAddress.GetBytes()) {
		return transactionsDefinition.Transaction{}, fmt.Errorf("only the escrow transaction owner can cancel it")
	}
	sender := account.GetAccount(senderAddress.ByteValue, height)
	if sender.TransactionDelay <= 0 {
		return transactionsDefinition.Transaction{}, fmt.Errorf("cancellation sender is not an escrow account")
	}
	if height >= target.GetHeight()+sender.TransactionDelay {
		return transactionsDefinition.Transaction{}, ErrEscrowAlreadyMatured
	}
	return target, nil
}

// CountMultiSignApprovals reports how many valid approvals mainTx has within
// group, and how many its sender account requires. group may be every
// multisig pool entry under mainTx's pool key (the first 8 bytes of its hash):
// only mainTx itself and the entries naming its FULL hash are its group
// (inMultiSigGroup, RF-1) - another transaction whose hash shares those 8
// bytes, and the approvals naming it, count for nothing here.
//
// It mirrors the rule ProcessTransactionsMultiSign applies: an entry of the
// group counts only when its sender is an authorised signer that has not
// already been counted, its recipient equals the main transaction's, and its
// amount is zero. A main transaction that moves an amount therefore never
// approves itself, which is the part owners get wrong.
//
// Used both by ProcessTransactionsMultiSign to decide settlement and by the
// PEND RPC to report progress, so the wallet can never disagree with the node
// about how many signatures are in.
//
// It copies the authorised-signer slice. Reslicing acc.MultiSignAddresses in
// place — as the settlement loop once did — mutates the account held in the
// global map, because a value copy of an Account shares the slice's backing
// array.
func CountMultiSignApprovals(mainTx transactionsDefinition.Transaction,
	group []transactionsDefinition.Transaction) (approvals int, required int) {

	acc := account.GetAccount(mainTx.TxParam.Sender.ByteValue, common.GetHeight())
	required = int(acc.MultiSignNumber)

	notApprovedYet := append([][common.AddressLength]byte(nil), acc.MultiSignAddresses...)
	for _, t := range group {
		if !inMultiSigGroup(mainTx.Hash, t) || t.TxData.Amount != 0 ||
			!bytes.Equal(mainTx.TxData.Recipient.GetBytes(), t.TxData.Recipient.GetBytes()) {
			continue
		}
		sender := t.TxParam.Sender.ByteValue
		for i, appr := range notApprovedYet {
			if sender == appr {
				approvals++
				notApprovedYet = append(notApprovedYet[:i], notApprovedYet[i+1:]...)
				break
			}
		}
	}
	return approvals, required
}

// inMultiSigGroup: t is the multisig transaction main or an approval naming
// its full hash (RF-1). The multisig pool is keyed by the first 8 bytes of a
// hash, and a transaction names any hash it likes, so the key alone groups
// strangers.
func inMultiSigGroup(main common.Hash, t transactionsDefinition.Transaction) bool {
	return t.Hash == main || t.TxParam.MultiSignTx == main
}

// multiSigGroup is the multisig transaction main and the approvals naming it
// in the multisig pool (inMultiSigGroup), in hash order.
func multiSigGroup(main common.Hash) []transactionsDefinition.Transaction {
	var group []transactionsDefinition.Transaction
	for _, t := range transactionsPool.PoolTxMultiSign.PeekTransactions(common.MaxTransactionInPool, common.GetInt64FromByte(main.GetBytes())) {
		if inMultiSigGroup(main, t) {
			group = append(group, t)
		}
	}
	sort.Slice(group, func(i, j int) bool { return bytes.Compare(group[i].Hash[:], group[j].Hash[:]) < 0 })
	return group
}

// EscrowMaturityHeight reports the height at which a pooled escrow transaction
// becomes settleable, or 0 when the sender is unknown or is not an escrow
// account.
//
// It reads the delay from the SENDER ACCOUNT, which is what
// ProcessTransactionsEscrow gates on and what validateEscrowCancellation
// measures the cancellation window with. Note that this is deliberately NOT
// tx.Height + tx.TxData.EscrowTransactionsDelay, the key the escrow pool
// happens to be ordered by: that field is only ever set on a ModifyEscrow
// configuration transaction, so on an ordinary transfer it is zero and the
// pool's ordering key equals the transaction's own height — a height already
// in the past, useless as a settlement estimate.
func EscrowMaturityHeight(tx transactionsDefinition.Transaction) int64 {
	sender := tx.GetSenderAddress()
	acc := account.GetAccount(sender.ByteValue, common.GetHeight())
	if acc.TransactionDelay <= 0 {
		return 0
	}
	return tx.GetHeight() + acc.TransactionDelay
}

// ErrDeployFromRestrictedAccount marks a contract deployment whose sender
// cannot execute one.
var ErrDeployFromRestrictedAccount = errors.New(
	"escrow and multi-signature accounts cannot deploy smart contracts")

// isContractDeployment reports whether tx creates a contract
// (transactionsDefinition.IsContractDeployment, the shape EvaluateSC routes
// to VM.Create).
func isContractDeployment(tx transactionsDefinition.Transaction) bool {
	return transactionsDefinition.IsContractDeployment(tx)
}

// ValidateContractDeployment rejects a deployment from an account that cannot
// run one.
//
// EvaluateSCForBlock skips contract execution entirely when the sender is an
// escrow or multi-signature account — two TODOs in evaluate.go. Such a
// transaction was nonetheless validated, included in a block and charged for,
// and then did nothing at all: no contract, no address, no logs, no error. The
// only evidence was a zero contract address on a confirmed transaction, which
// nobody can read as a diagnosis (seen at height 145530).
//
// Rejecting it up front turns a silent loss of the fee into an error the wallet
// can show. Both conversions are one-way — ModifyAccountToEscrow and
// ModifyAccountToMultiSign each refuse to convert an account that is already
// the other — so a rejected deployment can never become valid later.
//
// Only deployments are restricted; these accounts keep sending coin and calling
// existing contracts, because the restriction follows the execution gap, not a
// wish to freeze the account.
func ValidateContractDeployment(tx transactionsDefinition.Transaction) error {
	if !isContractDeployment(tx) {
		return nil
	}
	sender := tx.GetSenderAddress()
	senderAcc := account.GetAccount(sender.ByteValue, common.GetHeight())
	if senderAcc.TransactionDelay > 0 || senderAcc.MultiSignNumber > 0 {
		return fmt.Errorf("%w (sender %s)", ErrDeployFromRestrictedAccount, sender.GetHex())
	}
	return nil
}

// FilterUnbuildableTransactions returns txs without the ones that would make a
// block at the given height fail validation, and evicts the permanently dead
// ones from the main pool. They leave unincluded, so they are dropped
// (DropTransactionByHash) and their D0 bodies swept after the next block
// (audit 2026-12-04, D0 leak).
//
// Block assembly used to hand every pooled transaction to the block and let
// CheckBlockTransfers judge the result. That is fine when a rejection is
// transient, but a cancellation whose target has matured fails forever: the
// producer logged the error and returned, leaving the transaction in the pool,
// so the next block was assembled from the same set and failed identically.
// Block production stopped for good (seen at height 139793).
//
// The validation rule itself is unchanged — a block containing such a
// transaction is still invalid. This only stops the node from proposing one.
//
// Some transactions pass the block check and still fail when the block is
// applied; those are left out here too (audit 2026-12-05 STATE-01/COORD-01).
// An address reveal is checked against the parent, where its account is
// unopened: one whose account has been opened since (a key registered, or
// commitments set) never applies and is evicted, and one whose sender also
// sends a commitment registration in this block fails if the registration is
// applied first, so it waits for a later block.
//
// Of the recovery reveals, only those that can apply in this block are kept,
// one per identity: the one with the oldest bind (chooseReveals, audit
// 2026-12-05 KEYS-12). It used to be the first, i.e. the best-paying, which a
// copier of the revealed secret could outbid.
func FilterUnbuildableTransactions(txs []transactionsDefinition.Transaction, height int64) []transactionsDefinition.Transaction {
	kept, _ := filterUnbuildable(txs, height, chooseReveals(txs, height))
	return kept
}

// filterUnbuildable is FilterUnbuildableTransactions with the reveals already
// chosen (chooseReveals), so AssembleCandidate reads each bind height once.
// The chosen reveal of an identity may still be left out by a later rule
// (height window, say); that identity then waits for the next attempt.
//
// lane is the chosen reveals that go to the front of the block (revealsFirst),
// with their bind heights: it is settled here, since what is judged first must
// be exactly what is applied first.
func filterUnbuildable(txs []transactionsDefinition.Transaction, height int64, reveals map[common.Hash]int64) (kept []transactionsDefinition.Transaction, lane map[common.Hash]int64) {
	held := newHeldBlockState()
	room := map[int]int{heldEscrow: transactionsPool.PoolTxEscrow.FreeSlots(), heldMultiSig: transactionsPool.PoolTxMultiSign.FreeSlots()}
	// RF-1: approvals of one multisig transaction are included up to its
	// account's threshold; the rest wait pooled.
	tally := newApprovalTally()
	// CheckBlockTransfers refuses a block whose withdrawals overdraw a
	// staker's rewards or that cancels one escrow transfer twice (audit
	// 2026-12-05 STATE-02/03). The later one is held back, not evicted: a
	// withdrawal may fit once rewards accrue.
	withdrawn := rewardWithdrawals{}
	cancelled := map[common.Hash]bool{}
	lockCounts := blockLockCounts{}
	ownStakeOps := map[senderAndDelegated]bool{}
	lockOrOrder := map[[common.AddressLength]byte]int{}
	// A block registers a key id at most once (KEYS-09), and an identity
	// opens once per block (N4). A later registration of a key an earlier
	// candidate registers, and a second opening of one identity with its
	// other key, wait pooled (M-2): the earlier one may still not land (the
	// budget is cut after this filter, the candidate may lose). Once it
	// does, the later one is dead and leaves the pool (KeyRegistrationDead,
	// here and in the post-block cleanup), except the sender's own
	// commitment registration with the key, which applies later as a
	// commitment change - unless it carries the partner's witness, which
	// only an opening may (R4-KEYS-02): then it is dead too.
	registering := map[[common.AddressLength]byte]common.Address{}
	openedWith := map[[common.AddressLength]byte][common.AddressLength]byte{}
	// Accounts under a policy whose one new key of the block is taken.
	policyKeyed := policyKeys{}
	// What the kept transactions commit from each sender
	// (transactionsPool.TxSpend: no credit for a release), against its
	// balance at the tip (fix plan 01 C3, D6). The block check debits the
	// same transactions and credits releases, so it accepts a candidate
	// within this.
	spent := map[[common.AddressLength]byte]int64{}
	// The daily fees of accounts with a policy in force (policyFees.go).
	budgets := policyBudgets{}
	// The per-identity key limit as the block check counts it: keys held as
	// of the parent plus the candidate's new keys of the sender.
	newKeys := map[[common.AddressLength]byte]int{}
	// A failed read of the key registry while judging a transaction is a
	// local fault (AUD5-3A-2): the transaction is held back - left out of the
	// candidate, kept pooled, marked nothing - and the others are judged.
	heldBack := 0
	var fault error
	keep := make([]bool, len(txs))
	judgeAt := func(i int) {
		tx := txs[i]
		// A withdrawal's draw on the staker's rewards, once taken, is
		// returned if the judge then holds the transaction back for a local
		// fault (AUD5-3B-9, m-7): the draw would otherwise stay reserved and
		// hold back a later withdrawal of the same staker in the candidate.
		drewN, drew := 0, false
		judge := func() {
			if tx.IsAddressReveal() && addressRevealStale(tx, height) {
				return
			}
			// One reveal per identity (a second would fail against the consumed
			// commitment): the oldest bind, whatever it pays (KEYS-12). A reveal
			// that cannot apply now is left out.
			if _, ok := reveals[tx.Hash]; tx.IsRecoveryReveal() && !ok {
				return
			}
			// Outside the height window (S4-01) the block would be rejected; a
			// transaction that has aged out can never become valid again.
			if !TransactionHeightInWindow(tx.GetHeight(), height) {
				if tx.GetHeight() < height {
					transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
				}
				return
			}
			if !account.SenderKnown(tx.TxParam.Sender.ByteValue, tx.StakeReleaseID()) {
				return
			}
			// A transaction its sender's balance no longer covers on its own
			// (the balance fell after admission, P01-4) is refused by the
			// block check: evict it. One that only does not fit beside the
			// sender's other kept transactions waits pooled (review F9): a
			// later cut of the candidate may drop those.
			sender := tx.GetSenderAddress().ByteValue
			txSpend, spendOK := transactionsPool.TxSpend(tx)
			balance := account.GetAccount(sender, height-1).Balance
			if !spendOK || txSpend > balance {
				logger.GetLogger().Printf("dropping transaction %s from pool: fee+amount %d exceeds its sender's balance %d", tx.Hash.GetHex(), txSpend, balance)
				transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
				return
			}
			// The block check refuses an approval carrying anything but its
			// approval, whatever the state (P01-2): evict it.
			if err := ApprovalShapeRefusal(tx); err != nil {
				logger.GetLogger().Printf("dropping approval %s from pool: %v", tx.Hash.GetHex(), err)
				transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
				return
			}
			// A held transaction that does not pay for its slot is refused by every
			// block check, and the account's delay cannot change: evict it. An
			// approval whose transaction is not pending yet but still in the
			// main pool waits there (its main may land first); one whose
			// transaction is in neither pool nor this candidate can never
			// apply again - settled, expired, or gone with a rewind - and is
			// evicted (R2-CONSENSUS-04), as admission would refuse it.
			pool := heldPoolOf(tx)
			if pool != heldNone {
				if room[pool] == 0 {
					return
				}
				if err := heldTxRefusal(tx, held); err != nil {
					if tx.IsApproval() {
						if held.approvals[approvalKey(tx.TxParam.MultiSignTx, tx.GetSenderAddress())] {
							return
						}
						if _, ok := pendingMultiSigMain(tx.TxParam.MultiSignTx, held, false); !ok {
							if _, pooled := pendingMultiSigMain(tx.TxParam.MultiSignTx, held, true); pooled {
								return
							}
						}
					}
					logger.GetLogger().Printf("dropping held transaction %s from pool: %v", tx.Hash.GetHex(), err)
					transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
					return
				}
				if tx.IsApproval() {
					if main, ok := pendingMultiSigMain(tx.TxParam.MultiSignTx, held, false); ok && tally.complete(main) {
						return
					}
				}
			}
			// A lock outside the schedule never verifies again (stage 2C).
			if err := transactionsDefinition.LockScheduleRefusal(tx.GetLockedAmount(), tx.GetReleasePerBlock()); err != nil {
				logger.GetLogger().Printf("dropping transaction %s from pool: %v", tx.Hash.GetHex(), err)
				transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
				return
			}
			// A policy transaction of an account whose policy took force since
			// it was pooled never applies again (stage 2C): Verify refuses it.
			if err := PolicyChangeRefusal(tx); err != nil {
				logger.GetLogger().Printf("dropping policy transaction %s from pool: %v", tx.Hash.GetHex(), err)
				transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
				return
			}
			// A lock of an account whose policy took force since it was pooled
			// never applies again (stage 2C final, M-1): the block check refuses
			// it (LockRefusal), and a policy in force cannot be lifted.
			if err := LockRefusal(tx); err != nil {
				logger.GetLogger().Printf("dropping lock %s from pool: %v", tx.Hash.GetHex(), err)
				transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
				return
			}
			// A third-party lock carrying OptData fails its block on
			// application (LockDataRefusal): never built, and it cannot
			// become valid.
			if err := LockDataRefusal(tx); err != nil {
				logger.GetLogger().Printf("dropping lock %s from pool: %v", tx.Hash.GetHex(), err)
				transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
				return
			}
			// Nothing is behind delegated account 512 (unusedAccount.go).
			if err := UnusedAccountRefusal(tx); err != nil {
				logger.GetLogger().Printf("dropping transaction %s from pool: %v", tx.Hash.GetHex(), err)
				transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
				return
			}
			// A deployment from an escrow or multisig account can never execute and
			// the account cannot be converted back, so this is permanent: drop it
			// rather than let it fail validation on every block attempt.
			if err := ValidateContractDeployment(tx); err != nil {
				logger.GetLogger().Printf("dropping deployment %s from pool: %v",
					tx.Hash.GetHex(), err)
				transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
				return
			}
			// An escrow or multisig account's transaction burning gas nothing
			// uses, or a DEX order it cannot execute (policyFees.go): pooled
			// before the policy took force. The policy is permanent.
			senderAcc := account.GetAccount(sender, height-1)
			if err := policyShapeRefusal(&tx, senderAcc); err != nil {
				logger.GetLogger().Printf("dropping transaction %s from pool: %v", tx.Hash.GetHex(), err)
				transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
				return
			}
			// Nor does it call a contract: the call would settle as a payment.
			if err := PolicyCallRefusal(tx, height); err != nil {
				logger.GetLogger().Printf("dropping transaction %s from pool: %v", tx.Hash.GetHex(), err)
				transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
				return
			}
			// Nor does it replace a key of its own (policyKeys.go).
			if err := policyKeyRefusal(&tx, senderAcc, height-1); err != nil {
				logger.GetLogger().Printf("dropping transaction %s from pool: %v", tx.Hash.GetHex(), err)
				transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
				return
			}
			// A DEX order naming a contract that is not a registered token is
			// skipped by execution, its fee paid for nothing (audit 2026-12-05
			// EVM-05): drop it, as pool admission refuses it.
			if err := DexOrderRefusal(tx); err != nil {
				if errors.Is(err, ErrLocalStorage) {
					// This node could not read its state: hold the order back,
					// it says nothing about the order.
					logger.GetLogger().Printf("holding DEX order %s back: %v", tx.Hash.GetHex(), err)
					return
				}
				logger.GetLogger().Printf("dropping DEX order %s from pool: %v", tx.Hash.GetHex(), err)
				transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
				return
			}
			// A staking transaction the block check refuses on the tip is
			// evicted (fix plan 01 C3): dust-left unstakes, stakes and locks
			// below their minima, a lock naming no delegated account,
			// withdrawals over the rewards, a pacing a landed operation set.
			// Judged alone on the tip entry: a kept third-party lock into the
			// same entry may still be cut after this filter (revealsFirst,
			// fitCandidate). An own operation paced only by a fork rewind
			// waits (review F8).
			op, isOwnOp := ownStakeOp(tx)
			if IsStakingTx(tx) {
				if isOwnOp && pacedByRewind(tx, op, height) {
					return
				}
				if err := stakingRefusalAtTip(tx, height); err != nil {
					logger.GetLogger().Printf("dropping staking transaction %s from pool: %v", tx.Hash.GetHex(), err)
					transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
					return
				}
			}
			if n, isWithdrawal := isRewardWithdrawal(tx); isWithdrawal {
				if !withdrawn.draw(tx.GetSenderAddress().ByteValue, n, tx.TxData.Amount) {
					return
				}
				drewN, drew = n, true
				if afterWithdrawalDrawHookForTest != nil {
					afterWithdrawalDrawHookForTest(tx)
				}
			}
			// A key registration that can never verify again leaves the pool
			// (final review I1): held back, it broke the next candidate.
			if err := transactionsDefinition.KeyRegistrationDead(tx, height-1, common.IsPaused(), common.IsPaused2()); err != nil {
				logger.GetLogger().Printf("dropping key registration %s from pool: %v", tx.Hash.GetHex(), err)
				transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
				return
			}
			// One own staking operation per sender and delegated account (the
			// block check refuses a second; pacing fails it when applied): a
			// later one waits pooled. The main pool holds one per position
			// (fix plan 01 C2), so this guards a caller passing more.
			if isOwnOp && ownStakeOps[op] {
				return
			}
			// An own lock carrying data and a DEX order of one sender never
			// share a block (GHSA-2vfv-wf95-x46x): the EVM stage runs the
			// lock as a call to the sender itself and counts its amount as
			// moved, so the order may spend coins the lock still debits, and
			// the block fails on every node. The later one waits pooled.
			part := lockOrOrderPart(tx)
			if part != 0 && lockOrOrder[sender]|part == dataLock|dexOrder {
				return
			}
			// Held back pooled, before any mark below, when the sender's
			// kept spend leaves too little (its spend is reserved where it
			// joins the candidate). So is one past its account's daily fees.
			if spent[sender]+txSpend > balance || !budgets.fits(&tx, senderAcc, height) {
				if drew {
					withdrawn.undraw(sender, drewN, tx.TxData.Amount)
					drew = false
				}
				return
			}
			if !admitKeyRegistration(tx, height-1, registering, openedWith, newKeys, policyKeyed) {
				return
			}
			if !lockCounts.reserve(tx, height) {
				return
			}
			if isOwnOp {
				ownStakeOps[op] = true
			}
			lockOrOrder[sender] |= part
			target, isCancellation := tx.CancellationTarget()
			if !isCancellation {
				spent[sender] += txSpend
				budgets.note(&tx, senderAcc, height)
				if pool != heldNone {
					held.note(tx, pool)
					room[pool]--
					if tx.IsApproval() {
						tally.keep(tx)
						// The approval that settles a transfer debits its owner
						// here, mid-block: a later transaction of the owner is
						// judged after that debit, as application judges it
						// (review 2026-12-19 M1).
						if owner, amount, ok := settlingDebit(tx, tally, held, height); ok {
							spent[owner] += amount
						}
					}
				}
				keep[i] = true
				return
			}
			_, err := validateEscrowCancellation(tx, height)
			if err == nil {
				// A second cancellation of one target in this candidate
				// waits: the first may still not land.
				if cancelled[target] {
					return
				}
				cancelled[target] = true
				spent[sender] += txSpend
				budgets.note(&tx, senderAcc, height)
				keep[i] = true
				return
			}
			// Admission took it only with its target pending in the escrow
			// pool (PoolStateRefusal), so a refusal now is for good: the
			// target matured, settled or was cancelled - it left the pool
			// and never comes back but by a rewind - or the cancellation's
			// shape or sender is wrong. Evicted (R2-CONSENSUS-03): held back,
			// it sat in the pool, uncharged, until it aged out.
			logger.GetLogger().Printf("dropping cancellation %s from pool: %v",
				tx.Hash.GetHex(), err)
			transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
		}
		if err := GuardLocalFault(judge); err != nil {
			heldBack++
			fault = err
			if drew {
				withdrawn.undraw(tx.GetSenderAddress().ByteValue, drewN, tx.TxData.Amount)
			}
		}
	}
	// The reveals of the lane are judged first, so a transaction of the same
	// identity - a forger's transfer, a registration filling its key limit -
	// is the one held back where both do not fit (fix plan 02). A reveal the
	// lane has no room for is judged in its place among the others, where the
	// block applies it: judged first, it was kept beside a dearer approval that
	// settles its account's transfer and leaves nothing for its fee, and the
	// block failed on every node (GHSA-6hrg-73gp-752x).
	lane = map[common.Hash]int64{}
	judged := make([]bool, len(txs))
	var laneGas int64
	for _, i := range laneOrder(txs, reveals) {
		if len(lane) >= MaxRevealsPerBlock {
			break
		}
		if txs[i].GasUsage > common.RevealLaneGasShare-laneGas {
			continue
		}
		judged[i] = true
		if judgeAt(i); keep[i] {
			lane[txs[i].Hash] = reveals[txs[i].Hash]
			laneGas += txs[i].GasUsage
		}
	}
	for i := range txs {
		if !judged[i] {
			judgeAt(i)
		}
	}
	noteProducerFilterFault(heldBack, "transaction(s)", fault)
	kept = txs[:0]
	for i, tx := range txs {
		if keep[i] {
			kept = append(kept, tx)
		}
	}
	return withoutRevealsOfRegistrants(kept), lane
}

const (
	dataLock = 1 << iota // a lock with OptData
	dexOrder
)

// lockOrOrderPart is which half of the pair filterUnbuildable keeps apart tx
// is, or 0.
func lockOrOrderPart(tx transactionsDefinition.Transaction) int {
	if tx.GetLockedAmount() > 0 {
		if len(tx.TxData.OptData) > 0 {
			return dataLock
		}
		return 0
	}
	if n, err := account.IntDelegatedAccountFromAddress(tx.TxData.Recipient); err == nil && n > 512 {
		return dexOrder
	}
	return 0
}

// admitKeyRegistration reports whether tx may join the candidate under the
// once-per-block key rules (KEYS-09, N4) and the per-identity key limit, and
// only then records what it registers and opens (M-1: a transaction held back
// by one rule marks nothing for the next). A transaction held back stays
// pooled. asOf is the parent's height.
func admitKeyRegistration(tx transactionsDefinition.Transaction, asOf int64,
	registering map[[common.AddressLength]byte]common.Address,
	openedWith map[[common.AddressLength]byte][common.AddressLength]byte,
	newKeys map[[common.AddressLength]byte]int, policyKeyed policyKeys) bool {
	keyID, registers := tx.RegisteredKeyID(asOf)
	if !registers {
		return true
	}
	sender := tx.GetSenderAddress().ByteValue
	if _, dup := registering[keyID.ByteValue]; dup {
		logger.GetLogger().Printf("holding back key registration %s: key %s is registered by an earlier transaction of the candidate",
			tx.Hash.GetHex(), keyID.GetHex())
		return false
	}
	opens := transactionsDefinition.OpensAccount(tx, asOf)
	if first, dup := openedWith[sender]; opens && dup && first != keyID.ByteValue {
		logger.GetLogger().Printf("holding back opening %s: an earlier transaction of the candidate opens %x",
			tx.Hash.GetHex(), sender)
		return false
	}
	if _, counted := newKeys[sender]; !counted {
		held, err := pubkeys.LoadAddressesAsOf(tx.GetSenderAddress(), asOf)
		// A failed read is a local fault (AUD5-3A-2), raised before anything
		// is marked: the filter's guard holds the transaction back.
		transactionsDefinition.RaiseRegistryFault(err)
		if err != nil && !errors.Is(err, pubkeys.ErrKeyNotFound) {
			logger.GetLogger().Printf("holding back key registration %s: cannot read the key registry: %v", tx.Hash.GetHex(), err)
			return false
		}
		newKeys[sender] = 0
		if err == nil {
			newKeys[sender] = len(held)
		}
	}
	if newKeys[sender] >= common.MaxKeysPerIdentity {
		logger.GetLogger().Printf("holding back key registration %s: %x would hold more than %d keys",
			tx.Hash.GetHex(), sender, common.MaxKeysPerIdentity)
		return false
	}
	if !policyKeyed.take(account.GetAccount(sender, asOf)) {
		logger.GetLogger().Printf("holding back key registration %s: an earlier transaction of the candidate registers a key of %x, an escrow or multisig account",
			tx.Hash.GetHex(), sender)
		return false
	}
	newKeys[sender]++
	registering[keyID.ByteValue] = tx.GetSenderAddress()
	if opens {
		openedWith[sender] = keyID.ByteValue
	}
	return true
}

// addressRevealStale evicts, and reports, an address reveal whose account has
// been opened since it was pooled: it can never apply again (COORD-01).
func addressRevealStale(tx transactionsDefinition.Transaction, height int64) bool {
	sender := tx.GetSenderAddress()
	if !account.SenderKnown(sender.ByteValue, 0) {
		return false // the block check judges it; an account may still appear
	}
	acc := account.GetAccount(sender.ByteValue, height-1)
	err := transactionsDefinition.AddressOpeningRefusal(sender, acc, height-1)
	if err == nil {
		return false
	}
	logger.GetLogger().Printf("dropping address reveal %s from pool: %v", tx.Hash.GetHex(), err)
	transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
	return true
}

// withoutRevealsOfRegistrants holds back the address reveals of senders that
// also send a commitment registration in the candidate (STATE-01): applied
// after the registration, a reveal finds its account opened and the block
// fails. The reveal stays pooled. The block check does not refuse the pair -
// ordered reveal first, it applies.
func withoutRevealsOfRegistrants(txs []transactionsDefinition.Transaction) []transactionsDefinition.Transaction {
	registrants := map[[common.AddressLength]byte]bool{}
	for _, tx := range txs {
		if tx.IsCommitmentRegistration() {
			registrants[tx.GetSenderAddress().ByteValue] = true
		}
	}
	if len(registrants) == 0 {
		return txs
	}
	kept := txs[:0]
	for _, tx := range txs {
		if tx.IsAddressReveal() && registrants[tx.GetSenderAddress().ByteValue] {
			continue
		}
		kept = append(kept, tx)
	}
	return kept
}

// ErrLockFromRestrictedAccount marks a locked stake paid into another account
// by an escrow or multisig account.
var ErrLockFromRestrictedAccount = errors.New(
	"escrow and multi-signature accounts cannot create locked stakes")

// Pending pools a transaction enters when its block is applied.
const (
	heldNone     = transactionsDefinition.HeldNone
	heldEscrow   = transactionsDefinition.HeldEscrow
	heldMultiSig = transactionsDefinition.HeldMultiSig
)

// heldPoolOf is transactionsDefinition.HeldPoolOf with the sender's account
// and the key registry: an opening is never held (stage 2B, design section 2).
// Read as the state stands - the parent's at the block check, the tip's in the
// pool and the producer filter - like Verify.
func heldPoolOf(tx transactionsDefinition.Transaction) int {
	sender := tx.GetSenderAddress()
	acc := account.GetAccount(sender.ByteValue, common.GetHeight())
	if transactionsDefinition.OpensAccount(tx, pubkeys.NoHeightLimit) {
		return heldNone
	}
	return transactionsDefinition.HeldPoolOf(tx, acc)
}

// heldBlockState is what a block check knows of the multisig transactions and
// approvals of the block so far.
type heldBlockState struct {
	mains     map[common.Hash]transactionsDefinition.Transaction
	approvals map[[2 * common.HashLength]byte]bool // main hash || approver
}

func newHeldBlockState() *heldBlockState {
	return &heldBlockState{
		mains:     map[common.Hash]transactionsDefinition.Transaction{},
		approvals: map[[2 * common.HashLength]byte]bool{},
	}
}

func approvalKey(main common.Hash, approver common.Address) (k [2 * common.HashLength]byte) {
	copy(k[:common.HashLength], main.GetBytes())
	copy(k[common.HashLength:], approver.GetBytes())
	return k
}

// pendingMultiSigMain finds the pending multisig transaction an approval names:
// in the multisig pool, earlier in the same block, or - at pool admission
// only - still waiting in the main pool for its block.
func pendingMultiSigMain(hash common.Hash, st *heldBlockState, admission bool) (transactionsDefinition.Transaction, bool) {
	if st != nil {
		if m, ok := st.mains[hash]; ok {
			return m, true
		}
	}
	if m, ok := transactionsPool.PoolTxMultiSign.GetTransactionByHash(hash.GetBytes()); ok && !m.IsApproval() {
		return m, true
	}
	if admission {
		if m, ok := transactionsPool.PoolsTx.GetTransactionByHash(hash.GetBytes()); ok && !m.IsApproval() {
			return m, true
		}
	}
	return transactionsDefinition.Transaction{}, false
}

// HeldTxRefusal says why tx, which a block would hold in a pending pool, may
// not be included (st: the block so far; nil at pool admission), or nil
// (audit 2026-11-13, F-POOL-01):
//   - it pays the hold fee for the slots it will hold (RequiredHoldFee);
//   - an approval names a pending multisig transaction - already in the
//     multisig pool or earlier in this block - comes from one of that
//     account's signers, repeats its recipient, and is that signer's first
//     approval of it. Anyone could send approvals before, each a pool slot.
func HeldTxRefusal(tx transactionsDefinition.Transaction, st *heldBlockState) (err error) {
	defer recoverLocalFault(&err)
	return heldTxRefusal(tx, st)
}

func heldTxRefusal(tx transactionsDefinition.Transaction, st *heldBlockState) error {
	sender := tx.GetSenderAddress()
	acc := account.GetAccount(sender.ByteValue, common.GetHeight())
	if heldPoolOf(tx) == heldNone {
		return nil
	}
	hold := transactionsDefinition.RequiredHoldFee(tx, acc)
	if !transactionsDefinition.PaysHoldFee(tx, hold) {
		fee, _ := tx.CalcFee()
		return fmt.Errorf("transaction %x is held in a pending pool and pays %d, needs %d (the minimum plus %d for holding)",
			tx.Hash.GetBytes()[:8], fee, tx.MinGasUsage()+hold, hold)
	}
	if !tx.IsApproval() {
		return nil
	}
	main, found := pendingMultiSigMain(tx.TxParam.MultiSignTx, st, st == nil)
	if !found {
		return fmt.Errorf("approval %x names no pending multisig transaction", tx.Hash.GetBytes()[:8])
	}
	owner := account.GetAccount(main.TxParam.Sender.ByteValue, common.GetHeight())
	signer := false
	for _, a := range owner.MultiSignAddresses {
		if a == sender.ByteValue {
			signer = true
			break
		}
	}
	if !signer {
		return fmt.Errorf("approval %x comes from %s, no signer of %s", tx.Hash.GetBytes()[:8], sender.GetHex(), main.TxParam.Sender.GetHex())
	}
	if !bytes.Equal(tx.TxData.Recipient.GetBytes(), main.TxData.Recipient.GetBytes()) {
		return fmt.Errorf("approval %x names another recipient than its transaction", tx.Hash.GetBytes()[:8])
	}
	key := approvalKey(main.Hash, sender)
	if st != nil && st.approvals[key] {
		return fmt.Errorf("approval %x repeats one earlier in the block", tx.Hash.GetBytes()[:8])
	}
	if transactionsPool.PoolTxMultiSign.HasApproval(main.Hash, sender) ||
		(st == nil && transactionsPool.PoolsTx.HasApproval(main.Hash, sender)) {
		return fmt.Errorf("%s already approved %x", sender.GetHex(), main.Hash.GetBytes()[:8])
	}
	return nil
}

// approvalTally is what the producer filter knows of the approvals of each
// multisig transaction: its group in the multisig pool, read as
// ProcessTransactionsMultiSign reads it (by the pool's key, the first 8 bytes
// of the transaction's hash) once per key and filter call, and the approvals
// the candidate keeps.
type approvalTally struct {
	groups map[int64][]transactionsDefinition.Transaction
	kept   map[int64]bool
}

func newApprovalTally() *approvalTally {
	return &approvalTally{groups: map[int64][]transactionsDefinition.Transaction{}, kept: map[int64]bool{}}
}

func (a *approvalTally) group(key int64) []transactionsDefinition.Transaction {
	g, read := a.groups[key]
	if !read {
		g = transactionsPool.PoolTxMultiSign.PeekTransactions(common.MaxTransactionInPool, key)
		a.groups[key] = g
	}
	return g
}

// complete reports whether a further approval of main waits (RF-1): the
// producer includes approvals of a multisig transaction up to its account's
// threshold, counted as settlement counts them (CountMultiSignApprovals over
// the pooled group, the transaction itself - pooled by the time it settles,
// even when it is earlier in this candidate - and the candidate's approvals;
// a pooled entry that does not count holds nothing back). The candidate
// always takes one approval, so a transaction whose pooled approvals alone
// reach the threshold still settles.
func (a *approvalTally) complete(main transactionsDefinition.Transaction) bool {
	key := common.GetInt64FromByte(main.Hash.GetBytes())
	if !a.kept[key] {
		return false
	}
	g := a.group(key)
	approvals, required := CountMultiSignApprovals(main, append(g[:len(g):len(g)], main))
	return approvals >= required
}

// settlingDebit reports the owner and the amount ProcessTransactionsMultiSign
// would debit when approval, just kept, completes its transaction: a plain
// transfer (no delegated recipient, no lock, no commitment change) not yet
// expired at height. A settlement the owner cannot pay is voided, not a block
// error, so counting it only ever holds a later transaction of the owner back.
func settlingDebit(approval transactionsDefinition.Transaction, tally *approvalTally, held *heldBlockState, height int64) ([common.AddressLength]byte, int64, bool) {
	main, ok := pendingMultiSigMain(approval.TxParam.MultiSignTx, held, false)
	if !ok || !tally.complete(main) || main.IsCommitmentRegistration() || main.GetLockedAmount() > 0 ||
		height-main.GetHeight() > common.MaxTransactionInMultiSigPool || main.TxData.Amount <= 0 {
		return [common.AddressLength]byte{}, 0, false
	}
	if _, err := account.IntDelegatedAccountFromAddress(main.TxData.Recipient); err == nil {
		return [common.AddressLength]byte{}, 0, false
	}
	return main.TxParam.Sender.ByteValue, main.TxData.Amount, true
}

// keep records an approval the candidate keeps.
func (a *approvalTally) keep(approval transactionsDefinition.Transaction) {
	key := common.GetInt64FromByte(approval.TxParam.MultiSignTx.GetBytes())
	a.groups[key] = append(a.group(key), approval)
	a.kept[key] = true
}

// note records an accepted held transaction in the block state.
func (st *heldBlockState) note(tx transactionsDefinition.Transaction, pool int) {
	if tx.IsApproval() {
		st.approvals[approvalKey(tx.TxParam.MultiSignTx, tx.GetSenderAddress())] = true
		return
	}
	if pool == heldMultiSig {
		st.mains[tx.Hash] = tx
	}
}

// holdRefunds sums the unused hold fees returned while the current block is
// applied (ProcessBlockTransfers); they leave the fees the chain holds.
var holdRefunds int64

func takeHoldRefunds() int64 {
	r := holdRefunds
	holdRefunds = 0
	return r
}

// refundUnusedHold returns to a settled multisig transaction's sender the part
// of its hold fee for the window it did not use - if it paid one.
func refundUnusedHold(mainTx transactionsDefinition.Transaction, acc account.Account, height int64) {
	hold := transactionsDefinition.RequiredHoldFee(mainTx, acc)
	if hold <= 0 || !transactionsDefinition.PaysHoldFee(mainTx, hold) {
		return
	}
	elapsed := min(max(height-mainTx.GetHeight(), 0), common.MaxTransactionInMultiSigPool)
	refund := transactionsDefinition.MultiSigHoldSlots(acc) *
		(common.HoldFee(common.MaxTransactionInMultiSigPool) - common.HoldFee(elapsed))
	if refund <= 0 {
		return
	}
	if err := AddBalance(mainTx.TxParam.Sender.ByteValue, refund); err == nil {
		holdRefunds += refund
	}
}

// errPendingPoolFull: a transfer its block would hold could not be held. The
// block check refuses such a transaction (CheckBlockTransfers); reaching this
// at apply time means this node's pools differ from the chain's.
var errPendingPoolFull = errors.New("pending pool full")

// isThirdPartyLock: a locked stake whose coins go into somebody else's
// staking account (S4-07).
func isThirdPartyLock(tx transactionsDefinition.Transaction) bool {
	return tx.GetLockedAmount() > 0 && !bytes.Equal(tx.TxData.Recipient.GetBytes(), tx.TxParam.Sender.GetBytes())
}

// PolicyChangeRefusal: a policy transaction from an account with a policy in
// force can never apply (stage 2C; Verify refuses it through
// account.CanBeModifiedAccount). A pending policy does not count: a newer
// one replaces it.
func PolicyChangeRefusal(tx transactionsDefinition.Transaction) error {
	if !tx.HasPolicyFields() {
		return nil
	}
	sender := tx.GetSenderAddress()
	if account.GetAccount(sender.ByteValue, common.GetHeight()).PolicyInForce() {
		return fmt.Errorf("account %s has a policy in force and cannot be modified", sender.GetHex())
	}
	return nil
}

// LockRefusal: an escrow or multisig account creates no lock at all (audit
// 2026-11-12 F-TX-01 and its rest, 2026-11-13). A lock paid into another
// account moved the coins at once - past the escrow delay and its
// cancellation window, past every multisig approval. A lock in the account's
// own stake moves nothing, but released at one base unit a block it froze the
// coins for good, applied at once all the same: whoever held one key could
// lock the owner out of its funds. Plain stake and unstake stay allowed; the
// owner can undo a stake.
func LockRefusal(tx transactionsDefinition.Transaction) error {
	if tx.GetLockedAmount() <= 0 {
		return nil
	}
	sender := tx.GetSenderAddress()
	acc := account.GetAccount(sender.ByteValue, common.GetHeight())
	if acc.PolicyInForce() {
		return fmt.Errorf("%w (sender %s)", ErrLockFromRestrictedAccount, sender.GetHex())
	}
	return nil
}

// LockDataRefusal refuses a lock paid into another address's stake that
// carries OptData: transactionsDefinition.LockDataRefusal, the rule Verify
// applies since protocol 3G-3. Pool admission (PoolStateRefusal) and the
// producer filter call it too, so the refusal names its reason and such a
// lock leaves the pool.
func LockDataRefusal(tx transactionsDefinition.Transaction) error {
	return transactionsDefinition.LockDataRefusal(&tx)
}

// senderAndDelegated identifies one staker's entry in delegated account n
// (1..255) or its reward account (256..511) within a block.
type senderAndDelegated struct {
	sender [common.AddressLength]byte
	n      int
}

// blockLockCounts also counts earlier locks in this candidate.
type blockLockCounts map[senderAndDelegated]account.LockCounts

func (m blockLockCounts) reserve(tx transactionsDefinition.Transaction, height int64) bool {
	if tx.GetLockedAmount() <= 0 {
		return true
	}
	n, err := account.IntDelegatedAccountFromAddress(tx.TxData.DelegatedAccountForLocking)
	if err != nil || n < 1 || n > 255 {
		return false
	}
	key := senderAndDelegated{sender: tx.TxData.Recipient.ByteValue, n: n}
	c, ok := m[key]
	if !ok {
		c = account.GetStakingEntry(n, key.sender).ActiveLocks(height)
	}
	foreign := height != 0 && isThirdPartyLock(tx)
	if !c.CanAdd(foreign) {
		return false
	}
	c.Total++
	if foreign {
		c.Foreign++
	}
	m[key] = c
	return true
}

// ownStakeOp reports the sender and delegated account (1..255) of tx when it
// is the sender's own stake, unstake or lock - the operations Stake/Unstake
// pace per staking entry. A lock paid into someone else's stake is not one
// (StakeLockedFor is not paced).
// Its set is StakePosition's 1..255 (fix plan 01 C2).
func ownStakeOp(tx transactionsDefinition.Transaction) (senderAndDelegated, bool) {
	n, ok := tx.StakePosition()
	if !ok || n > 255 {
		return senderAndDelegated{}, false
	}
	return senderAndDelegated{sender: tx.GetSenderAddress().ByteValue, n: n}, true
}

// ApprovalShapeRefusal is the block check's shape rule for a transaction
// naming a multisig main transaction (P01-2): it carries no positive amount,
// no OptData, no lock and no signer count, and it is no staking, lock or
// reward transaction (IsStakingTx; RF-1, protocol 3F-4). Such a transaction
// skips the held-transaction rules (heldPoolOf: nothing is held), so the
// hash it named was free-form, and settlement read the multisig group under
// it: one naming a settled transaction settled it again, one sharing only the
// pool key with another account's pending transaction removed that group.
// Pool admission and the producer filter call it too (fix plan 01 C3).
func ApprovalShapeRefusal(tx transactionsDefinition.Transaction) error {
	if bytes.Equal(tx.TxParam.MultiSignTx.GetBytes(), ZerosHash) {
		return nil
	}
	if tx.TxData.Amount > 0 || len(tx.TxData.OptData) > 0 || tx.TxData.LockedAmount > 0 || tx.TxData.MultiSignNumber > 0 {
		return fmt.Errorf("transaction which confirms in multi signature account should have amount == 0, OptData = nil, LockedAmount = 0, MultiSignNumber = 0")
	}
	if IsStakingTx(tx) {
		return fmt.Errorf("staking or reward transaction %x names multisig transaction %x", tx.Hash.GetBytes()[:8], tx.TxParam.MultiSignTx.GetBytes()[:8])
	}
	return nil
}

// pacedByRewind: tx, an own stake operation, is paced at height while no
// operation of its position landed above our tip when tx entered the pool
// (review F8). Admission refused a paced operation, so the tip has fallen
// since (a fork rewind) and the pacing lapses within
// MinNumberOfBlocksInStake blocks: the filter holds tx back. An operation
// of the position that landed above that tip makes tx stale: it is judged
// and evicted. A tx the main pool does not hold on its position is taken
// as admitted at its own stamp less one (a wallet stamps at most the
// height after its node's tip).
func pacedByRewind(tx transactionsDefinition.Transaction, op senderAndDelegated, height int64) bool {
	last := account.GetStakingEntry(op.n, op.sender).LastStakeHeight
	if height >= last+common.MinNumberOfBlocksInStake {
		return false
	}
	tip, ok := transactionsPool.PoolsTx.StakePositionTip(tx)
	if !ok {
		tip = tx.GetHeight() - 1
	}
	return last <= tip
}

// IsStakingTx: tx is a transaction the block check judges with
// StakingRefusal - a lock, or one to a delegated account or its reward
// account (1..511). A lock naming an account outside 1..255 is one too:
// StakingRefusal refuses it, as the check does.
func IsStakingTx(tx transactionsDefinition.Transaction) bool {
	if tx.GetLockedAmount() > 0 {
		return true
	}
	n, err := account.IntDelegatedAccountFromAddress(tx.TxData.Recipient)
	return err == nil && n < 512
}

// stakingEntryOf is the staking entry the block check reads for tx's staked
// balance: the recipient's for a lock paid into someone else's stake, the
// sender's otherwise; none (staked 0) for a reward withdrawal or a lock
// naming no delegated account 1..255.
func stakingEntryOf(tx transactionsDefinition.Transaction) (senderAndDelegated, bool) {
	var n int
	var err error
	if tx.GetLockedAmount() > 0 {
		n, err = account.IntDelegatedAccountFromAddress(tx.TxData.DelegatedAccountForLocking)
	} else {
		n, err = account.IntDelegatedAccountFromAddress(tx.TxData.Recipient)
	}
	if err != nil || n < 1 || n > 255 {
		return senderAndDelegated{}, false
	}
	entry := senderAndDelegated{sender: tx.GetSenderAddress().ByteValue, n: n}
	if isThirdPartyLock(tx) {
		entry.sender = tx.TxData.Recipient.ByteValue
	}
	return entry, true
}

// stakingRefusalAtTip is StakingRefusal for tx alone in a block at height on
// the tip: the entry's stake and the sender's balance as the tip leaves
// them. Pool admission and the producer filter judge with it (fix plan 01
// C1, C3); the block check, which also counts the block's earlier
// transactions, accepts every transaction it accepts in any block where
// that entry changes only by third-party locks (each at least
// MinStakingUser, so a balance it allows stays allowed) and the sender's
// balance only by credits. It raises the registry fault: call it under
// GuardLocalFault.
func stakingRefusalAtTip(tx transactionsDefinition.Transaction, height int64) error {
	staked := int64(0)
	if entry, ok := stakingEntryOf(tx); ok {
		staked = account.GetStakingEntry(entry.n, entry.sender).Stake
	}
	balance := account.GetAccount(tx.GetSenderAddress().ByteValue, height-1).Balance
	return StakingRefusal(tx, staked, balance, height)
}

// PoolStateRefusal checks height-dependent execution conditions before a
// verified transaction reserves main-pool space. They may change next block.
// A staking transaction must pass the block check's own rule on the tip
// (stakingRefusalAtTip, fix plan 01 C1): the pacing of an own stake change,
// the minima, the rewards a withdrawal draws on - what admission judged
// before, plus every other refusal of the check, which a transaction pooled
// here used to meet only in a candidate. It raises the registry fault: call
// it under GuardLocalFault (admitToPool does).
func PoolStateRefusal(tx transactionsDefinition.Transaction, height int64) error {
	if err := LockDataRefusal(tx); err != nil {
		return err
	}
	if IsStakingTx(tx) {
		if err := stakingRefusalAtTip(tx, height); err != nil {
			return err
		}
	}
	// The lock cap the block check and the producer filter count
	// (blockLockCounts, account.LockCounts.CanAdd), on the position as the
	// tip leaves it (R4-STATE-01).
	if !(blockLockCounts{}).reserve(tx, height) {
		return fmt.Errorf("active stake lock limit on position")
	}
	if _, ok := tx.CancellationTarget(); ok {
		_, err := validateEscrowCancellation(tx, height)
		return err
	}
	return ValidateContractDeployment(tx)
}

// rewardWithdrawals is what a block's reward withdrawals have drawn so far,
// per staker and delegated account (audit 2026-12-05 STATE-02).
// CheckStakingTransaction judges each withdrawal against the parent's rewards
// alone, but WithdrawReward applies them one after another: two withdrawals
// whose sum exceeds the rewards passed the check and the second failed the
// block on apply. Nothing else changes the rewards before the block's
// transfers are applied (they are paid after them), so this refuses exactly
// the withdrawals apply refuses.
type rewardWithdrawals map[senderAndDelegated]int64

// isRewardWithdrawal reports the delegated account (256..511) a reward
// withdrawal draws from: StakePosition's 256..511 (fix plan 01 C2).
func isRewardWithdrawal(tx transactionsDefinition.Transaction) (int, bool) {
	n, ok := tx.StakePosition()
	if !ok || n < 256 {
		return 0, false
	}
	return n, true
}

// draw records a withdrawal of amount (negative) from sender's rewards in
// delegated account n (256..511) and reports whether the rewards, less what
// the block already drew, still cover it. A refused withdrawal is not
// recorded.
func (w rewardWithdrawals) draw(sender [common.AddressLength]byte, n int, amount int64) bool {
	key := senderAndDelegated{sender: sender, n: n}
	drawn, ok := common.AddInt64Checked(w[key], amount)
	if !ok {
		return false
	}
	rewards := account.Withdrawable(n%256, sender)
	left, ok := common.AddInt64Checked(rewards, drawn)
	if !ok || left < 0 {
		return false
	}
	w[key] = drawn
	return true
}

// undraw returns a recorded draw of amount from sender's rewards in
// delegated account n: the producer filter held its transaction back for a
// local fault after the draw (AUD5-3B-9).
func (w rewardWithdrawals) undraw(sender [common.AddressLength]byte, n int, amount int64) {
	key := senderAndDelegated{sender: sender, n: n}
	if left := w[key] - amount; left != 0 {
		w[key] = left
	} else {
		delete(w, key)
	}
}

// afterWithdrawalDrawHookForTest, if set, is called by the producer filter
// right after a withdrawal's successful draw. No check after the draw reads
// the key registry for a withdrawal today; the hook makes the fault path
// testable.
var afterWithdrawalDrawHookForTest func(tx transactionsDefinition.Transaction)

// CheckStakingTransaction judges a transaction to a delegated account
// (1..511) against the block's state before it (stage 2C, spec section 2):
// staked is the staked balance of the entry it changes - the sender's in
// delegated account n, or the recipient's for a lock paid into someone
// else's stake - after the block's earlier transactions (0 for a reward
// withdrawal), and balance is the sender's running balance after them.
// fee+amount must fit balance: a release (negative amount) pays its fee out
// of what it releases, as application does in one step. It is StakingRefusal
// at the block's height, the refusal logged.
func CheckStakingTransaction(tx transactionsDefinition.Transaction, staked int64, balance int64, block Block) bool {
	return checkStakingTransactionUnder(tx, staked, balance, block, common.SigName(), common.SigName2())
}

// checkStakingTransactionUnder is CheckStakingTransaction under the scheme
// names of the block's parent (stakingRefusalUnder).
func checkStakingTransactionUnder(tx transactionsDefinition.Transaction, staked int64, balance int64, block Block, sigName, sigName2 string) bool {
	if err := stakingRefusalUnder(tx, staked, balance, block.GetHeader().Height, sigName, sigName2); err != nil {
		logger.GetLogger().Println(err, ": CheckStakingTransaction")
		return false
	}
	return true
}

// StakingRefusal is the block check's staking rule (fix plan 01 C1): why
// the block at height may not carry tx, with staked and balance as
// CheckStakingTransaction takes them, or nil. Pool admission and the
// producer filter call it too, so the three layers refuse alike. It logs
// nothing (admission calls it at gossip rate). The operator-key read raises
// the registry fault (transactionsDefinition.RaiseRegistryFault): call it
// under GuardLocalFault.
//
// The body is CheckStakingTransaction's at 731543a, moved unchanged - the
// same reads in the same order, each refusal returning its former log text
// (TestStakingRefusalMatchesFrozenCheck compares it with a frozen copy).
func StakingRefusal(tx transactionsDefinition.Transaction, staked int64, balance int64, height int64) error {
	return stakingRefusalUnder(tx, staked, balance, height, common.SigName(), common.SigName2())
}

// stakingRefusalUnder is StakingRefusal with the scheme names the two slots
// run as of the parent of the block at height (audit 2026-12-15): the block
// check passes its parent header's, StakingRefusal - pool admission and the
// producer filter, which judge on the tip - the tip's, which the process has
// installed. An operator's two keys must be of those schemes.
func stakingRefusalUnder(tx transactionsDefinition.Transaction, staked int64, balance int64, height int64, sigName, sigName2 string) error {
	fee, err := tx.CalcFee()
	if err != nil {
		return fmt.Errorf("invalid fee: %w", err)
	}
	amount := tx.TxData.Amount
	address := tx.GetSenderAddress()
	operational := len(tx.TxData.OptData) > 0
	// An operator including its own operational staking transaction is safe:
	// account.Stake sets OperationalAccount only when it is currently false, so a
	// redundant "operational" flag is a no-op. Rejecting it outright (as before)
	// blocked a validator from adding stake in its own block and prevented a new
	// operator from bootstrapping into operational status.
	total, ok := common.AddInt64Checked(fee, amount)
	if !ok || total == math.MinInt64 {
		return fmt.Errorf("fee+amount overflows")
	}
	// CheckBlockTransfers repeats this check for every transaction on the
	// same running balance; it stays here so this function judges a staking
	// transaction completely on its own.
	if left, ok := common.AddInt64Checked(balance, -total); !ok || left < 0 {
		return fmt.Errorf("not enough funds on account to cover fee and amount")
	}
	addressRecipient := tx.TxData.Recipient
	var n int
	if tx.GetLockedAmount() > 0 {
		n, err = account.IntDelegatedAccountFromAddress(tx.TxData.DelegatedAccountForLocking)
		if n <= 0 || n >= 256 || err != nil {
			return fmt.Errorf("DelegatedAccountForLocking must be a delegated account less than 256")
		}
	} else {
		n, err = account.IntDelegatedAccountFromAddress(addressRecipient)
	}
	if !account.SenderKnown(address.ByteValue, tx.StakeReleaseID()) {
		return fmt.Errorf("no account found in check staking transaction")
	}
	if n > 0 && n < 256 {
		if err := LockRefusal(tx); err != nil {
			return err
		}
		// The owner's own stake and unstake obey the rules Stake and Unstake
		// apply - pacing, locks - here already (F-TX-04).
		if !isThirdPartyLock(tx) {
			if err := account.StakeChangeRefusal(address.ByteValue, n, amount, height); err != nil {
				return err
			}
		}
		// If the sender intends to be an operator, verify both pubkeys are registered

		// Keys as of the parent block (S3-06): the check and apply passes see
		// different live registries (this block's own registrations land in
		// between), and the check used to be skipped altogether while syncing.
		// A failed read is a local fault, never a refusal (AUD5-3A-2).
		if operational && amount > 0 {
			has, kerr := pubkeys.HasOperatorKeysAsOf(tx.GetSenderAddress(), sigName, sigName2, height-1)
			transactionsDefinition.RaiseRegistryFault(kerr)
			if kerr != nil || !has {
				return fmt.Errorf("operator must have both primary and secondary pubkeys registered")
			}
		}
		if tx.GetLockedAmount() > 0 {

			if amount <= 0 {
				return fmt.Errorf("when locking no withdrawals allows")
			}

			if amount < common.MinStakingUser && amount > 0 {
				return fmt.Errorf("staking amount has to be larger than %d", common.MinStakingUser)
			}
			if tx.GetLockedAmount() > amount {
				return fmt.Errorf("locked amount has to be less or equal than %d", amount)
			}
			// The schedule rule the apply pass applies (stage 2C).
			if err := transactionsDefinition.LockScheduleRefusal(tx.GetLockedAmount(), tx.GetReleasePerBlock()); err != nil {
				return err
			}

		} else {
			accStaking := account.GetStakingEntry(n, address.ByteValue)
			// The amount's minimum depends on the transaction alone - the
			// apply pass, possibly at an escrow settlement much later, uses
			// the same (ProcessTransaction). The balance left is judged once,
			// on the entry as the block's earlier transactions leave it (a
			// lock paid in before counts), and may rest on the account
			// already being operational: a check-only rule.
			minStake := MinOwnStake(operational)
			minBalance := MinOwnStake(operational || accStaking.Operational)
			if amount < minStake && amount > 0 {
				return fmt.Errorf("staking amount has to be larger than %d", minStake)
			}
			left, ok := common.AddInt64Checked(staked, amount)
			if !ok || (left < minBalance && left != 0) {
				return fmt.Errorf("not enough staked balance. Staking has to be larger than %d: unstake everything or leave at least that much", minBalance)
			}
		}
	}
	if n >= 256 && n < 512 {

		rewards := account.Withdrawable(n%256, address.ByteValue)
		// Only a withdrawal exists: ProcessTransaction refuses a zero amount
		// and a positive one was applied without even charging its fee
		// (F-TX-02, F-TX-04).
		if amount >= 0 {
			return fmt.Errorf("a transaction to a reward account must withdraw (negative amount)")
		}
		if rewards+amount < 0 {
			return fmt.Errorf("not enough rewards balance. Rewards has to be larger than 0")
		}
	}
	return nil
}

// ProcessMultiSignAndEscrow applies the escrow/multisig settings tx carries
// in the block at height (stage 2C, spec section 4): recorded PENDING on the
// sender's own account, replacing any pending policy and restarting its
// week (account.SetPendingPolicy); they take force at the end of block
// height + RecoveryCommitMaturityBlocks - 1 (account.PromoteDuePolicies). A
// genesis transaction's settings (height 0) apply to its RECIPIENT, in force
// at once. Verify refuses what cannot apply; this refuses it again.
func ProcessMultiSignAndEscrow(tx transactionsDefinition.Transaction, height int64) error {
	if !tx.HasPolicyFields() {
		return nil
	}
	d := tx.TxData
	if err := account.PolicyShapeRefusal(d.EscrowTransactionsDelay, d.MultiSignNumber, d.MultiSignAddresses); err != nil {
		return err
	}
	if d.LockedAmount != 0 || len(d.Pubkey.GetBytes()) != 0 || tx.IsApproval() {
		return fmt.Errorf("a policy rides only on its own transaction")
	}
	if height == 0 {
		return account.UpdateAccount(d.Recipient.ByteValue, 0, func(a *account.Account) error {
			if a.PolicyInForce() {
				return fmt.Errorf("genesis account %s already has a policy", d.Recipient.GetHex())
			}
			a.TransactionDelay = d.EscrowTransactionsDelay
			a.MultiSignNumber = d.MultiSignNumber
			a.MultiSignAddresses = d.MultiSignAddresses
			return nil
		})
	}
	// Defence in depth for QWID-2026-05: escrow/multisig policy only ever
	// modifies the signer's own account. Verify enforces this at admission, but
	// the executor must not trust that a transaction reached it through the
	// current admission rules (old pools, sync replay, future rule drift).
	if !bytes.Equal(d.Recipient.GetBytes(), tx.TxParam.Sender.GetBytes()) {
		return fmt.Errorf("escrow/multisig policy may only modify the sender's own account")
	}
	return account.SetPendingPolicy(d.Recipient.ByteValue, d.EscrowTransactionsDelay, d.MultiSignNumber, d.MultiSignAddresses, height)
}

// ProcessTransaction applies tx in the block at height without that block's
// parent in reach (tests and tools): a lock it makes counts as signed by
// both slots (lockSlots). Block application uses processTransactionAfter.
func ProcessTransaction(tx transactionsDefinition.Transaction, height int64, blockTime int64) error {
	return processTransactionAfter(tx, height, blockTime, nil)
}

// lockSlots is the slot mask recorded with a lock tx makes in the block at
// height on lastBlock (stage 2C, spec section 5): what the signature
// authorises (signerSlots, the mask key registrations record). A genesis
// lock (height 0) carries 0 - never voided; without the parent the mask errs
// to voiding.
func lockSlots(tx transactionsDefinition.Transaction, height int64, lastBlock *Block) byte {
	if height == 0 {
		return pubkeys.NotVoidable
	}
	if lastBlock == nil {
		return pubkeys.BothSlots
	}
	return signerSlots(tx, height, *lastBlock, "the lock of "+tx.Hash.GetHex())
}

// processTransactionAfter is ProcessTransaction in the block at height whose
// parent is lastBlock (nil: unknown).
func processTransactionAfter(tx transactionsDefinition.Transaction, height int64, blockTime int64, lastBlock *Block) error {
	fee, err := tx.CalcFee()
	if err != nil {
		return err
	}
	if err := chargePolicyFee(&tx, fee, height); err != nil {
		return err
	}
	if handled, err := processRecoveryTransaction(tx, height, fee); handled {
		return err
	}
	amount := tx.TxData.Amount
	operational := len(tx.TxData.OptData) > 0
	address := tx.GetSenderAddress()
	account.AddTransactionsSender(address.ByteValue, tx.GetHash())
	addressRecipient := tx.TxData.Recipient
	account.AddTransactionsRecipient(addressRecipient.ByteValue, tx.GetHash())
	if targetHash, isCancellation := tx.CancellationTarget(); isCancellation {
		if _, err := validateEscrowCancellation(tx, height); err != nil {
			return err
		}
		if err := AddBalance(address.ByteValue, -fee); err != nil {
			return err
		}
		leaveEscrow(targetHash.GetBytes())
		transactionsPool.PoolTxEscrow.BanTransactionByHash(targetHash.GetBytes())
		// Record that the target was annulled. Removing it from the escrow pool
		// makes it indistinguishable from a settled transfer afterwards, so
		// without this marker the reversed amount keeps being reported as
		// confirmed and the account's history does not add up.
		markVoided(targetHash.GetBytes(), height, common.VoidedCancelled)
		return nil
	}
	var n int
	if tx.GetLockedAmount() > 0 {
		n, err = account.IntDelegatedAccountFromAddress(tx.TxData.DelegatedAccountForLocking)
		if n <= 0 || n >= 256 || err != nil {
			return fmt.Errorf("DelegatedAccountForLocking must be a delegated account less than 256: ProcessTransaction")
		}
	} else {
		n, err = account.IntDelegatedAccountFromAddress(addressRecipient)
	}
	if err == nil { // this is delegated account
		if n > 0 && n < 256 { // this is staking transaction
			if err := LockRefusal(tx); err != nil {
				return err
			}

			if tx.GetLockedAmount() > 0 {
				if amount >= common.MinStakingUser {
					var err error
					slots := lockSlots(tx, height, lastBlock)
					if height == 0 {
						// A genesis lock belongs to the staker itself
						// (stage 2C): it counts as its own stake.
						err = account.StakeLockedFor(addressRecipient.ByteValue, addressRecipient.ByteValue, n, amount, tx.GetLockedAmount(), tx.GetReleasePerBlock(), height, blockTime, slots)
					} else if bytes.Equal(addressRecipient.GetBytes(), address.GetBytes()) {
						err = account.StakeLocked(addressRecipient.ByteValue, n, amount, tx.GetLockedAmount(), tx.GetReleasePerBlock(), height, blockTime, operational, slots)
					} else {
						// S4-07: a lock paid into someone else's account
						err = account.StakeLockedFor(addressRecipient.ByteValue, address.ByteValue, n, amount, tx.GetLockedAmount(), tx.GetReleasePerBlock(), height, blockTime, slots)
					}
					if err != nil {
						return err
					}
				} else {
					return fmt.Errorf("wrong amount in locking: ProcessTransaction")
				}
				err = AddBalance(address.ByteValue, -fee-amount)
				if err != nil {
					return err
				}
			} else {
				// The minimum CheckStakingTransaction applied, from the
				// transaction alone.
				if amount >= MinOwnStake(operational) {
					err := account.Stake(address.ByteValue, n, amount, height, blockTime, operational)
					if err != nil {
						return err
					}
				} else if amount < 0 {
					err := account.Unstake(address.ByteValue, n, amount, height, blockTime)
					if err != nil {
						return err
					}

				} else {
					return fmt.Errorf("wrong amount in staking/unstaking: ProcessTransaction")
				}
				err = AddBalance(address.ByteValue, -fee-amount)
				if err != nil {
					return err
				}
			}
			// No policy rides on a staking transaction (stage 2C): Verify
			// refuses one, and nothing applies it here.
		}
		if n >= 256 && n < 512 { // this is reward withdrawal transaction

			if amount >= 0 {
				return fmt.Errorf("a reward withdrawal requires a negative amount")
			}
			err := account.WithdrawReward(address.ByteValue, n%256, amount, height)
			if err != nil {
				return err
			}
			err = AddBalance(address.ByteValue, -fee)
			if err != nil {
				return err
			}
		}
		if n >= 512 { // DEX operation - deduct gas fee from sender
			err = AddBalance(address.ByteValue, -fee)
			if err != nil {
				return err
			}
		}
	} else { // this is not delegated account so standard transaction

		senderAcc := account.GetAccount(address.ByteValue, height)
		if !account.SenderKnown(address.ByteValue, 0) {
			return fmt.Errorf("no account found")
		}
		// S4-02: an escrow account's outgoing transfer is ALWAYS held at
		// inclusion; the delay counts from this block (tx.Height is reset
		// to it below). Testing the signer-chosen tx.Height let a key thief
		// back-date the transfer and skip the cancellation window.
		// A transfer that cannot be held must not be charged and lost (audit
		// 2026-11-12 F-POOL-01): it fails, and the block check keeps it out.
		// The committed spare's own pure registration is never held (N3,
		// transactionsDefinition.HeldPoolOf): its key registered with the
		// block (ProcessBlockPubKey) and it moves nothing.
		pureRegistration := tx.IsPureRegistration() && len(tx.TxData.Pubkey.GetBytes()) > 0
		if pureRegistration {
			// Amount 0 to itself: nothing to move or hold; the fee below.
		} else if senderAcc.TransactionDelay > 0 && bytes.Equal(tx.TxParam.MultiSignTx.GetBytes(), ZerosHash) {
			tx.Height = height
			if !transactionsPool.AddEscrowTransaction(tx) {
				return fmt.Errorf("%w: escrow transfer %x", errPendingPoolFull, tx.Hash.GetBytes()[:8])
			}
			// Its inclusion, from the block being applied: what a credit
			// record will carry (creditEscrow), never read back by height.
			if height > 0 && blockTime > 0 {
				account.SetEscrowCredit([32]byte(tx.Hash), account.EscrowCredit{Included: height, IncludedTime: blockTime})
			}

		} else if senderAcc.MultiSignNumber > 0 && bytes.Equal(tx.TxParam.MultiSignTx.GetBytes(), ZerosHash) {
			tx.Height = height
			if !transactionsPool.AddMultiSignTransaction(tx) {
				return fmt.Errorf("%w: multisig transfer %x", errPendingPoolFull, tx.Hash.GetBytes()[:8])
			}
		} else {
			if bytes.Equal(tx.TxParam.MultiSignTx.GetBytes(), ZerosHash) == false {
				if !transactionsPool.AddMultiSignTransaction(tx) {
					return fmt.Errorf("%w: multisig approval %x", errPendingPoolFull, tx.Hash.GetBytes()[:8])
				}
			}
			// DB-C2: for contract-call txs the EVM already moved Amount as
			// msg.value; the native path must not move it again. Non-contract
			// (plain) transfers move natively as before.
			if !isContractCallTx(tx, senderAcc, height) {
				err = AddBalance(address.ByteValue, -amount)
				if err != nil {
					return err
				}
				err = AddBalance(addressRecipient.ByteValue, amount)
				if err != nil {
					return err
				}
			}
		}
		// escrow tx and multisigned should be paid fee upfront
		err = AddBalance(address.ByteValue, -fee)
		if err != nil {
			return err
		}

		applyAccountPolicy(tx, height)
	}
	return nil
}

// applyAccountPolicy applies a transaction's escrow/multisig settings, or a
// policy cancel (stage 2C). A change that cannot apply - the account has a
// policy in force - is dropped: the transaction stays in the block, its fee
// paid and everything else it does done. Failing here used to invalidate the
// whole block, which every node had already received (audit 2026-11-12
// F-TX-04). Two policy transactions, or a policy and a cancel, of one sender
// in one block apply in block order: the last one wins.
//
// A cancel clears the pending policy of a plain account; with nothing
// pending it does nothing, its fee paid. From an account with a policy in
// force it is a self transfer of nothing, held like any other, and clears
// nothing - such an account never has a policy pending.
func applyAccountPolicy(tx transactionsDefinition.Transaction, height int64) {
	if transactionsDefinition.IsPolicyCancel(tx) {
		sender := tx.GetSenderAddress()
		if !account.GetAccount(sender.ByteValue, height).PolicyInForce() &&
			account.CancelPendingPolicy(sender.ByteValue, height) {
			logger.GetLogger().Printf("transaction %x: pending account policy of %s cancelled", tx.Hash.GetBytes()[:8], sender.GetHex())
		}
		return
	}
	if err := ProcessMultiSignAndEscrow(tx, height); err != nil {
		logger.GetLogger().Printf("transaction %x: account policy not changed: %v", tx.Hash.GetBytes()[:8], err)
	}
}

// A missing owner cannot authorize a further approval to trigger expiry.
func expireAbsentMultisigSenders(height int64) {
	pool := transactionsPool.PoolTxMultiSign
	if pool == nil || height <= common.MaxTransactionInMultiSigPool {
		return
	}
	// Walk by pointer: copy only the hash and sender of each main transaction
	// past its window. Whether its owner is stored is read outside the pool
	// lock, and only a transfer that expires is copied (with its group).
	refs := pool.MainRefs(func(tx *transactionsDefinition.Transaction) bool {
		return height-tx.Height > common.MaxTransactionInMultiSigPool
	})
	if len(refs) == 0 {
		return
	}
	stored := map[[common.AddressLength]byte]bool{}
	var expired []common.Hash
	for _, ref := range refs {
		known, ok := stored[ref.Sender]
		if !ok {
			known = account.AccountStored(ref.Sender)
			stored[ref.Sender] = known
		}
		if !known {
			expired = append(expired, ref.Hash)
		}
	}
	if len(expired) == 0 {
		return
	}
	var hashes []common.Hash
	for _, main := range expired {
		for _, t := range multiSigGroup(main) {
			hashes = append(hashes, t.Hash)
		}
	}
	sort.Slice(hashes, func(i, j int) bool { return bytes.Compare(hashes[i][:], hashes[j][:]) < 0 })
	transactionsPool.ResumePendingPoolJournal(height)
	defer transactionsPool.EndPendingPoolJournal()
	for _, hash := range hashes {
		transactionsPool.RemoveMultiSignTransaction(hash[:])
		markVoided(hash[:], height, common.VoidedExpired)
	}
}

func ProcessTransactionsMultiSign(tx transactionsDefinition.Transaction, height int64, tree *transactionsPool.MerkleTree) error {
	// INVARIANT (EVM Phase 3a / DB-C2): matured txs settled here move value
	// natively and UNCONDITIONALLY. This is correct only because these pooled
	// txs are never re-added to a block's TransactionsHashes and therefore never
	// re-dispatched through EvaluateSCForBlock — so the EVM never moves their
	// value. If block assembly ever re-includes a pooled tx hash, this native
	// settlement plus the EVM entry-value move (blocks/evaluate.go) would
	// DOUBLE-MOVE the amount. Do not break that invariant.

	if bytes.Equal(tx.TxParam.MultiSignTx.GetBytes(), ZerosHash) {
		return nil
	}

	// The group of the transaction tx names: it and the approvals naming its
	// full hash (RF-1). Whatever else shares its 8-byte pool key is another
	// group and is neither counted nor touched here.
	group := multiSigGroup(tx.TxParam.MultiSignTx)

	// NOTE: found must be an explicit flag. The previous detection - checking
	// len(mainTx.GetBytes()) == 0 - was dead code: a zero-value Transaction
	// serializes to ~290 bytes, so a missing main tx slipped through with
	// Height 0 and hit the expiry branch below, which reported the same
	// message and permanently rejected the block.
	mainTx := transactionsDefinition.Transaction{}
	mainFound := false
	for _, t := range group {
		if t.Hash == tx.TxParam.MultiSignTx {
			mainTx = t
			mainFound = true
			break
		}
	}

	// From here on an approval that cannot take effect is NOT a block error
	// (audit 2026-11-12 F-TX-04): it stays in the block with its fee paid and
	// does nothing. Anyone can send an approval naming any hash, and the block
	// check cannot see what this function finds, so an error here let one
	// transaction invalidate a block every node had already received.
	//
	// Nothing pending under that hash - the transaction settled, was voided
	// or expired, or never was held: the approval alone leaves. Its
	// transaction is not reloaded from the transaction archive (RF-1,
	// protocol 3F-4). That fallback (loadMultiSignMainTx) was added when a
	// restart lost the pool and a block carrying an approval could never
	// apply; it no longer can: the multisig pool is persisted with every
	// change (AddMultiSignTransaction, RemoveMultiSignTransaction) and
	// reloaded at start-up (LoadMultiSignPoolFromDB, cmd/mining), each change
	// is journalled under its block (BeginPendingPoolJournal) and undone by a
	// rewind and by start-up's rollback (UndoPendingPoolsAbove), the pool
	// never evicts (the block check refuses a transaction it could not hold,
	// FreeSlots), and the block check refuses an approval naming no pending
	// transaction by its full hash (heldTxRefusal) - so a node holding the
	// chain's pool finds every transaction a valid approval names, and one
	// whose pool lacks it refuses the block at the check, before this runs.
	// The fallback was reached only by a surplus approval in the block that
	// settled its transaction and by a staking or reward transaction naming
	// a hash (refused since, ApprovalShapeRefusal): it put a settled
	// transaction back pending and settled it again on the approvals left in
	// the pool.
	if !mainFound {
		transactionsPool.RemoveMultiSignTransaction(tx.Hash.GetBytes())
		markVoided(tx.Hash.GetBytes(), height, common.VoidedExpired)
		logger.GetLogger().Printf("approval %x names no pending multisig transaction %x - ignored",
			tx.Hash.GetBytes()[:8], tx.TxParam.MultiSignTx.GetBytes()[:8])
		return nil
	}

	// remove transactions related to main if more than a week in pool
	if height-mainTx.GetHeight() > common.MaxTransactionInMultiSigPool {
		for _, t := range group {
			transactionsPool.RemoveMultiSignTransaction(t.Hash.GetBytes())
			// Mark every entry, the main transaction and its approvals alike.
			// Once they leave the pool nothing distinguishes them from settled
			// transactions, and an approval for a transfer that never happened
			// has no more effect than the transfer itself.
			markVoided(t.Hash.GetBytes(), height, common.VoidedExpired)
		}
		transactionsPool.RemoveMultiSignTransaction(tx.Hash.GetBytes())
		markVoided(tx.Hash.GetBytes(), height, common.VoidedExpired)
		logger.GetLogger().Printf("main transaction %x expired in multi signature pool - approval ignored", mainTx.Hash.GetBytes()[:8])
		return nil
	}

	sender := mainTx.TxParam.Sender.ByteValue
	if !account.AccountStored(sender) {
		// No persisted signer policy can authorize this group. Keep it
		// pending within the expiry window checked above.
		return nil
	}
	acc := account.GetAccount(sender, height)
	if len(group) < int(acc.MultiSignNumber) {
		// Silent: waiting for signatures is what a multisig transaction DOES,
		// and this fires for every pending entry on every block. The state is
		// visible where it belongs — in the transaction's reported status — and
		// the outcome that is genuinely news, expiry after a week, is logged
		// above as an error.
		return nil
	}
	// Counting lives in CountMultiSignApprovals so the rule exists once. The
	// loop that used to be inlined here tracked outstanding signers with
	// acc.MultiSignAddresses[:], which shares its backing array with the
	// account in the global map; removing a matched signer shifted elements
	// inside that array and rewrote the account's authorised-signer list.
	// [A B C] became [A C C] — B could no longer approve anything and C
	// occupied two slots, so one address could satisfy two approvals.
	numApprovals, _ := CountMultiSignApprovals(mainTx, group)
	if numApprovals < int(acc.MultiSignNumber) {
		// Same steady state as above, reached by the stricter count.
		return nil
	}

	// transaction should be executed

	amount := mainTx.TxData.Amount
	address := mainTx.GetSenderAddress()
	addressRecipient := mainTx.TxData.Recipient
	var err error
	var n int
	if mainTx.GetLockedAmount() > 0 {
		n, err = account.IntDelegatedAccountFromAddress(mainTx.TxData.DelegatedAccountForLocking)
		if n <= 0 || n >= 256 || err != nil {
			return fmt.Errorf("DelegatedAccountForLocking must be a delegated account less than 256: ProcessTransaction")
		}
	} else {
		n, err = account.IntDelegatedAccountFromAddress(addressRecipient)
	}
	if err == nil { // delegated account any transfer should be processed for staking unstaking and reward withdrawal
		return nil
	} else { // this is not delegated account so standard transaction

		if acc.TransactionDelay > 0 && mainTx.GetHeight()+acc.TransactionDelay > height {
			return fmt.Errorf("transaction should not be executed, should be delayed %v", mainTx.Hash.GetHex())
		} else {
			// It settles once: the whole group leaves the pool here, the
			// transaction and every approval naming it (RF-1, RF-13), through
			// the pending-pool journal, so a rewind brings it back. Only the
			// transaction left before; its approvals stayed for good, and a
			// later approval found them and settled it again.
			for _, t := range group {
				transactionsPool.RemoveMultiSignTransaction(t.Hash.GetBytes())
			}
			// The window not used is paid back (F-POOL-01).
			refundUnusedHold(mainTx, acc, height)
			if mainTx.IsCommitmentRegistration() {
				// Approved: the commitment change takes effect, its maturity
				// counting from here.
				return settleCommitment(mainTx, height)
			}
			err = AddBalance(address.ByteValue, -amount)
			if err != nil {
				// The account no longer holds the amount: nothing is reserved
				// when the main transaction is pooled. The transfer is void -
				// its group left the pool above - and the block goes on
				// (F-TX-04).
				markVoided(mainTx.Hash.GetBytes(), height, common.VoidedExpired)
				logger.GetLogger().Printf("multisig transfer %x voided at settlement: %v", mainTx.Hash.GetBytes()[:8], err)
				return nil
			}

			// amount is always >= 0, so no error here will be
			err = AddBalance(addressRecipient.ByteValue, amount)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func ProcessTransactionsEscrow(height, blockTime int64, tree *transactionsPool.MerkleTree) error {
	// INVARIANT (EVM Phase 3a / DB-C2): matured txs settled here move value
	// natively and UNCONDITIONALLY. This is correct only because these pooled
	// txs are never re-added to a block's TransactionsHashes and therefore never
	// re-dispatched through EvaluateSCForBlock — so the EVM never moves their
	// value. If block assembly ever re-includes a pooled tx hash, this native
	// settlement plus the EVM entry-value move (blocks/evaluate.go) would
	// DOUBLE-MOVE the amount. Do not break that invariant.

	// Walk the queue by pointer and copy only the entries the current rule
	// finds due: the pool's priority filter (priority <= height), then the
	// same post-filter as before. A due entry is copied; one that is not is
	// left in the queue and judged again next block. Nothing is remembered
	// between blocks: the settlement set is consensus, and caching a deferral
	// would follow an invariant a later change could break.
	pool := transactionsPool.PoolTxEscrow

	// Counted, not narrated. This loop used to emit three to five lines PER
	// TRANSACTION, and it walked the whole escrow pool — up to
	// MaxTransactionInPool entries — on EVERY block, whether or not anything is
	// due. At any real escrow throughput that is hundreds of thousands of lines
	// per block, and since the logger writes synchronously it was contending
	// with block production itself.
	//
	// The per-transaction facts are all recoverable from the transaction
	// itself; what an operator cannot reconstruct is how the batch was
	// disposed of, so that is what gets reported.
	var settled, notReady, movedToMultisig, delegatedSkipped, failed, looked int
	var settledAmount int64

	// RF-12: the entries that settle nothing - a lock naming no delegated
	// account, a transfer to a delegated account, one not due yet - are
	// counted and set aside first, and only the due ones are sorted and
	// settled. Setting one aside touches nothing but its counter, and the
	// delay in force cannot change during this call (a policy in force is
	// never changed; a pending one takes force at the end of the block), so
	// the same entries settle in the same order. The delay is read once per
	// sender; balances are read where they are spent.
	delays := map[[common.AddressLength]byte]int64{}
	due := pool.CopyMatching(common.MaxTransactionInPool, func(tx *transactionsDefinition.Transaction, priority int64) bool {
		if priority > height {
			return false
		}
		looked++
		if tx.GetLockedAmount() > 0 {
			n, err := account.IntDelegatedAccountFromAddress(tx.TxData.DelegatedAccountForLocking)
			if n <= 0 || n >= 256 || err != nil {
				// AUD5-STATE-04: a failed entry is skipped (it stays in the
				// pool, as before); it no longer ends the batch, so what
				// settles does not depend on its position.
				failed++
			} else {
				delegatedSkipped++
			}
			return false
		}
		if _, err := account.IntDelegatedAccountFromAddress(tx.TxData.Recipient); err == nil {
			// AC-M7: a transfer to a delegated account (staking, unstaking,
			// reward withdrawal) is skipped and the batch goes on. The
			// previous `return nil` abandoned all remaining escrow
			// transactions on the first delegated-account match.
			delegatedSkipped++
			return false
		}
		// Escrow settlement judges an absent sender on the default account.
		sender := tx.GetSenderAddress().ByteValue
		delay, read := delays[sender]
		if !read {
			delay = account.GetAccount(sender, height).TransactionDelay
			delays[sender] = delay
		}
		if delay > 0 && tx.GetHeight()+delay > height && bytes.Equal(tx.TxParam.MultiSignTx.GetBytes(), ZerosHash) {
			// Skip this one and keep going (AC-M7). Returning here abandoned
			// every remaining entry in the batch, and the pool is a max-heap
			// keyed on the height an entry was pooled at, so the newest — and
			// therefore least mature — transaction is served first. One fresh
			// escrow transfer was enough to hold every older, already due
			// transfer past its promised delay.
			notReady++
			return false
		}
		return true
	})
	// AUD5-STATE-04: the pool hands its entries out in heap-array order, which
	// depends on insertion order - block order on a continuous node, DB-key
	// order after a restart. Settle in an order taken from chain data only.
	sortEscrowSettlementOrder(due)

	for _, tx := range due {
		amount := tx.TxData.Amount
		address := tx.GetSenderAddress()
		addressRecipient := tx.TxData.Recipient
		var err error
		senderAcc := account.GetAccount(address.ByteValue, height)
		if senderAcc.MultiSignNumber > 0 && bytes.Equal(tx.TxParam.MultiSignTx.GetBytes(), ZerosHash) {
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

	// Silence when nothing happened. A pool full of entries that are merely not
	// due yet is the steady state between settlements, repeated every ten
	// seconds; reporting it says only that time passed.
	if settled > 0 || movedToMultisig > 0 || delegatedSkipped > 0 || failed > 0 {
		logger.GetLogger().Printf("escrow at height %d: %d settled (%d total), %d moved to multisig, %d skipped as delegated, %d failed, %d not due yet (%d in pool)",
			height, settled, settledAmount, movedToMultisig, delegatedSkipped, failed, notReady, looked)
	}
	return nil
}

// sortEscrowSettlementOrder puts the due escrow entries in settlement order:
// ascending by the transaction's Height, then by hash bytes (AUD5-STATE-04).
// Both are chain data, so a continuous node, a restarted node and a node that
// rewound across the settlement block settle in the same order, whatever the
// pool's insertion order. Consensus rule: when an entry fails, the order
// decides which of one sender's co-maturing transfers are paid.
func sortEscrowSettlementOrder(txs []transactionsDefinition.Transaction) {
	sort.SliceStable(txs, func(i, j int) bool {
		if txs[i].GetHeight() != txs[j].GetHeight() {
			return txs[i].GetHeight() < txs[j].GetHeight()
		}
		return bytes.Compare(txs[i].Hash.GetBytes(), txs[j].Hash.GetBytes()) < 0
	})
}

// MinOwnStake is the smallest own, unlocked stake - and the smallest staked
// balance left after one - in a delegated account: MinStakingUser, or with
// attestations on MinStakingForAttester for an operational staker, so the
// operator of an account outside the top 128 can attest with little
// (docs/SPEC_attestation_difficulty.md). Locks keep MinStakingUser.
func MinOwnStake(operational bool) int64 {
	if operational && common.AttestationsEnabled() && common.MinStakingForAttester < common.MinStakingUser {
		return common.MinStakingForAttester
	}
	return common.MinStakingUser
}
