package keyactions

// Stage 2C in the front ends (web UI, website, Qt wallet): the texts and
// views of operators, account policies and stake locks, built here so every
// front end says the same thing and the logic is tested outside any GUI.
// Nothing here sends; the views read only what RPC VALS, ACCT and ACCS
// already carry.

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// BlocksText is a block count with its approximate time: "8640 blocks
// (~1 day)".
func BlocksText(n int64) string {
	return fmt.Sprintf("%d blocks (~%s)", n, approxDuration(n*int64(common.BlockTimeInterval)))
}

func approxDuration(seconds int64) string {
	units := []struct {
		name string
		secs int64
	}{
		{"year", 365 * 86400}, {"week", 7 * 86400}, {"day", 86400}, {"hour", 3600}, {"minute", 60},
	}
	for _, u := range units {
		if seconds >= u.secs {
			v := (seconds + u.secs/2) / u.secs
			if v == 1 {
				return "1 " + u.name
			}
			return fmt.Sprintf("%d %ss", v, u.name)
		}
	}
	return fmt.Sprintf("%d seconds", seconds)
}

// Texts the front ends show beside their forms.
var (
	// OperatorCheckboxText labels the "Intend to be an Operator" flag.
	OperatorCheckboxText = "Intend to be an Operator (normally takes effect " + BlocksText(common.OperatorChangeDelayBlocks) +
		" after it is recorded; at once on an account with no operator and no other stake)"
	// OperatorFlagNote explains the flag (spec section 1): a change already
	// pending while the operator holds no operational stake keeps its clock.
	OperatorFlagNote = "The operational staker with the largest own stake becomes the delegated account's operator, " +
		"normally " + BlocksText(common.OperatorChangeDelayBlocks) + " after the change is recorded; at once on an " +
		"account with no operator and no other stake, and sooner when a change is already pending and the current " +
		"operator holds no operational stake. Stake another address locked for you does not count while it is locked."
	// LockBoundNote explains the lock schedule rule.
	LockBoundNote = fmt.Sprintf("A lock needs a release per block: it must release in full within %s, so the "+
		"release per block is at least the locked amount / %d. There are no permanent locks.",
		BlocksText(common.MaxLockBlocks), common.MaxLockBlocks)
	// ThirdPartyLockNote explains a lock into another address's stake
	// (a vesting grant, say).
	ThirdPartyLockNote = "A lock into another address's stake records you as its sender. While locked it does not " +
		"count toward that address's operatorship. If the signature scheme that signs it, or one vouching for its signing " +
		"key, is marked as broken within " + BlocksText(common.RecoveryCommitMaturityBlocks) + " of the lock, the part " +
		"still locked returns to you."
	// PolicyMaturityNote explains when an escrow or multisig policy takes
	// force.
	PolicyMaturityNote = "A new escrow or multisig policy takes force " +
		BlocksText(common.RecoveryCommitMaturityBlocks) + " after the block that records it; until then the account " +
		"stays a plain account. A newer policy transaction replaces the pending one and restarts the wait, and a " +
		"block that marks a signature scheme as broken voids it. A policy in force cannot be changed."
	// PolicyPooledTransferWarning: a transfer sent while the policy is
	// pending carries no hold fee and is dropped if still pooled when the
	// policy takes force.
	PolicyPooledTransferWarning = "A transfer sent from this account while the policy is pending and still waiting " +
		"in the pool when it takes force is dropped (it carries no hold fee): send it again afterwards."
	// PolicyHoldFeeNote: the hold fee follows the policy in force.
	PolicyHoldFeeNote = "Fees follow the policy in force until the pending one matures."
)

// UITexts are the texts above by name, for a page that shows them (the web
// UI serves them with the account, so they come from these constants).
func UITexts() map[string]string {
	return map[string]string{
		"operatorCheckbox":     OperatorCheckboxText,
		"operatorFlag":         OperatorFlagNote,
		"lockBound":            LockBoundNote,
		"thirdPartyLock":       ThirdPartyLockNote,
		"policyMaturity":       PolicyMaturityNote,
		"policyPooledTransfer": PolicyPooledTransferWarning,
		"policyHoldFee":        PolicyHoldFeeNote,
	}
}

// PendingPolicy is an account policy waiting to take force (ACCT's pending
// fields).
type PendingPolicy struct {
	EscrowDelay        int64    `json:"escrowDelay,omitempty"`
	MultiSignNumber    uint8    `json:"multiSignNumber,omitempty"`
	MultiSignAddresses []string `json:"multiSignAddresses,omitempty"`
	RecordedAt         int64    `json:"recordedAt"`
	TakesForceAt       int64    `json:"takesForceAt"`
	Note               string   `json:"note"`
}

// PendingPolicyOf is acc's pending policy, nil when none waits.
func PendingPolicyOf(acc account.Account) *PendingPolicy {
	if !acc.HasPendingPolicy() {
		return nil
	}
	p := &PendingPolicy{
		EscrowDelay:     acc.PendingTransactionDelay,
		MultiSignNumber: acc.PendingMultiSignNumber,
		RecordedAt:      acc.PolicyPendingHeight,
		TakesForceAt:    account.PolicyTakesForceAt(acc),
	}
	for _, a := range acc.PendingMultiSignAddresses {
		p.MultiSignAddresses = append(p.MultiSignAddresses, hex.EncodeToString(a[:]))
	}
	what := fmt.Sprintf("escrow delay %s", BlocksText(p.EscrowDelay))
	if p.MultiSignNumber > 0 {
		what = fmt.Sprintf("multisig, %d of %d signers", p.MultiSignNumber, len(p.MultiSignAddresses))
	}
	p.Note = fmt.Sprintf("Pending policy: %s, recorded in block %d, takes force at block %d. %s %s "+
		"It can be cancelled until then.", what, p.RecordedAt, p.TakesForceAt, PolicyPooledTransferWarning, PolicyHoldFeeNote)
	return p
}

// PolicyRefusal judges a policy a front end is about to send, with the
// node's words (account.PolicyShapeRefusal); number is the form's value
// before it is narrowed to a byte.
func PolicyRefusal(delay int64, number int, signers [][common.AddressLength]byte) error {
	if number < 0 || number > 255 {
		return fmt.Errorf("multisig approvals must be between 0 and 255, not %d", number)
	}
	return account.PolicyShapeRefusal(delay, uint8(number), signers)
}

// PolicyCancel is the hashed, unsigned transaction that cancels sender's
// pending policy (transactionsDefinition.IsPolicyCancel), for a block after
// height.
func PolicyCancel(sender common.Address, height int64) (transactionsDefinition.Transaction, error) {
	tx := transactionsDefinition.Transaction{
		TxData: transactionsDefinition.TxData{
			Recipient: sender,
			OptData:   append([]byte{}, common.PolicyCancelMarker...),
		},
		TxParam: transactionsDefinition.TxParam{
			ChainID:     common.GetChainID(),
			Sender:      sender,
			SendingTime: common.GetCurrentTimeStampInSecond(),
			Nonce:       common.RandomNonce(),
		},
		GasPrice: int64(rand.Intn(0x0000000f)) + 1,
		Height:   height,
	}
	tx.GasUsage = tx.GasUsageEstimate()
	if err := tx.CalcHashAndSet(); err != nil {
		return transactionsDefinition.Transaction{}, fmt.Errorf("failed to calculate hash: %w", err)
	}
	return tx, nil
}

// OperatorInfo is RPC VALS's word on one delegated account: its operator for
// the next block ("" when none) and a recorded change (PendingFrom 0 when
// none; PendingOperator all zeros: the change is to no operator).
type OperatorInfo struct {
	Operator        string
	PendingOperator string
	PendingFrom     int64
}

// ParseVALS reads the node's VALS reply, keyed by delegated account.
func ParseVALS(reply []byte) (map[int]OperatorInfo, error) {
	var resp struct {
		Validators *[]struct {
			ID                     int    `json:"id"`
			OperatorAddress        string `json:"operatorAddress"`
			IsOperational          bool   `json:"isOperational"`
			PendingOperatorAddress string `json:"pendingOperatorAddress"`
			PendingOperatorFrom    int64  `json:"pendingOperatorFrom"`
		} `json:"validators"`
	}
	if err := json.Unmarshal(reply, &resp); err != nil {
		return nil, fmt.Errorf("unreadable VALS reply: %w", err)
	}
	if resp.Validators == nil {
		return nil, fmt.Errorf("VALS reply without validators: %.80q", reply)
	}
	out := make(map[int]OperatorInfo, len(*resp.Validators))
	for _, v := range *resp.Validators {
		info := OperatorInfo{PendingFrom: v.PendingOperatorFrom}
		if !isZeroHex(v.OperatorAddress) {
			info.Operator = v.OperatorAddress
		}
		if v.PendingOperatorFrom != 0 {
			info.PendingOperator = v.PendingOperatorAddress
		}
		out[v.ID] = info
	}
	return out, nil
}

func isZeroHex(h string) bool {
	b, err := hex.DecodeString(h)
	if err != nil || len(b) == 0 {
		return true
	}
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// LockInfo is one stake lock still holding coins.
type LockInfo struct {
	Sender string `json:"sender"`
	// Own: the staker locked its own coins (or the lock is from genesis).
	Own             bool    `json:"own"`
	Remaining       int64   `json:"-"`
	RemainingQWD    float64 `json:"remaining"`
	ReleasePerBlock float64 `json:"releasePerBlock"`
	// ReleasedAt is the first block at which nothing is locked.
	ReleasedAt int64 `json:"releasedAt"`
	// ReturnableUntil: for a third-party lock signed by a scheme (not
	// genesis), a block before this one that marks that scheme as broken
	// returns the part still locked to the sender; 0 otherwise.
	ReturnableUntil int64  `json:"returnableUntil,omitempty"`
	Note            string `json:"note,omitempty"`
}

// StakePosition is the staker's entry in one delegated account.
type StakePosition struct {
	DelegatedAccount    int
	DelegatedAddress    string
	Staked              int64
	Rewards             int64
	Locked              int64 // what the node says is still locked
	Locks               []LockInfo
	Operator            string // "" when the account has none
	PendingOperator     string // all zeros: the change is to no operator
	PendingOperatorFrom int64  // 0 when no change is recorded
	OperatorNote        string
}

// StakePositions reads the node's ACCS reply for a staker: one position per
// non-empty entry, its locks as of height (every lock when height <= 0) and,
// from ops (ParseVALS; may be nil), the account's operator. An unreadable
// reply gives none.
func StakePositions(accsReply []byte, height int64, ops map[int]OperatorInfo) []StakePosition {
	var out []StakePosition
	if len(accsReply) < 4 || string(accsReply) == "Timeout" {
		return out
	}
	count := int(common.GetInt32FromByte(accsReply[:4]))
	b := accsReply[4:]
	for j := 0; j < count; j++ {
		blob, rest, err := common.BytesWithLenToBytes(b)
		if err != nil {
			break
		}
		b = rest
		if len(blob) < 8 {
			continue
		}
		var sa account.StakingAccount
		if err := sa.Unmarshal(blob[:len(blob)-8]); err != nil {
			continue
		}
		if sa.StakedBalance <= 0 && sa.StakingRewards <= 0 {
			continue
		}
		da := common.Address{}
		_ = da.Init(sa.DelegatedAccount[:])
		n, err := account.IntDelegatedAccountFromAddress(da)
		if err != nil || n < 1 || n > 255 {
			continue
		}
		p := StakePosition{
			DelegatedAccount: n,
			DelegatedAddress: da.GetHex(),
			Staked:           sa.StakedBalance,
			Rewards:          sa.StakingRewards,
			Locked:           common.GetInt64FromByte(blob[len(blob)-8:]),
			Locks:            lockInfos(&sa, height),
		}
		// Only what the node said: VALS omits an account without stake.
		if op, ok := ops[n]; ok {
			p.Operator, p.PendingOperator, p.PendingOperatorFrom = op.Operator, op.PendingOperator, op.PendingFrom
			p.OperatorNote = operatorNote(op)
		}
		out = append(out, p)
	}
	return out
}

func lockInfos(sa *account.StakingAccount, height int64) []LockInfo {
	var out []LockInfo
	for i := range sa.LockedAmount {
		if i >= len(sa.ReleasePerBlock) || i >= len(sa.LockedInitBlock) {
			break
		}
		remaining := sa.LockedAmount[i]
		if height > 0 {
			remaining = sa.LockedRemainder(i, height)
		}
		if remaining <= 0 {
			continue
		}
		sender := sa.LockSenderOf(i)
		init, release := sa.LockedInitBlock[i], sa.ReleasePerBlock[i]
		li := LockInfo{
			Sender:          hex.EncodeToString(sender[:]),
			Own:             sender == sa.Address,
			Remaining:       remaining,
			RemainingQWD:    account.Int64toFloat64(remaining),
			ReleasePerBlock: account.Int64toFloat64(release),
		}
		if release > 0 {
			li.ReleasedAt = init + (sa.LockedAmount[i]-1)/release + 1
		}
		if !li.Own {
			li.Note = "Locked for you by " + li.Sender + ": it does not count toward your operatorship while locked."
			if sa.LockSlotsOf(i) != 0 && (height <= 0 || height < init+common.RecoveryCommitMaturityBlocks) {
				li.ReturnableUntil = init + common.RecoveryCommitMaturityBlocks
				li.Note += fmt.Sprintf(" If a signature scheme that signed it, or one vouching for its signing key, is "+
					"marked as broken before block %d, the part still locked returns to %s.", li.ReturnableUntil, li.Sender)
			}
		}
		out = append(out, li)
	}
	return out
}

func operatorNote(op OperatorInfo) string {
	cur := op.Operator
	if cur == "" {
		cur = "none"
	}
	note := "Operator: " + cur + "."
	if op.PendingFrom != 0 {
		next := op.PendingOperator
		if isZeroHex(next) {
			next = "no operator"
		}
		note += fmt.Sprintf(" Changes to %s from block %d.", next, op.PendingFrom)
	}
	return note
}
