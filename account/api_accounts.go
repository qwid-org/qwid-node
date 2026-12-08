package account

import (
	"fmt"
	"github.com/qwid-org/qwid-node/common"
)

// AccountStored reports whether the parent state contains a native account.
func AccountStored(addr [common.AddressLength]byte) bool {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	_, ok := nativeAccounts.AllAccounts[addr]
	return ok
}

// SenderKnown also permits release of a staker's position in the named
// delegated account when the sender has no account record of its own.
func SenderKnown(sender [common.AddressLength]byte, unstakeOrWithdrawFrom int) bool {
	if AccountStored(sender) {
		return true
	}
	if unstakeOrWithdrawFrom < 1 || unstakeOrWithdrawFrom > 255 {
		return false
	}
	e := GetStakingEntry(unstakeOrWithdrawFrom, sender)
	return e.Stake != 0 || e.Rewards != 0 || e.LastStakeHeight != 0 || len(e.Locks) > 0
}

func AddBalance(address [common.AddressLength]byte, addedAmount int64) error {
	// AC-C1: hold the write lock across the entire read-check-write so two
	// concurrent AddBalance calls cannot both pass the funds check against the
	// same starting balance and overspend. The final write is done inline rather
	// than via SetBalance (which re-acquires the same non-reentrant lock).
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()

	acc, ok := nativeAccounts.AllAccounts[address]
	if !ok {
		acc = Account{
			Balance:               0,
			Address:               address,
			TransactionDelay:      0,
			MultiSignNumber:       0,
			MultiSignAddresses:    make([][20]byte, 0),
			TransactionsSender:    make([]common.Hash, 0),
			TransactionsRecipient: make([]common.Hash, 0),
		}
		nativeAccounts.AllAccounts[address] = acc
	}
	if acc.Balance+addedAmount < 0 {
		return fmt.Errorf("Not enough funds on account")
	}
	acc.Balance += addedAmount
	nativeAccounts.AllAccounts[address] = acc
	return nil
}

// UpdateAccount edits a detached copy under the write lock. Returning an
// error leaves both the stored account and its pending-policy index intact.
func UpdateAccount(addr [common.AddressLength]byte, height int64, edit func(*Account) error) error {
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	a := cloneAccount(nativeAccounts.AllAccounts[addr])
	a.Address = addr
	a.promoteMatured(height)
	if err := edit(&a); err != nil {
		return err
	}
	a.Address = addr
	if nativeAccounts.AllAccounts == nil {
		nativeAccounts.AllAccounts = make(map[[common.AddressLength]byte]Account)
	}
	storePolicyAccountLocked(addr, cloneAccount(a))
	return nil
}

// HistoryCounters returns the two transaction counters. The staking event
// index is introduced when staking history leaves the consensus records.
func HistoryCounters(addr [common.AddressLength]byte) (sent, received, stakeEvents int64) {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	a := nativeAccounts.AllAccounts[addr]
	return a.SentCount, a.ReceivedCount, 0
}

// InitEmptyNativeState initializes the maps before writing a fresh genesis.
func InitEmptyNativeState() {
	accountsRWMutex.Lock()
	nativeAccounts = AccountsType{AllAccounts: map[[common.AddressLength]byte]Account{}}
	pendingPolicies.of, pendingPolicies.set = nil, nil
	accountsRWMutex.Unlock()

	resetStaking()

	dexRWMutex.Lock()
	dexState = DexAccountsType{AllDexAccounts: map[[common.AddressLength]byte]DexAccount{}}
	dexRWMutex.Unlock()
}

func resetStaking() {
	stakingRWMutex.Lock()
	for i := range stakingState {
		stakingState[i] = StakingAccountsType{AllStakingAccounts: map[[common.AddressLength]byte]StakingAccount{}}
	}
	operatorTouched = [256]bool{}
	stakersBefore = [256]map[[common.AddressLength]byte]bool{}
	BumpStakingGeneration()
	stakingRWMutex.Unlock()
}
