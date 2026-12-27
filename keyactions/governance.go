package keyactions

// Stage 2C in the front ends (web UI, website, Qt wallet): the texts and
// views of operators, account policies and stake locks, built here so every
// front end says the same thing and the logic is tested outside any GUI.
// Nothing here sends; the views read only what RPC VALS, ACCT and ACCS
// already carry.

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// BlocksText is a block count with its approximate time: "8640 blocks
// (~1 day)".
func BlocksText(n int64) string {
	return fmt.Sprintf("%d blocks (~%s)", n, approxDuration(n*common.BlockTimeInterval))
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
		"still locked returns to you. " +
		fmt.Sprintf("At most %d locks from other addresses per position (staker and delegated account), and at "+
			"most %d locks in all, your own included; fully released locks do not count.",
			common.MaxForeignLocks, common.MaxActiveLocks)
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
		p.MultiSignAddresses = append(p.MultiSignAddresses, common.AddressText(a))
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

// ApprovalRefusal judges a multisig approval (a send naming a multisig
// transaction) a front end is about to sign: one to a delegated or reward
// account (1..511) or with a lock is a staking transaction, which may not
// carry a multisig hash (blocks.ApprovalShapeRefusal, IsStakingTx).
// An approval moves nothing and repeats its main transaction's recipient.
func ApprovalRefusal(recipient common.Address, lockedAmount int64) error {
	if n, err := account.IntDelegatedAccountFromAddress(recipient); lockedAmount > 0 || (err == nil && n < 512) {
		return fmt.Errorf("a multisig approval cannot stake, lock, unstake or withdraw rewards: " +
			"send it to the multisig transaction's recipient, with amount 0 and no lock")
	}
	return nil
}

// PolicyCancel is the hashed, unsigned transaction that cancels sender's
// pending policy (transactionsDefinition.IsPolicyCancel), for a block after
// height, at gas price price (0: DefaultGasPrice).
func PolicyCancel(sender common.Address, height, price int64) (transactionsDefinition.Transaction, error) {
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
		GasPrice: priceOrDefault(price),
		Height:   height,
	}
	tx.GasUsage = tx.GasUsageEstimate()
	if err := tx.CalcHashAndSet(); err != nil {
		return transactionsDefinition.Transaction{}, fmt.Errorf("failed to calculate hash: %w", err)
	}
	return tx, nil
}

// EscrowCancel is the hashed, unsigned transaction with which sender takes
// back its held escrow transfer target (transactionsDefinition.
// CancellationTarget), for a block after height, at gas price price (0:
// DefaultGasPrice). It works only in a block before the transfer's delay ends.
func EscrowCancel(sender common.Address, target common.Hash, height, price int64) (transactionsDefinition.Transaction, error) {
	tx := transactionsDefinition.Transaction{
		TxData: transactionsDefinition.TxData{
			Recipient: sender,
			OptData:   transactionsDefinition.CancellationOptData(target),
		},
		TxParam: transactionsDefinition.TxParam{
			ChainID:     common.GetChainID(),
			Sender:      sender,
			SendingTime: common.GetCurrentTimeStampInSecond(),
			Nonce:       common.RandomNonce(),
		},
		GasPrice: priceOrDefault(price),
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
	Settled, Accrued    int64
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
func StakePositions(accsReply []byte, staker [20]byte, height int64, ops map[int]OperatorInfo) []StakePosition {
	out, _ := ReadStakePositions(accsReply, staker, height, ops)
	return out
}

func ReadStakePositions(accsReply []byte, staker [20]byte, height int64, ops map[int]OperatorInfo) ([]StakePosition, error) {
	var out []StakePosition
	positions, err := account.DecodePositions(accsReply)
	if err != nil {
		return nil, err
	}
	for _, pos := range positions {
		e := pos.Entry
		e.Staker = staker
		n := pos.ID
		da := common.GetDelegatedAccountAddress(int16(n))
		p := StakePosition{DelegatedAccount: n, DelegatedAddress: da.Text(), Staked: e.Stake, Rewards: e.Rewards + pos.Accrued, Settled: e.Rewards, Accrued: pos.Accrued, Locked: pos.Locked, Locks: lockInfos(e, height)}
		// Only what the node said: VALS omits an account without stake.
		if op, ok := ops[n]; ok {
			p.Operator, p.PendingOperator, p.PendingOperatorFrom = op.Operator, op.PendingOperator, op.PendingFrom
			p.OperatorNote = operatorNote(op)
		}
		out = append(out, p)
	}
	return out, nil
}

func lockInfos(e account.StakingEntry, height int64) []LockInfo {
	var out []LockInfo
	for i, l := range e.Locks {
		remaining := l.Amount
		if height > 0 {
			remaining = e.LockedRemainder(i, height)
		}
		if remaining <= 0 {
			continue
		}
		sender := l.Sender
		init, release := l.InitBlock, l.Release
		li := LockInfo{
			Sender:          common.AddressText(sender),
			Own:             sender == e.Staker,
			Remaining:       remaining,
			RemainingQWD:    account.Int64toFloat64(remaining),
			ReleasePerBlock: account.Int64toFloat64(release),
		}
		if release > 0 {
			li.ReleasedAt = init + (l.Amount-1)/release + 1
		}
		if !li.Own {
			li.Note = "Locked for you by " + li.Sender + ": it does not count toward your operatorship while locked."
			if l.Slots != 0 && (height <= 0 || height < init+common.RecoveryCommitMaturityBlocks) {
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
	// The node (VALS) names operators as hex; a person reads the text form.
	text := func(h string) string {
		if a, err := common.ParseAddressAny(h); err == nil {
			return common.AddressText(a)
		}
		return h
	}
	cur := op.Operator
	if cur == "" {
		cur = "none"
	} else {
		cur = text(cur)
	}
	note := "Operator: " + cur + "."
	if op.PendingFrom != 0 {
		next := op.PendingOperator
		if isZeroHex(next) {
			next = "no operator"
		} else {
			next = text(next)
		}
		note += fmt.Sprintf(" Changes to %s from block %d.", next, op.PendingFrom)
	}
	return note
}

const AddLiquidityNote = "taken in the pool's current ratio; the rest stays in your account"
const FirstDepositNote = "the first deposit sets the price; 1,000 share units stay locked in the pool"

// displayUnits formats integer base units without losing digits to float conversion.
func displayUnits(value int64, decimals uint8) string {
	s := strconv.FormatInt(value, 10)
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign = "-"
		s = s[1:]
	}
	if decimals == 0 {
		return sign + s
	}
	width := int(decimals)
	if len(s) <= width {
		s = strings.Repeat("0", width+1-len(s)) + s
	}
	point := len(s) - width
	return sign + s[:point] + "." + s[point:]
}

func RewardsLine(settled, accrued int64) string {
	return fmt.Sprintf("Rewards: %s QWD settled + %s QWD accrued = %s QWD withdrawable", displayUnits(settled, 8), displayUnits(accrued, 8), displayUnits(settled+accrued, 8))
}

// PoolSpotPriceLine displays the node's reserve price in QWD per whole token.
func PoolSpotPriceLine(view account.DexView, symbol string) string {
	if view.CoinPool == 0 || view.TokenPool == 0 {
		return "No liquidity"
	}
	if symbol == "" {
		symbol = "token"
	}
	price := displayUnits(view.SpotPrice, common.Decimals)
	switch view.SpotPrice {
	case 0:
		price = "< " + displayUnits(1, common.Decimals)
	case math.MaxInt64:
		price = "≥ " + price
	}
	return price + " QWD / " + symbol
}

// PoolShareLine receives the quoted value of the provider's shares in both assets.
func PoolShareLine(z, total, coin, token int64, symbol string, decimals uint8) string {
	if symbol == "" {
		symbol = "TOKEN"
	}
	var bp int64
	if total > 0 {
		p := new(big.Int).Mul(big.NewInt(z), big.NewInt(10000))
		bp = p.Quo(p, big.NewInt(total)).Int64()
	}
	return fmt.Sprintf("Your pool share: %d of %d (%s%%), worth %s QWD + %s %s now", z, total, displayUnits(bp, 2), displayUnits(coin, 8), displayUnits(token, decimals), symbol)
}

func StakingEventText(e account.StakingEvent) string {
	switch e.Kind {
	case account.EventStake:
		return "Staked"
	case account.EventUnstake:
		return "Unstaked"
	case account.EventLockReceived:
		return "Lock received"
	case account.EventLockPaid:
		return "Lock paid for another staker"
	case account.EventRewardWithdrawal:
		return "Rewards withdrawn"
	case account.EventLockReturned:
		return "Locked funds returned"
	case account.EventLockUnlocked:
		return "Lock released"
	default:
		return "Unknown staking event"
	}
}

type StakingHistoryRow struct {
	Sequence     int64  `json:"sequence,string"`
	Height       int64  `json:"height"`
	Delegated    uint8  `json:"delegated"`
	Action       string `json:"action"`
	Amount       string `json:"amount"`
	Counterparty string `json:"counterparty,omitempty"`
}

func StakingHistoryPage(addr [20]byte, before int64, call func([]byte) []byte) ([]StakingHistoryRow, int64, error) {
	if before < 0 {
		return nil, 0, fmt.Errorf("negative history cursor")
	}
	req := append([]byte("SHIS"), addr[:]...)
	req = binary.LittleEndian.AppendUint64(req, uint64(before))
	req = binary.LittleEndian.AppendUint16(req, 100)
	events, seqs, next, err := account.DecodeStakingEvents(call(req))
	if err != nil {
		return nil, 0, err
	}
	rows := make([]StakingHistoryRow, len(events))
	for i, e := range events {
		rows[i] = StakingHistoryRow{Sequence: seqs[i], Height: e.Height, Delegated: e.ID, Action: StakingEventText(e), Amount: displayUnits(e.Amount, 8)}
		if e.Counterparty != ([20]byte{}) {
			rows[i].Counterparty = common.AddressText(e.Counterparty)
		}
	}
	return rows, next, nil
}

// DisplayUnits writes base units as whole units of an asset, exactly.
func DisplayUnits(v int64, decimals uint8) string { return displayUnits(v, decimals) }
