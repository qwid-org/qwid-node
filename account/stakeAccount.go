package account

import (
	"bytes"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

type StakingAccount struct {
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
	OperationalSince int64                     `json:"operational_since,omitempty"`
	LastStakeHeight  int64                     `json:"last_stake_height,omitempty"`
	StakingDetails   map[int64][]StakingDetail `json:"staking_details,omitempty"` // block number as key of map
}

type StakingDetail struct {
	Amount      int64 `json:"amount"`
	Reward      int64 `json:"reward"`
	LastUpdated int64 `json:"last_updated"`
}

// pruneStakingDetails folds detail entries older than
// common.StakingDetailsRetentionBlocks below height into a single aggregate
// entry at key 0. Rewards append an entry EVERY block, so without this the
// map grows one entry per block forever and the staking snapshot marshals
// O(chain history). Consensus reads details only inside the maturity window
// (MinNumberOfBlocksInStake blocks below the parent, far inside the
// retention; maturedStakeOf, and the state root via MaturityWindowDeposits),
// so folding them changes no validation, and the totals a wallet shows stay exact because amounts and
// rewards are summed, never dropped. Callers hold stakingRWMutex.
func pruneStakingDetails(acc *StakingAccount, height int64) {
	cutoff := height - common.StakingDetailsRetentionBlocks
	if cutoff <= 0 || acc.StakingDetails == nil {
		return
	}
	agg := StakingDetail{}
	if existing, ok := acc.StakingDetails[0]; ok && len(existing) > 0 {
		// Previous aggregate (or genesis-height details) - keep folding into it.
		for _, d := range existing {
			agg.Amount += d.Amount
			agg.Reward += d.Reward
			if d.LastUpdated > agg.LastUpdated {
				agg.LastUpdated = d.LastUpdated
			}
		}
	}
	folded := false
	for h, details := range acc.StakingDetails {
		if h == 0 || h >= cutoff {
			continue
		}
		for _, d := range details {
			agg.Amount += d.Amount
			agg.Reward += d.Reward
			if d.LastUpdated > agg.LastUpdated {
				agg.LastUpdated = d.LastUpdated
			}
		}
		delete(acc.StakingDetails, h)
		folded = true
	}
	if folded {
		acc.StakingDetails[0] = []StakingDetail{agg}
	}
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
func Stake(staker [20]byte, delegatedAccount int, amount, height, stakingTime int64, operational bool) error {
	return StakeLocked(staker, delegatedAccount, amount, 0, 0, height, stakingTime, operational, 0)
}

// StakeLocked applies the owner's own stake into accb, recording a lock (if
// any) as the owner's, with the slot mask slots.
func StakeLocked(staker [20]byte, delegatedAccount int, amount, lockedAmount, releasePerBlock, height, stakingTime int64, operational bool, slots byte) error {
	return stake(staker[:], amount, height, stakingTime, delegatedAccount, operational, lockedAmount, releasePerBlock, false, staker, slots)
}

// StakeLockedFor applies a locked stake paid by sender into accb, recording
// sender and the slot mask of its signature with the lock. It neither checks
// nor restarts the owner's MinNumberOfBlocksInStake delay (S4-07): that delay
// paces the owner's own staking, and letting a third party restart it
// allowed a deposit every 36 blocks to stop the owner from ever unstaking. A
// third party can never make the owner operational. accb need not have a
// staking entry yet.
func StakeLockedFor(staker, sender [20]byte, delegatedAccount int, amount, lockedAmount, releasePerBlock, height, stakingTime int64, slots byte) error {
	accb := staker[:]
	return stake(accb, amount, height, stakingTime, delegatedAccount, false, lockedAmount, releasePerBlock, true, sender, slots)
}

func stake(accb []byte, amount int64, height int64, stakingTime int64, delegatedAccount int, operational bool, lockedAmount int64, releasePerBlock int64, thirdParty bool, sender [common.AddressLength]byte, slots byte) error {
	if len(accb) != common.AddressLength {
		return fmt.Errorf("wrong address length, must be %v", common.AddressLength)
	}
	if delegatedAccount < 1 || delegatedAccount >= len(stakingState) {
		return fmt.Errorf("invalid delegated account %d", delegatedAccount)
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	acc := stakingState[delegatedAccount].AllStakingAccounts[[common.AddressLength]byte(accb)]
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
		acc.fillLockRecords()
		acc.LockedInitBlock = append(acc.LockedInitBlock, height)
		acc.LockedAmount = append(acc.LockedAmount, lockedAmount)
		acc.ReleasePerBlock = append(acc.ReleasePerBlock, releasePerBlock)
		acc.LockSender = append(acc.LockSender, common.Address{ByteValue: sender})
		acc.LockSlots = append(acc.LockSlots, slots)
	}
	sd := StakingDetail{
		Amount:      amount,
		Reward:      0,
		LastUpdated: stakingTime,
	}
	// AC-C3: only lazily initialize the map when nil; never replace it, which
	// would erase the staking history recorded at all other heights.
	if acc.StakingDetails == nil {
		acc.StakingDetails = map[int64][]StakingDetail{}
	}
	if _, ok := acc.StakingDetails[height]; !ok {
		acc.StakingDetails[height] = []StakingDetail{}
	}
	acc.StakingDetails[height] = append(acc.StakingDetails[height], sd)
	pruneStakingDetails(&acc, height)
	da := common.GetDelegatedAccountAddress(int16(delegatedAccount))
	copy(acc.DelegatedAccount[:], da.GetBytes())
	copy(acc.Address[:], accb[:])
	// Marked before the write: the first mark reads the parent's stakers.
	markOperatorTouched(delegatedAccount)
	stakingState[delegatedAccount].AllStakingAccounts[acc.Address] = acc
	stakingState[delegatedAccount].StakeChangedAt = stakingTime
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
	if brokenSlots == 0 {
		return nil, nil
	}
	type credit struct {
		to     [common.AddressLength]byte
		amount int64
	}
	var credits []credit
	stakingRWMutex.Lock()
	for n := 1; n < len(stakingState); n++ {
		all := stakingState[n].AllStakingAccounts
		changed := false
		for _, address := range sortedStakerAddresses(all) {
			sa := all[address]
			remove := map[int]bool{}
			moved := int64(0)
			var returned [][2]int64 // (lock height, amount) for returnDeposit
			for i := range sa.LockedAmount {
				if sa.LockSlotsOf(i)&brokenSlots == 0 || !lockYoungAt(sa.LockedInitBlock[i], height) {
					continue
				}
				remove[i] = true
				sender := sa.LockSenderOf(i)
				if sender == sa.Address {
					continue
				}
				// Never more than the entry still holds (unstakeRefusal keeps
				// StakedBalance >= the locked total, so this is the remainder).
				r := sa.LockedRemainder(i, height)
				if left := sa.StakedBalance - moved; r > left {
					r = left
				}
				if r > 0 {
					moved += r
					credits = append(credits, credit{to: sender, amount: r})
					returned = append(returned, [2]int64{sa.LockedInitBlock[i], r})
				}
			}
			if len(remove) == 0 {
				continue
			}
			if !changed {
				// Before the first change to n: the mark reads the
				// stakers before the block (Task 4's parent-judged rule).
				markOperatorTouched(n)
				changed = true
			}
			for _, ret := range returned {
				returnDeposit(&sa, ret[0], ret[1])
			}
			sa.removeLocks(remove)
			if moved > 0 {
				sa.StakedBalance -= moved
				if sa.StakedBalance == 0 {
					sa.OperationalAccount = false
					sa.OperationalSince = 0
				}
				stakingState[n].StakeChangedAt = blockTime
			}
			all[address] = sa
		}
		if changed {
			touched = append(touched, n)
		}
	}
	BumpStakingGeneration()
	stakingRWMutex.Unlock()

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

// returnDeposit takes r, the part of the lock made at initBlock that a void
// returns, back out of the lock's deposit in sa's staking details: from the
// positive deposits at initBlock (never below zero) - the record
// maturedStakeOf and MaturityWindowDeposits read - and what they do not
// cover (the deposit was folded by pruneStakingDetails) from the key-0
// aggregate, which no maturity window includes. The details keep summing to
// the staked balance. No negative entry is written.
func returnDeposit(sa *StakingAccount, initBlock, r int64) {
	if sa.StakingDetails == nil {
		return
	}
	if initBlock != 0 {
		if ds, ok := sa.StakingDetails[initBlock]; ok {
			ds = append([]StakingDetail(nil), ds...)
			for j := range ds {
				if r == 0 {
					break
				}
				if ds[j].Amount <= 0 {
					continue
				}
				take := ds[j].Amount
				if take > r {
					take = r
				}
				ds[j].Amount -= take
				r -= take
			}
			sa.StakingDetails[initBlock] = ds
		}
	}
	if r == 0 {
		return
	}
	if agg, ok := sa.StakingDetails[0]; ok && len(agg) > 0 {
		agg = append([]StakingDetail(nil), agg...)
		agg[0].Amount -= r
		sa.StakingDetails[0] = agg
	}
}

// sortedStakerAddresses is the keys of all in ascending byte order.
func sortedStakerAddresses(all map[[common.AddressLength]byte]StakingAccount) [][common.AddressLength]byte {
	keys := make([][common.AddressLength]byte, 0, len(all))
	for k := range all {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })
	return keys
}

// StakeChangeRefusal says why the owner's own stake (amount > 0) or unstake
// (amount < 0) into delegated account n would fail at height, or nil. It is
// the rule Stake and Unstake apply, exposed so that the block check refuses
// exactly what the apply pass refuses: a transaction passing the check and
// failing when applied invalidates a block every node has already received
// (audit 2026-11-12 F-TX-04). A locked stake paid into someone else's account
// (StakeLockedFor) is not paced and is not judged here.
func StakeChangeRefusal(staker [20]byte, n int, amount, height int64) error {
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
	return maturedStakeOf(&stakingState, n, height, common.MinNumberOfBlocksInStake)
}

// maturedStakeOf is MaturedStakeInDelegatedAccount over the staking state s:
// the sum over the entries e of max(0, StakedBalance_e - windowDeposits_e),
// windowDeposits_e being what MaturityWindowDeposits commits for e.
//
// The floor is per entry because a third-party lock (StakeLockedFor) records
// its deposit in the RECIPIENT's entry without moving the recipient's
// LastStakeHeight (the pacing exemption: otherwise a lock every 36 blocks
// would stop the owner from ever unstaking). The recipient may therefore
// unstake it as soon as it is released, leaving a deposit in the window with
// no balance behind it. Summed across entries that deposit used to lower the
// whole delegated account's matured stake for the window, which on a
// one-validator chain with no margin left no eligible producer for good. An
// entry's own deposits are paced, so only such early-withdrawn third-party
// deposits ever exceed an entry's balance, and they now count zero for that
// entry alone.
func maturedStakeOf(s *[256]StakingAccountsType, n int, height, window int64) int64 {
	if n <= 0 || n >= len(s) {
		return 0
	}
	total := int64(0)
	for _, sa := range s[n].AllStakingAccounts {
		matured := sa.StakedBalance
		for h, details := range sa.StakingDetails {
			if !inMaturityWindow(h, height, window) {
				continue
			}
			matured -= positiveDeposits(details)
		}
		if matured > 0 {
			total += matured
		}
	}
	return total
}

// inMaturityWindow reports whether staking detail key h falls in the window
// blocks up to and including height. Key 0 (genesis details and the
// pruneStakingDetails aggregate) never does.
func inMaturityWindow(h, height, window int64) bool {
	return h > 0 && h > height-window && h <= height
}

func positiveDeposits(details []StakingDetail) int64 {
	sum := int64(0)
	for _, d := range details {
		if d.Amount > 0 {
			sum += d.Amount
		}
	}
	return sum
}

// HeightAmount is one height and an amount at it.
type HeightAmount struct {
	Height int64
	Amount int64
}

// MaturityWindowDeposits is exactly what maturedStakeOf subtracts for sa: the
// positive deposits per height in the window blocks up to and including
// height, by ascending height, heights without a positive deposit left out.
// The state root commits to it (audit 2026-12-04 M9). The caller holds
// stakingRWMutex.
func MaturityWindowDeposits(sa StakingAccount, height, window int64) []HeightAmount {
	var out []HeightAmount
	for h, details := range sa.StakingDetails {
		if !inMaturityWindow(h, height, window) {
			continue
		}
		if amt := positiveDeposits(details); amt != 0 {
			out = append(out, HeightAmount{Height: h, Amount: amt})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Height < out[j].Height })
	return out
}

func Unstake(staker [20]byte, delegatedAccount int, amount, height, stakingTime int64) error {
	accb := staker[:]
	if delegatedAccount < 1 || delegatedAccount >= len(stakingState) {
		return fmt.Errorf("invalid delegated account %d", delegatedAccount)
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	acc, present := stakingState[delegatedAccount].AllStakingAccounts[[common.AddressLength]byte(accb)]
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
	sd := StakingDetail{
		Amount:      amount,
		LastUpdated: stakingTime,
	}
	// AC-C3: only lazily initialize the map when nil; never replace it, which
	// would erase the staking history recorded at all other heights.
	if acc.StakingDetails == nil {
		acc.StakingDetails = map[int64][]StakingDetail{}
	}
	if _, ok := acc.StakingDetails[height]; !ok {
		acc.StakingDetails[height] = []StakingDetail{}
	}
	acc.StakingDetails[height] = append(acc.StakingDetails[height], sd)
	pruneStakingDetails(&acc, height)

	// Marked before the write: the first mark reads the parent's stakers.
	markOperatorTouched(delegatedAccount)
	stakingState[delegatedAccount].AllStakingAccounts[acc.Address] = acc
	stakingState[delegatedAccount].StakeChangedAt = stakingTime
	return nil
}

func rewardStaker(accb []byte, reward int64, height int64, delegatedAccount int) error {
	if len(accb) != common.AddressLength {
		return fmt.Errorf("wrong address length, must be %v", common.AddressLength)
	}
	if delegatedAccount < 1 || delegatedAccount >= len(stakingState) {
		return fmt.Errorf("invalid delegated account %d", delegatedAccount)
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	acc, present := stakingState[delegatedAccount].AllStakingAccounts[[common.AddressLength]byte(accb)]
	if !present {
		return fmt.Errorf("no account present in rewarding account")
	}
	defer BumpStakingGeneration()
	if reward < 0 {
		return fmt.Errorf("reward has to be larger than 0")
	}

	acc.StakingRewards += reward
	sd := StakingDetail{
		Amount:      0,
		Reward:      reward,
		LastUpdated: time.Now().Unix(),
	}
	// AC-C3: only lazily initialize the map when nil; never replace it, which
	// would erase the staking history recorded at all other heights.
	if acc.StakingDetails == nil {
		acc.StakingDetails = map[int64][]StakingDetail{}
	}
	if _, ok := acc.StakingDetails[height]; !ok {
		acc.StakingDetails[height] = []StakingDetail{}
	}
	acc.StakingDetails[height] = append(acc.StakingDetails[height], sd)
	pruneStakingDetails(&acc, height)
	stakingState[delegatedAccount].AllStakingAccounts[acc.Address] = acc
	return nil
}

func WithdrawReward(staker [20]byte, delegatedAccount int, amount, height int64) error {
	accb := staker[:]
	if delegatedAccount < 1 || delegatedAccount >= len(stakingState) {
		return fmt.Errorf("invalid delegated account %d", delegatedAccount)
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	acc, present := stakingState[delegatedAccount].AllStakingAccounts[[common.AddressLength]byte(accb)]
	if !present {
		return fmt.Errorf("no account present in withdraw rewarding")
	}
	defer BumpStakingGeneration()
	if amount >= 0 {
		return fmt.Errorf("withdraw amount has to be larger than 0")
	}

	if acc.StakingRewards+amount < 0 {
		return fmt.Errorf("insufficient rewards balance to withdraw")
	}
	acc.StakingRewards += amount
	sd := StakingDetail{
		Amount:      0,
		Reward:      amount,
		LastUpdated: time.Now().Unix(),
	}
	// AC-C3: only lazily initialize the map when nil; never replace it, which
	// would erase the staking history recorded at all other heights.
	if acc.StakingDetails == nil {
		acc.StakingDetails = map[int64][]StakingDetail{}
	}
	if _, ok := acc.StakingDetails[height]; !ok {
		acc.StakingDetails[height] = []StakingDetail{}
	}
	acc.StakingDetails[height] = append(acc.StakingDetails[height], sd)
	pruneStakingDetails(&acc, height)

	stakingState[delegatedAccount].AllStakingAccounts[acc.Address] = acc
	return nil
}

// Marshal converts StakingAccount to a binary format.
func (sa StakingAccount) Marshal() []byte {

	var buffer bytes.Buffer

	// StakedBalance, StakingRewards
	buffer.Write(common.GetByteInt64(sa.StakedBalance))
	buffer.Write(common.GetByteInt64(sa.StakingRewards))
	numLocked := len(sa.LockedAmount)
	buffer.Write(common.GetByteInt64(int64(numLocked)))
	for ind := 0; ind < numLocked; ind++ {
		buffer.Write(common.GetByteInt64(sa.LockedAmount[ind]))
		buffer.Write(common.GetByteInt64(sa.ReleasePerBlock[ind]))
		buffer.Write(common.GetByteInt64(sa.LockedInitBlock[ind]))
	}
	// Address length and Address
	buffer.Write(sa.DelegatedAccount[:])
	// Address length and Address
	buffer.Write(sa.Address[:])
	buffer.Write([]byte{common.BoolToByte(sa.OperationalAccount)})
	// StakingDetails count
	buffer.Write(common.GetByteInt64(int64(len(sa.StakingDetails))))

	// StakingDetails, in ascending key order: ranging over the map wrote a
	// different byte order every time, so two nodes' snapshots of the same
	// state never compared equal (S4-10).
	keys := make([]int64, 0, len(sa.StakingDetails))
	for key := range sa.StakingDetails {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	for _, key := range keys {
		details := sa.StakingDetails[key]
		buffer.Write(common.GetByteInt64(key))
		buffer.Write(common.GetByteInt64(int64(len(details))))

		for _, detail := range details {
			buffer.Write(common.GetByteInt64(detail.Amount))
			buffer.Write(common.GetByteInt64(detail.Reward))
			buffer.Write(common.GetByteInt64(detail.LastUpdated))
		}
	}
	// Appended for backward-compatible decoding of existing snapshots.
	buffer.Write(common.GetByteInt64(sa.OperationalSince))
	// LastStakeHeight gates the MinNumberOfBlocksInStake delay in Stake and
	// Unstake, so it is consensus data and has to round-trip. Appended last,
	// for the same backward-compatible reason as OperationalSince.
	buffer.Write(common.GetByteInt64(sa.LastStakeHeight))
	// Lock records (stage 2C), one per lock in LockedAmount's order: sender
	// (20 bytes) and slot mask (1 byte), after their count. Appended last.
	buffer.Write(common.GetByteInt64(int64(numLocked)))
	for ind := 0; ind < numLocked; ind++ {
		sender := sa.LockSenderOf(ind)
		buffer.Write(sender[:])
		buffer.WriteByte(sa.LockSlotsOf(ind))
	}

	return buffer.Bytes()
}

// Unmarshal decodes StakingAccount from a binary format.
func (sa *StakingAccount) Unmarshal(data []byte) error {

	buffer := bytes.NewBuffer(data)
	// Ensure there's enough data for StakedBalance and StakingRewards
	if buffer.Len() < 16+8+2*common.AddressLength {
		return fmt.Errorf("insufficient data for StakedBalance and StakingRewards")
	}
	// StakedBalance, StakingRewards
	sa.StakedBalance = common.GetInt64FromByte(buffer.Next(8))
	sa.StakingRewards = common.GetInt64FromByte(buffer.Next(8))
	numLocked := common.GetInt64FromByte(buffer.Next(8))
	// Each locked entry is three int64s (24 bytes). Bound the count by the bytes
	// present so a corrupt count cannot drive an out-of-range read inside the
	// loop, and reject a negative one (QWID-2026-14).
	if numLocked < 0 || numLocked > int64(buffer.Len())/24 {
		return fmt.Errorf("invalid locked-amount count %d for %d bytes", numLocked, buffer.Len())
	}

	sa.LockedAmount = []int64{}
	sa.ReleasePerBlock = []int64{}
	sa.LockedInitBlock = []int64{}
	for ind := int64(0); ind < numLocked; ind++ {
		sa.LockedAmount = append(sa.LockedAmount, common.GetInt64FromByte(buffer.Next(8)))
		sa.ReleasePerBlock = append(sa.ReleasePerBlock, common.GetInt64FromByte(buffer.Next(8)))
		sa.LockedInitBlock = append(sa.LockedInitBlock, common.GetInt64FromByte(buffer.Next(8)))
	}
	// The two addresses, the one-byte operational flag, and the 8-byte details
	// count must all be present before they are read: buffer.Next(1)[0] panics
	// on an empty buffer and GetInt64FromByte panics on a short slice (QWID-2026-14).
	if buffer.Len() < 2*common.AddressLength+1+8 {
		return fmt.Errorf("insufficient data for staking account addresses and details count")
	}
	// Address
	copy(sa.DelegatedAccount[:], buffer.Next(common.AddressLength))
	copy(sa.Address[:], buffer.Next(common.AddressLength))
	sa.OperationalAccount = false
	if buffer.Next(1)[0] > 0 {
		sa.OperationalAccount = true
	}
	// StakingDetails. Each outer entry is at least a key + inner count (16 bytes).
	detailsCount := common.GetInt64FromByte(buffer.Next(8))
	if detailsCount < 0 || detailsCount > int64(buffer.Len())/16 {
		return fmt.Errorf("invalid staking details count %d for %d bytes", detailsCount, buffer.Len())
	}
	sa.StakingDetails = make(map[int64][]StakingDetail, safeMapHint(detailsCount))

	for i := int64(0); i < detailsCount; i++ {
		// Ensure there's enough data for the key and the detail count
		if buffer.Len() < 16 {
			return fmt.Errorf("insufficient data for key and detail count at detail %d", i)
		}
		key := common.GetInt64FromByte(buffer.Next(8))
		detailCount := common.GetInt64FromByte(buffer.Next(8))
		// Each StakingDetail is three int64s (24 bytes); bound the count by the
		// bytes present and reject a negative one before make (QWID-2026-14).
		if detailCount < 0 || detailCount > int64(buffer.Len())/24 {
			return fmt.Errorf("invalid staking detail count %d for %d bytes at detail %d", detailCount, buffer.Len(), i)
		}

		details := make([]StakingDetail, detailCount)
		for j := int64(0); j < detailCount; j++ {
			// Ensure there's enough data for each StakingDetail
			if buffer.Len() < 24 {
				return fmt.Errorf("insufficient data for StakingDetail at detail %d, entry %d", i, j)
			}
			amount := common.GetInt64FromByte(buffer.Next(8))
			reward := common.GetInt64FromByte(buffer.Next(8))
			lastUpdated := common.GetInt64FromByte(buffer.Next(8))

			details[j] = StakingDetail{
				Amount:      amount,
				Reward:      reward,
				LastUpdated: lastUpdated,
			}
		}

		sa.StakingDetails[key] = details
	}
	if buffer.Len() >= 8 {
		sa.OperationalSince = common.GetInt64FromByte(buffer.Next(8))
	}
	if buffer.Len() >= 8 {
		sa.LastStakeHeight = common.GetInt64FromByte(buffer.Next(8))
	}
	return sa.unmarshalLockRecords(buffer)
}

// unmarshalLockRecords reads the lock-record section Marshal appends last.
// Data written before it has none: its locks are the staker's own, mask 0.
func (sa *StakingAccount) unmarshalLockRecords(buffer *bytes.Buffer) error {
	sa.LockSender, sa.LockSlots = nil, nil
	if buffer.Len() == 0 {
		sa.fillLockRecords()
		return nil
	}
	const entry = int64(common.AddressLength + 1)
	if buffer.Len() < 8 {
		return fmt.Errorf("insufficient data for the lock-record count")
	}
	count := common.GetInt64FromByte(buffer.Next(8))
	if count != int64(len(sa.LockedAmount)) || int64(buffer.Len()) != count*entry {
		return fmt.Errorf("lock records: count %d for %d locks and %d bytes", count, len(sa.LockedAmount), buffer.Len())
	}
	sa.LockSender = make([]common.Address, 0, count)
	sa.LockSlots = make([]byte, 0, count)
	for i := int64(0); i < count; i++ {
		var a common.Address
		copy(a.ByteValue[:], buffer.Next(common.AddressLength))
		sa.LockSender = append(sa.LockSender, a)
		sa.LockSlots = append(sa.LockSlots, buffer.Next(1)[0])
	}
	return nil
}

// GetRandCommit returns the RANDAO commitment of delegated account n and the
// height of the block that made it (0: none).
func GetRandCommit(n int) ([common.HashLength]byte, int64) {
	if n <= 0 || n >= len(stakingState) {
		return [common.HashLength]byte{}, 0
	}
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	return stakingState[n].RandCommit, stakingState[n].RandCommitHeight
}

// SetRandCommit records the RANDAO commitment the block at height made for
// delegated account n, replacing the one that block revealed.
func SetRandCommit(n int, commit [common.HashLength]byte, height int64) error {
	if n <= 0 || n >= len(stakingState) {
		return fmt.Errorf("no delegated account %d for a RANDAO commitment", n)
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	defer BumpStakingGeneration()
	stakingState[n].RandCommit = commit
	stakingState[n].RandCommitHeight = height
	return nil
}

// ClearRandCommit removes delegated account n's RANDAO commitment: its next
// block reveals nothing. Called when a new operator is promoted.
func ClearRandCommit(n int) {
	if n <= 0 || n >= len(stakingState) {
		return
	}
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	defer BumpStakingGeneration()
	stakingState[n].RandCommit = [common.HashLength]byte{}
	stakingState[n].RandCommitHeight = 0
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
			MultiSignAddresses:    make([][20]byte, 0),
			TransactionsSender:    make([]common.Hash, 0),
			TransactionsRecipient: make([]common.Hash, 0),
		}
	}
	if n < 0 || n >= len(stakingState) {
		return []Account{}, 0, newAccount([common.AddressLength]byte{}, 0)
	}
	op := operatorAt(&stakingState[n], height)
	sum := int64(0)
	accs := []Account{}
	for _, sa := range stakingState[n].AllStakingAccounts {
		sum += sa.StakedBalance
		accs = append(accs, newAccount(sa.Address, sa.StakedBalance))
	}
	return accs, sum, newAccount(op, stakingState[n].AllStakingAccounts[op].StakedBalance)
}

// stakedInDelegatedAccount is the total staked in delegated account n, for
// readers that weigh by stake and need no operator (price weight).
func stakedInDelegatedAccount(n int) int64 {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	if n < 0 || n >= len(stakingState) {
		return 0
	}
	sum := int64(0)
	for _, sa := range stakingState[n].AllStakingAccounts {
		sum += sa.StakedBalance
	}
	return sum
}
