package account

import (
	"fmt"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/lockrank"
	"github.com/qwid-org/qwid-node/logger"
)

// AccountStored reports whether the parent state contains a native account.
func AccountStored(addr [common.AddressLength]byte) bool {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	_, ok := nativeAccounts.account(addr)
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
	AssertWriterRole()
	// AC-C1: hold the write lock across the entire read-check-write so two
	// concurrent AddBalance calls cannot both pass the funds check against the
	// same starting balance and overspend. The final write is done inline rather
	// than via SetBalance (which re-acquires the same non-reentrant lock).
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()

	acc, _ := nativeAccounts.account(address)
	next, ok := common.AddInt64Checked(acc.Balance, addedAmount)
	if !ok || next < 0 {
		return fmt.Errorf("insufficient funds or balance overflow")
	}
	acc.Balance = next
	return nativeAccounts.store(acc)
}

// UpdateAccount edits a detached copy under the write lock. Returning an
// error leaves both the stored account and its pending-policy index intact.
func UpdateAccount(addr [common.AddressLength]byte, height int64, edit func(*Account) error) error {
	AssertWriterRole()
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	a := nativeAccounts.normalised(addr, height)
	if err := edit(&a); err != nil {
		return err
	}
	a.Address = addr
	if err := accountRefusal(a); err != nil {
		return err
	}
	return nativeAccounts.store(a)
}

// HistoryCounters returns the two transaction counters. The staking event
// index is introduced when staking history leaves the consensus records.
func HistoryCounters(addr [common.AddressLength]byte) (sent, received, stakeEvents int64) {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	c := nativeAccounts.counters(addr)
	return c.Sent, c.Received, c.StakeEvents
}

var nativeAccounts accountFamily
var accountsRWMutex = lockrank.NewRWMutex(lockrank.Mirror)

// AddTransactionsSender records hashTxn as the sender's next history entry.
// The hash goes to the DB index at the account's current sequence number; the
// state keeps only the counter, so snapshots stay O(number of accounts). The
// counter moves only after the index write succeeded - on failure the entry is
// re-written when the transaction is re-applied.
func AddTransactionsSender(address [common.AddressLength]byte, hashTxn common.Hash) {
	AssertWriterRole()
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	c := nativeAccounts.counters(address)
	if err := appendTxHistory(common.TxHistorySentDBPrefix, address, c.Sent, hashTxn); err != nil {
		logger.GetLogger().Println("cannot store sender tx history entry:", err)
		return
	}
	c.Sent++
	nativeAccounts.setCounters(address, c)
}

func AddTransactionsRecipient(address [common.AddressLength]byte, hashTxn common.Hash) {
	AssertWriterRole()
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	c := nativeAccounts.counters(address)
	if err := appendTxHistory(common.TxHistoryReceivedDBPrefix, address, c.Received, hashTxn); err != nil {
		logger.GetLogger().Println("cannot store recipient tx history entry:", err)
		return
	}
	c.Received++
	nativeAccounts.setCounters(address, c)
}

// error is not checked one should do the checking before
func SetBalance(address [common.AddressLength]byte, balance int64) {
	AssertWriterRole()
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	acc, _ := nativeAccounts.account(address)
	acc.Balance = balance
	acc.Address = address
	if err := nativeAccounts.store(acc); err != nil {
		panic(err)
	}
}

// error is not checked one should do the checking before
func GetBalance(address [common.AddressLength]byte) int64 {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	a, _ := nativeAccounts.account(address)
	return a.Balance
}
