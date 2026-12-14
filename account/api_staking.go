package account

import (
	"fmt"

	"github.com/qwid-org/qwid-node/common"
)

// StakingPosition is the staker's position in one delegated account.
type StakingPosition struct {
	ID              int
	Entry           StakingEntry
	Accrued, Locked int64
}

// ScanStakers returns entries in ascending address order, starting after
// the supplied cursor. A zero cursor starts at the first stored address.
func ScanStakers(n int, after [common.AddressLength]byte, limit int) []StakingEntry {
	if n < 1 || n > 255 || limit <= 0 {
		return nil
	}
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	return generationRead(liveStaking.kv, func() []StakingEntry { return scanStakersLocked(n, after, limit) })
}

func scanStakersLocked(n int, after [common.AddressLength]byte, limit int) []StakingEntry {
	var entries []StakingEntry

	var cursor []byte
	if after != ([common.AddressLength]byte{}) {
		cursor = KeyStakingEntry(n, after)
	}
	keys, values := liveStaking.page(TypeStakingEntry, []byte{byte(n)}, cursor, limit)
	for i, key := range keys {
		entries = append(entries, decoded(DecodeStakingEntry([common.AddressLength]byte(key[1:]), values[i])))
	}
	return entries
}

// PositionOf reads a single position at the height of the next block.
func PositionOf(n int, staker [common.AddressLength]byte) StakingPosition {
	if !inView(n) {
		return StakingPosition{ID: n}
	}
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	return generationRead(liveStaking.kv, func() StakingPosition { return positionLocked(n, staker, common.GetHeight()+1) })
}
func positionLocked(n int, staker [common.AddressLength]byte, h int64) StakingPosition {
	e := liveStaking.entry(n, staker)
	return StakingPosition{ID: n, Entry: e, Accrued: Accrued(liveStaking.delegated[n], e), Locked: e.LockedTotal(h)}
}

// StakingOf reads every position at one height under the staking read lock.
func StakingOf(staker [common.AddressLength]byte) []StakingPosition {
	h := common.GetHeight() + 1
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	return generationRead(liveStaking.kv, func() []StakingPosition {
		var out []StakingPosition
		for n := 1; n < len(liveStaking.delegated); n++ {
			if p := positionLocked(n, staker, h); !entryIsDefault(p.Entry) {
				out = append(out, p)
			}
		}
		return out
	})
}

// DistributeReward adds minted coin to the delegated accumulator.
func DistributeReward(n int, amount, height int64) error {
	AssertWriterRole()
	if !inView(n) {
		return fmt.Errorf("invalid delegated account %d", n)
	}
	if amount == 0 {
		return nil
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	d := liveStaking.delegated[n]
	if err := d.Distribute(amount); err != nil {
		return err
	}
	if err := addStakingSupply(0, amount); err != nil {
		return err
	}
	liveStaking.putDelegated(n, d)
	return nil
}

// CreditReward adds a direct payment, including to a zero-stake operator.
func CreditReward(n int, staker [common.AddressLength]byte, amount, height int64) error {
	AssertWriterRole()
	if !inView(n) {
		return fmt.Errorf("invalid delegated account %d", n)
	}
	if amount == 0 {
		return nil
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	e := liveStaking.entry(n, staker)
	if err := Credit(&e, amount); err != nil {
		return err
	}
	if err := addStakingSupply(0, amount); err != nil {
		return err
	}
	liveStaking.putEntry(n, e)
	return nil
}

func Withdrawable(n int, staker [common.AddressLength]byte) int64 {
	if !inView(n) {
		return 0
	}
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	return EntryWithdrawable(liveStaking.delegated[n], liveStaking.entry(n, staker))
}

// WithdrawReward settles the position and transfers the amount to the liquid
// balance under both family locks. A refused operation leaves both intact.
func WithdrawReward(staker [common.AddressLength]byte, n int, amount, height int64) error {
	AssertWriterRole()
	if !inView(n) || amount >= 0 {
		return fmt.Errorf("invalid reward withdrawal from delegated account %d", n)
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	d, e := liveStaking.delegated[n], liveStaking.entry(n, staker)
	if err := WithdrawSettled(&d, &e, -amount); err != nil {
		return err
	}
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	s := nativeAccounts.supplyTotals()
	if s.Rewards < -amount {
		return fmt.Errorf("withdrawal exceeds recorded rewards")
	}
	a, _ := nativeAccounts.account(staker)
	balance, ok := common.AddInt64Checked(a.Balance, -amount)
	if !ok {
		return fmt.Errorf("reward withdrawal overflows liquid balance")
	}
	a.Balance = balance
	if err := nativeAccounts.store(a); err != nil {
		return err
	}
	s = nativeAccounts.supplyTotals()
	s.Rewards += amount
	nativeAccounts.put(TypeSupplyTotals, "", EncodeSupplyTotals(s))
	liveStaking.putDelegated(n, d)
	liveStaking.putEntry(n, e)
	appendStakingEventLocked(staker, StakingEvent{Kind: EventRewardWithdrawal, ID: uint8(n), Height: height, Amount: -amount})
	return nil
}

// SetGenesisStake installs the allocation at height zero. The height-zero
// detail records the initial principal, which is already mature for block one.
func SetGenesisStake(staker [common.AddressLength]byte, n int, amount, locked, release, blockTime int64, operational bool) error {
	AssertWriterRole()
	if n < 1 || n > 255 || amount < 0 || locked < 0 || locked > amount || release < 0 {
		return fmt.Errorf("invalid genesis stake in delegated account %d", n)
	}
	if err := LockScheduleRefusal(locked, release); err != nil {
		return err
	}
	sa := StakingAccount{
		Address: staker, DelegatedAccount: common.GetDelegatedAccountAddress(int16(n)).ByteValue,
		StakedBalance: amount, OperationalAccount: operational, OperationalSince: blockTime,
	}
	if locked > 0 {
		sa.LockedAmount = []int64{locked}
		sa.ReleasePerBlock = []int64{release}
		sa.LockedInitBlock = []int64{0}
		sa.LockSender = []common.Address{{ByteValue: staker}}
		sa.LockSlots = []byte{0}
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	defer BumpStakingGeneration()
	return writeStake(n, sa, 0, blockTime, 0, nil)
}

// DelegatedAccounts snapshots the validator aggregates for a single RPC reply.
func DelegatedAccounts() [256]Delegated {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	var records [256]Delegated
	for i := range records {
		records[i] = delegatedLocked(i)
	}
	return records
}

func getStakingAccountByAddressBytes(address []byte, delegatedAccount int) StakingAccount {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	// AC-M2: bounds-check the delegated account index (0..255) before indexing
	// the fixed-size array, so an invalid index returns empty instead of panicking.
	if delegatedAccount < 0 || delegatedAccount >= len(liveStaking.delegated) {
		return StakingAccount{}
	}
	addrb := [common.AddressLength]byte{}
	copy(addrb[:], address[:common.AddressLength])
	sa, _ := liveStaking.position(delegatedAccount, addrb)
	return sa
}

func GetStakedInAllDelegatedAccounts() int64 {
	return Totals().Staked
}

const MaxActiveStakingNodes = 128

// IsTop128StakingNode reports whether operator operates an eligible delegated
// account for the block at height (OperatorAt), in the current staking state:
// at least MinStakingForNode, an operator, ranked in the top 128. Equal
// delegated totals are ordered by the block time at which the current total
// was established; equal seconds are finally ordered by delegated-account ID
// (DelegatedView). A reader asking more than one question of one height
// builds a LiveView once instead.
func IsTop128StakingNode(delegatedAccount int, operator common.Address, height int64) bool {
	return LiveView(height).IsTop128StakingNode(delegatedAccount, operator)
}

// GetStakedInEligibleDelegatedAccounts is the stake that can vote in the
// block at height: the sum over the delegated accounts IsTop128StakingNode
// admits (at least MinStakingForNode, an operator, ranked in the top 128).
// Every consensus threshold - price, scheme pause, replacement and un-pause -
// divides by it, because only these accounts can sign nonces. Dividing by all
// staked coins instead counted every coin staked below the node minimum or
// outside the top 128 as a permanent vote against: with 40% of the stake
// there, two thirds could never be reached, so a paused scheme could be
// neither replaced nor un-paused.
func GetStakedInEligibleDelegatedAccounts(height int64) int64 {
	return LiveView(height).EligibleStake()
}

// IsEligibleDelegatedAccount reports whether delegated account id can vote
// in the block at height at all, whoever operates it.
func IsEligibleDelegatedAccount(id int, height int64) bool {
	return LiveView(height).IsEligible(id)
}

// IsAttester reports whether operator may attest for delegatedAccount in a
// block at height (docs/SPEC_attestation_difficulty.md): it operates the
// account for that block (OperatorAt - the same stored operator and delay as
// producers), the account cannot produce (IsTop128StakingNode would admit
// it), and it holds at least MinStakingForAttester, matured over
// MinNumberOfBlocksInStake blocks - an account funded just before a payout
// cannot attest in it. Read against the staking state of the block's parent.
func IsAttester(delegatedAccount int, operator common.Address, height int64) bool {
	return LiveView(height).IsAttester(delegatedAccount, operator)
}

// OperatorOf is the operator of delegatedAccount for the block at
// height (OperatorAt), for readers such as RPC VALS; ok is false when it has
// none.
func OperatorOf(delegatedAccount int, height int64) ([common.AddressLength]byte, bool) {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	var none [common.AddressLength]byte
	if delegatedAccount <= 0 || delegatedAccount >= len(liveStaking.delegated) {
		return none, false
	}
	op := liveStaking.delegated[delegatedAccount].operatorAt(height)
	return op, op != none
}
