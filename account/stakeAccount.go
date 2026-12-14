package account

import (
	"bytes"
	"fmt"
	"math"

	"github.com/qwid-org/qwid-node/common"
)

type StakingAccount struct {
	deposits        []HeightAmount
	StakedBalance   int64   `json:"staked_balance"`
	StakingRewards  int64   `json:"staking_rewards"`
	LockedAmount    []int64 `json:"locked_amount"`
	ReleasePerBlock []int64 `json:"release_per_block"`
	LockedInitBlock []int64 `json:"locked_init_block"`
	// LockSender and LockSlots run parallel to LockedAmount (stage 2C): who
	// paid the lock (the staker itself for its own locks and for genesis
	// locks) and the slot mask of the signature that made it - the slot of
	// the transaction's signature together with the slots its signing key
	// inherits while young and voidable (pubkeys.InheritedSlots), 0 for a
	// genesis lock. A lock state from before these fields decodes as the
	// staker's own, mask 0.
	LockSender         []common.Address           `json:"lock_sender,omitempty"`
	LockSlots          []byte                     `json:"lock_slots,omitempty"`
	DelegatedAccount   [common.AddressLength]byte `json:"delegated_account"`
	Address            [common.AddressLength]byte `json:"address"`
	OperationalAccount bool                       `json:"operational_account"`
	// OperationalSince is the containing block's timestamp (Unix seconds) of
	// the first operator signal. It is consensus data used to resolve equal
	// operator stakes according to the whitepaper's "fastest signal" rule.
	OperationalSince int64 `json:"operational_since,omitempty"`
	LastStakeHeight  int64 `json:"last_stake_height,omitempty"`
}

func GetLockedAmount(accb []byte, height int64, delegatedAccount int) (int64, error) {
	if len(accb) != common.AddressLength {
		return 0, fmt.Errorf("wrong address length, must be %v", common.AddressLength)
	}
	acc := getStakingAccountByAddressBytes(accb, delegatedAccount)
	return acc.lockedTotal(height), nil
}

// LockScheduleRefusal says why a lock of locked released at release per
// block is not valid, or nil (stage 2C, spec section 5): no permanent locks,
// full release within common.MaxLockBlocks - release >= ceil(locked /
// MaxLockBlocks) - and 0 <= release <= locked. 0/0 is no lock and valid.
func LockScheduleRefusal(locked, release int64) error {
	if locked < 0 {
		return fmt.Errorf("locked amount %d is negative", locked)
	}
	if release < 0 {
		return fmt.Errorf("release per block %d is negative", release)
	}
	if release > locked {
		return fmt.Errorf("release per block %d exceeds the locked amount %d", release, locked)
	}
	if locked == 0 {
		return nil
	}
	if min := MinLockRelease(locked); release < min {
		return fmt.Errorf("a lock of %d must release at least %d per block (in full within %d blocks), not %d",
			locked, min, common.MaxLockBlocks, release)
	}
	return nil
}

// MinLockRelease is the smallest release per block a lock of locked (> 0)
// may have: ceil(locked / common.MaxLockBlocks), computed without overflow.
func MinLockRelease(locked int64) int64 {
	if locked <= 0 {
		return 0
	}
	return (locked-1)/common.MaxLockBlocks + 1
}

// LockedRemainder is what lock i still holds at height: LockedAmount -
// age*ReleasePerBlock, saturating at 0 once the age reaches
// ceil(LockedAmount / ReleasePerBlock). The product is never formed beyond
// that age, so no value int64 holds overflows it (it used to wrap for a
// large fast lock and read as locked again). A lock made after height holds
// everything; one without a release (never admitted since stage 2C) never
// releases.
func (sa *StakingAccount) LockedRemainder(i int, height int64) int64 {
	locked := sa.LockedAmount[i]
	if locked <= 0 {
		return 0
	}
	release := sa.ReleasePerBlock[i]
	age := height - sa.LockedInitBlock[i]
	if age <= 0 || release <= 0 {
		return locked
	}
	if age > (locked-1)/release { // age >= ceil(locked/release)
		return 0
	}
	// age*release <= floor((locked-1)/release)*release <= locked-1.
	return locked - age*release
}

// lockedTotal is the sum of the remainders of every lock at height,
// saturating at math.MaxInt64.
func (sa *StakingAccount) lockedTotal(height int64) int64 {
	total := int64(0)
	for i := range sa.LockedAmount {
		var ok bool
		if total, ok = common.AddInt64Checked(total, sa.LockedRemainder(i, height)); !ok {
			return math.MaxInt64
		}
	}
	return total
}

// LockSenderOf is the address that paid lock i: the staker itself when the
// lock carries no record.
func (sa *StakingAccount) LockSenderOf(i int) [common.AddressLength]byte {
	if i < len(sa.LockSender) {
		return sa.LockSender[i].ByteValue
	}
	return sa.Address
}

// LockSlotsOf is the slot mask of lock i, 0 when the lock carries no record.
func (sa *StakingAccount) LockSlotsOf(i int) byte {
	if i < len(sa.LockSlots) {
		return sa.LockSlots[i]
	}
	return 0
}

// OwnStake is the staked balance at height less the remainders of the locks
// another address paid into it (stage 2C: stake locked by a third party does
// not count when choosing the operator). Never negative; a sum of remainders
// beyond int64 leaves 0.
func (sa *StakingAccount) OwnStake(height int64) int64 {
	foreign := int64(0)
	for i := range sa.LockedAmount {
		if sa.LockSenderOf(i) == sa.Address {
			continue
		}
		var ok bool
		if foreign, ok = common.AddInt64Checked(foreign, sa.LockedRemainder(i, height)); !ok {
			return 0
		}
	}
	if foreign >= sa.StakedBalance {
		return 0
	}
	return sa.StakedBalance - foreign
}

func lastStakeBlock(accb StakingAccount) (hmax int64) {
	return accb.LastStakeHeight
}

// Stake applies the owner's own unlocked stake into accb. A lock goes
// through StakeLocked or StakeLockedFor, which record the slot mask of its
// signature: no path records a mask by default (stage 2C, Task 5 - a lock's
// mask decides which scheme break voids it).
func Stake(staker [common.AddressLength]byte, delegatedAccount int, amount, height, stakingTime int64, operational bool) error {
	AssertWriterRole()
	return StakeLocked(staker, delegatedAccount, amount, 0, 0, height, stakingTime, operational, 0)
}

// StakeLocked applies the owner's own stake into accb, recording a lock (if
// any) as the owner's, with the slot mask slots.
func StakeLocked(staker [common.AddressLength]byte, delegatedAccount int, amount, lockedAmount, releasePerBlock, height, stakingTime int64, operational bool, slots byte) error {
	AssertWriterRole()
	return stake(staker[:], amount, height, stakingTime, delegatedAccount, operational, lockedAmount, releasePerBlock, false, staker, slots)
}

// StakeLockedFor applies a locked stake paid by sender into accb, recording
// sender and the slot mask of its signature with the lock. It neither checks
// nor restarts the owner's MinNumberOfBlocksInStake delay (S4-07): that delay
// paces the owner's own staking, and letting a third party restart it
// allowed a deposit every 36 blocks to stop the owner from ever unstaking. A
// third party can never make the owner operational. accb need not have a
// staking entry yet.
func StakeLockedFor(staker, sender [common.AddressLength]byte, delegatedAccount int, amount, lockedAmount, releasePerBlock, height, stakingTime int64, slots byte) error {
	AssertWriterRole()
	accb := staker[:]
	return stake(accb, amount, height, stakingTime, delegatedAccount, false, lockedAmount, releasePerBlock, true, sender, slots)
}

func stake(accb []byte, amount int64, height int64, stakingTime int64, delegatedAccount int, operational bool, lockedAmount int64, releasePerBlock int64, thirdParty bool, sender [common.AddressLength]byte, slots byte) error {
	if len(accb) != common.AddressLength {
		return fmt.Errorf("wrong address length, must be %v", common.AddressLength)
	}
	if delegatedAccount < 1 || delegatedAccount >= len(liveStaking.delegated) {
		return fmt.Errorf("invalid delegated account %d", delegatedAccount)
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	acc, _ := liveStaking.position(delegatedAccount, [common.AddressLength]byte(accb))
	if !bytes.Equal(acc.Address[:], accb) {
		copy(acc.Address[:], accb)
	}
	defer BumpStakingGeneration()
	if amount < 0 {
		return fmt.Errorf("staked amount has to be larger or equal than 0")
	}
	if err := LockScheduleRefusal(lockedAmount, releasePerBlock); err != nil {
		return err
	}
	if lockedAmount > amount {
		return fmt.Errorf("locked amount cannot be larger than amount")
	}
	if !thirdParty {
		if err := stakePacingRefusal(acc, height); err != nil {
			return err
		}
	}
	// in order for someone else not to spoil to be operator
	if lockedAmount == 0 && acc.OperationalAccount == false {
		acc.OperationalAccount = operational
		if operational {
			acc.OperationalSince = stakingTime
		}
	}
	acc.StakedBalance += amount
	if !thirdParty {
		acc.LastStakeHeight = height
	}
	if lockedAmount > 0 {
		var counts LockCounts
		var released map[int]bool
		for i := range acc.LockedAmount {
			if acc.LockedRemainder(i, height) == 0 {
				if released == nil {
					released = make(map[int]bool)
				}
				released[i] = true
				continue
			}
			counts.Total++
			if acc.LockSenderOf(i) != acc.Address {
				counts.Foreign++
			}
		}
		if !counts.CanAdd(sender != acc.Address) {
			return fmt.Errorf("active stake lock limit on position")
		}
		if len(released) > 0 {
			acc.removeLocks(released)
		}
		acc.fillLockRecords()
		acc.LockedInitBlock = append(acc.LockedInitBlock, height)
		acc.LockedAmount = append(acc.LockedAmount, lockedAmount)
		acc.ReleasePerBlock = append(acc.ReleasePerBlock, releasePerBlock)
		acc.LockSender = append(acc.LockSender, common.Address{ByteValue: sender})
		acc.LockSlots = append(acc.LockSlots, slots)
	}
	da := common.GetDelegatedAccountAddress(int16(delegatedAccount))
	copy(acc.DelegatedAccount[:], da.GetBytes())
	copy(acc.Address[:], accb[:])
	if err := writeStake(delegatedAccount, acc, height, stakingTime, amount, nil); err != nil {
		return err
	}
	e := StakingEvent{Kind: EventStake, ID: uint8(delegatedAccount), Height: height, Amount: amount}
	if thirdParty {
		e.Kind, e.Counterparty = EventLockReceived, sender
		AppendStakingEvent(acc.Address, e)
		e.Kind, e.Counterparty = EventLockPaid, acc.Address
		AppendStakingEvent(sender, e)
	} else {
		AppendStakingEvent(acc.Address, e)
	}
	return nil
}

// stakePacingRefusal: an account's own stake and unstake operations are at
// least MinNumberOfBlocksInStake blocks apart.
func stakePacingRefusal(acc StakingAccount, height int64) error {
	if height < lastStakeBlock(acc)+common.MinNumberOfBlocksInStake {
		return fmt.Errorf("staking must be delayed %v blocks", common.MinNumberOfBlocksInStake)
	}
	return nil
}

// unstakeRefusal says why acc cannot unstake amount (negative) at height, or
// returns the indices of its locks that have fully released by then.
func unstakeRefusal(acc StakingAccount, amount, height int64) ([]int, error) {
	if err := stakePacingRefusal(acc, height); err != nil {
		return nil, err
	}
	if acc.StakedBalance+amount < 0 {
		return nil, fmt.Errorf("insufficient staked balance")
	}
	released := []int{}
	for ind := range acc.LockedAmount {
		if acc.LockedRemainder(ind, height) == 0 {
			released = append(released, ind)
		}
	}
	// free = StakedBalance - lockedTotal lies in [-MaxInt64, MaxInt64]: both
	// are non-negative and lockedTotal saturates at MaxInt64. So -free does
	// not overflow and "amount < -free" is "free + amount < 0" without
	// forming a sum that could wrap (amount is negative, within the supply).
	if free := acc.StakedBalance - acc.lockedTotal(height); amount < -free {
		return nil, fmt.Errorf("insufficient staked balance after locking")
	}
	return released, nil
}

// fillLockRecords extends LockSender and LockSlots to one entry per lock,
// the staker's own with mask 0 for locks recorded before them.
func (sa *StakingAccount) fillLockRecords() {
	for len(sa.LockSender) < len(sa.LockedAmount) {
		sa.LockSender = append(sa.LockSender, common.Address{ByteValue: sa.Address})
	}
	for len(sa.LockSlots) < len(sa.LockedAmount) {
		sa.LockSlots = append(sa.LockSlots, 0)
	}
}

// removeLocks drops the locks whose index is in remove from every parallel
// slice.
func (sa *StakingAccount) removeLocks(remove map[int]bool) {
	sa.fillLockRecords()
	n := len(sa.LockedAmount)
	amounts := make([]int64, 0, n)
	releases := make([]int64, 0, n)
	inits := make([]int64, 0, n)
	senders := make([]common.Address, 0, n)
	slots := make([]byte, 0, n)
	for i := 0; i < n; i++ {
		if remove[i] {
			continue
		}
		amounts = append(amounts, sa.LockedAmount[i])
		releases = append(releases, sa.ReleasePerBlock[i])
		inits = append(inits, sa.LockedInitBlock[i])
		senders = append(senders, sa.LockSender[i])
		slots = append(slots, sa.LockSlots[i])
	}
	sa.LockedAmount, sa.ReleasePerBlock, sa.LockedInitBlock = amounts, releases, inits
	sa.LockSender, sa.LockSlots = senders, slots
}

// lockYoungAt reports whether a lock made in the block at initBlock is
// voided by a scheme break at height: the comparison pubkeys.voidedBy makes
// for keys (break >= registration && break < registration +
// RecoveryCommitMaturityBlocks), so a lock and a key signed in the same block
// share their fate.
func lockYoungAt(initBlock, height int64) bool {
	return height >= initBlock && height < initBlock+common.RecoveryCommitMaturityBlocks
}

// VoidLocks applies, at the end of the block at height (timestamp blockTime)
// that marks the slots brokenSlots as broken, the void of every lock made
// by a signature of a broken slot (LockSlots & brokenSlots != 0) less than
// RecoveryCommitMaturityBlocks before it (stage 2C, spec section 5). A
// third-party lock's still-locked remainder at height leaves the staker's
// StakedBalance - and so its delegated account's total - and is added to the
// sender's balance (the account is created if absent); what the lock
// already released stays with the staker. An own lock (sender == staker) is
// unlocked in place: the stake stays. Either way the lock's record is
// removed, all parallel slices together. A genesis lock (mask 0) is never
// voided.
//
// Moved stake is taken back from the lock's own deposit (returnDeposit), not
// recorded as a withdrawal: the account's matured stake is then exactly what
// it would be had the returned part never been deposited (fix round 1 - a
// negative entry left the deposit in the maturity window, so an outsider's
// lock made just before a break pushed the account under the matured
// minimum for MinNumberOfBlocksInStake blocks after it, at no cost).
// Otherwise as an unstake: StakeChangedAt = blockTime, an emptied entry no
// longer operational; the staker's LastStakeHeight (its own pacing) is not
// touched: the void is not the owner's operation (as StakeLockedFor). Every
// changed account is marked for the operator recording of this block
// (markOperatorTouched, before its first change) and returned in ascending
// order. Supply is conserved: what leaves a stake is credited, nothing else.
//
// Delegated accounts are walked in ascending order and stakers by sorted
// address, so the credits happen in one order on every node. The void never
// fails a block: the only error is a credit beyond int64, which cannot occur
// while every amount lies within MaxTotalSupply; it saturates and is
// reported for the log.
func VoidLocks(brokenSlots byte, height, blockTime int64) (touched []int, err error) {
	AssertWriterRole()
	if brokenSlots == 0 {
		return nil, nil
	}
	type credit struct {
		to     [common.AddressLength]byte
		amount int64
	}
	var credits []credit
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	positions := liveStaking.youngPositions(height)
	for n, all := range positions {
		aggregate := liveStaking.delegated[n]
		aggregateChanged := false
		changed := false
		for _, address := range sortedNativeAddresses(all) {
			sa, _ := liveStaking.position(n, address)
			remove := map[int]bool{}
			moved := int64(0)
			var returned []HeightAmount
			var events []StakingEvent
			for i := range sa.LockedAmount {
				if sa.LockSlotsOf(i)&brokenSlots == 0 || !lockYoungAt(sa.LockedInitBlock[i], height) {
					continue
				}
				remove[i] = true
				sender := sa.LockSenderOf(i)
				if sender == sa.Address {
					events = append(events, StakingEvent{Kind: EventLockUnlocked, ID: uint8(n), Height: height, Amount: sa.LockedRemainder(i, height), Counterparty: sender})
					continue
				}
				// Never more than the entry still holds (unstakeRefusal keeps
				// StakedBalance >= the locked total, so this is the remainder).
				r := sa.LockedRemainder(i, height)
				if left := sa.StakedBalance - moved; r > left {
					r = left
				}
				events = append(events, StakingEvent{Kind: EventLockReturned, ID: uint8(n), Height: height, Amount: r, Counterparty: sender})
				if r > 0 {
					moved += r
					credits = append(credits, credit{to: sender, amount: r})
					returned = append(returned, HeightAmount{Height: sa.LockedInitBlock[i], Amount: r})
				}
			}
			if len(remove) == 0 {
				continue
			}
			if !changed {
				// Before the first change to n: the mark reads the
				// stakers before the block (Task 4's parent-judged rule).
				markOperatorTouched(n, address, sa.StakedBalance)
				changed = true
			}
			sa.removeLocks(remove)
			if moved > 0 {
				sa.StakedBalance -= moved
				if sa.StakedBalance == 0 {
					sa.OperationalAccount = false
					sa.OperationalSince = 0
				}
				if writeErr := writeStakeEntry(n, sa, height, blockTime, 0, returned, &aggregate); writeErr != nil {
					if aggregateChanged {
						liveStaking.putDelegated(n, aggregate)
					}
					return touched, writeErr
				}
				aggregateChanged = true
			} else {
				e := liveStaking.entry(n, address)
				e.Locks = entryFromOld(sa).Locks
				liveStaking.putEntry(n, e)
			}
			for _, e := range events {
				AppendStakingEvent(address, e)
			}
		}
		if aggregateChanged {
			liveStaking.putDelegated(n, aggregate)
		}
		if changed {
			touched = append(touched, n)
		}
	}
	BumpStakingGeneration()

	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	for _, c := range credits {
		acc, ok := nativeAccounts.account(c.to)
		if !ok {
			acc = Account{
				Address:               c.to,
				MultiSignAddresses:    make([][common.AddressLength]byte, 0),
				TransactionsSender:    make([]common.Hash, 0),
				TransactionsRecipient: make([]common.Hash, 0),
			}
		}
		balance, ok := common.AddInt64Checked(acc.Balance, c.amount)
		if !ok {
			// Unreachable within MaxTotalSupply; saturate, never fail.
			balance = math.MaxInt64
			err = fmt.Errorf("the balance of %x saturated returning a voided lock of %d", c.to, c.amount)
		}
		acc.Balance = balance
		if writeErr := nativeAccounts.store(acc); writeErr != nil {
			return touched, writeErr
		}
	}
	return touched, err
}

// StakeChangeRefusal says why the owner's own stake (amount > 0) or unstake
// (amount < 0) into delegated account n would fail at height, or nil. It is
// the rule Stake and Unstake apply, exposed so that the block check refuses
// exactly what the apply pass refuses: a transaction passing the check and
// failing when applied invalidates a block every node has already received
// (audit 2026-11-12 F-TX-04). A locked stake paid into someone else's account
// (StakeLockedFor) is not paced and is not judged here.
func StakeChangeRefusal(staker [common.AddressLength]byte, n int, amount, height int64) error {
	accb := staker[:]
	if amount == 0 {
		return fmt.Errorf("a staking transaction needs an amount")
	}
	acc := getStakingAccountByAddressBytes(accb, n)
	if amount > 0 {
		return stakePacingRefusal(acc, height)
	}
	if !bytes.Equal(acc.Address[:], accb) {
		return fmt.Errorf("no account present in unstaking account")
	}
	_, err := unstakeRefusal(acc, amount, height)
	return err
}

// MaturedStakeInDelegatedAccount is what delegated account n holds staked,
// minus the deposits made in the window blocks up to and including height,
// floored at zero PER STAKING ENTRY (AUD5-3E-1). Withdrawals count at once;
// only fresh money waits.
func MaturedStakeInDelegatedAccount(n int, height int64) int64 {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	if !inView(n) {
		return 0
	}
	d := &liveStaking.delegated[n]
	return MaturedAt(d.Total, d.Schedule, height)
}

// HeightAmount is one height and an amount at it.
type HeightAmount struct {
	Height int64
	Amount int64
}

func Unstake(staker [common.AddressLength]byte, delegatedAccount int, amount, height, stakingTime int64) error {
	AssertWriterRole()
	accb := staker[:]
	if delegatedAccount < 1 || delegatedAccount >= len(liveStaking.delegated) {
		return fmt.Errorf("invalid delegated account %d", delegatedAccount)
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	acc, present := liveStaking.position(delegatedAccount, [common.AddressLength]byte(accb))
	if !present {
		return fmt.Errorf("no account present in unstaking account")
	}
	defer BumpStakingGeneration()
	if amount >= 0 {
		return fmt.Errorf("unstaked amount has to be larger than 0")
	}
	toRemoveLockedInd, err := unstakeRefusal(acc, amount, height)
	if err != nil {
		return err
	}
	// AC-H1: rebuild the parallel slices excluding the marked indices. The
	// previous code removed by original index in a loop, but each removal
	// shifts later elements, so subsequent indices were wrong (dropping the
	// wrong entry or panicking).
	if len(toRemoveLockedInd) > 0 {
		remove := make(map[int]bool, len(toRemoveLockedInd))
		for _, ind := range toRemoveLockedInd {
			remove[ind] = true
		}
		acc.removeLocks(remove)
	}
	acc.StakedBalance += amount
	acc.LastStakeHeight = height
	if acc.StakedBalance == 0 {
		acc.OperationalAccount = false
		acc.OperationalSince = 0
	}
	if err := writeStake(delegatedAccount, acc, height, stakingTime, 0, nil); err != nil {
		return err
	}
	AppendStakingEvent(staker, StakingEvent{Kind: EventUnstake, ID: uint8(delegatedAccount), Height: height, Amount: -amount})
	return nil
}

// GetRandCommit returns the RANDAO commitment of delegated account n and the
// height of the block that made it (0: none).
func GetRandCommit(n int) ([common.HashLength]byte, int64) {
	if n <= 0 || n >= len(liveStaking.delegated) {
		return [common.HashLength]byte{}, 0
	}
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	d := &liveStaking.delegated[n]
	return d.RandCommit, d.RandCommitHeight
}

// SetRandCommit records the RANDAO commitment the block at height made for
// delegated account n, replacing the one that block revealed.
func SetRandCommit(n int, commit [common.HashLength]byte, height int64) error {
	AssertWriterRole()
	if n <= 0 || n >= len(liveStaking.delegated) {
		return fmt.Errorf("no delegated account %d for a RANDAO commitment", n)
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	defer BumpStakingGeneration()
	d := liveStaking.delegated[n]
	d.RandCommit, d.RandCommitHeight = commit, height
	liveStaking.putDelegated(n, d)
	return nil
}

// ClearRandCommit removes delegated account n's RANDAO commitment: its next
// block reveals nothing. Called when a new operator is promoted.
func ClearRandCommit(n int) {
	AssertWriterRole()
	if n <= 0 || n >= len(liveStaking.delegated) {
		return
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	defer BumpStakingGeneration()
	d := liveStaking.delegated[n]
	d.RandCommit, d.RandCommitHeight = [common.HashLength]byte{}, 0
	liveStaking.putDelegated(n, d)
}

// getStakedInDelegatedAccount returns the staking accounts of n, the total
// staked balance (exact int64, previously float64 which lost precision above
// 2^53 in reward math - AC-H5/AC-M9), and the operator of n for the block at
// height (OperatorAt; zero address: none) with its own staked balance, which
// may be 0 - an operator that left keeps operating until its change takes
// effect (stage 2C).
func getStakedInDelegatedAccount(n int, height int64) ([]Account, int64, Account) {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	newAccount := func(address [common.AddressLength]byte, balance int64) Account {
		return Account{
			Balance:               balance,
			Address:               address,
			MultiSignAddresses:    make([][common.AddressLength]byte, 0),
			TransactionsSender:    make([]common.Hash, 0),
			TransactionsRecipient: make([]common.Hash, 0),
		}
	}
	if n < 0 || n >= len(liveStaking.delegated) {
		return []Account{}, 0, newAccount([common.AddressLength]byte{}, 0)
	}
	d := &liveStaking.delegated[n]
	op := d.operatorAt(height)
	var accs []Account
	for key, b := range liveStaking.records(TypeStakingEntry, []byte{byte(n)}) {
		addr := [common.AddressLength]byte([]byte(key[1:]))
		e := decoded(DecodeStakingEntry(addr, b))
		accs = append(accs, newAccount(addr, e.Stake))
	}
	var operatorStake int64
	if inView(n) {
		operatorStake = liveStaking.entry(n, op).Stake
	}
	return accs, d.Total, newAccount(op, operatorStake)
}

// stakedInDelegatedAccount is the total staked in delegated account n, for
// readers that weigh by stake and need no operator (price weight).
func stakedInDelegatedAccount(n int) int64 {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	if n < 0 || n >= len(liveStaking.delegated) {
		return 0
	}
	return liveStaking.delegated[n].Total
}
