package account

import (
	"fmt"
	"github.com/qwid-org/qwid-node/logger"
	"sync"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

type AccountsType struct {
	bindExpiry  dueIndex
	AllAccounts map[[common.AddressLength]byte]Account `json:"all_accounts"`
	// Phase-1 recovery binds keyed by common.RecoveryBindKey(identity, tag, payload).
	RecoveryBinds map[[32]byte]RecoveryBind `json:"recovery_binds,omitempty"`
	Height        int64                     `json:"height"`
}

var nativeAccounts AccountsType
var accountsRWMutex sync.RWMutex

// AddTransactionsSender records hashTxn as the sender's next history entry.
// The hash goes to the DB index at the account's current sequence number; the
// state keeps only the counter, so snapshots stay O(number of accounts). The
// counter moves only after the index write succeeded - on failure the entry is
// re-written when the transaction is re-applied.
func AddTransactionsSender(address [common.AddressLength]byte, hashTxn common.Hash) {
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	acc, isOK := nativeAccounts.AllAccounts[address]
	if !isOK {
		// Create new account
		acc = Account{
			Balance: 0,
			Address: address,
		}
		logger.GetLogger().Println("AddTransactionsSender: created new account for", common.Bytes2Hex(address[:]))
	}
	if err := appendTxHistory(common.TxHistorySentDBPrefix, address, acc.SentCount, hashTxn); err != nil {
		logger.GetLogger().Println("cannot store sender tx history entry:", err)
	} else {
		acc.SentCount++
	}
	nativeAccounts.AllAccounts[address] = acc
}

// AddTransactionsRecipient is AddTransactionsSender for the receiving side.
func AddTransactionsRecipient(address [common.AddressLength]byte, hashTxn common.Hash) {
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	acc, isOK := nativeAccounts.AllAccounts[address]
	if !isOK {
		// Create new account for recipient
		acc = Account{
			Balance: 0,
			Address: address,
		}
		logger.GetLogger().Println("AddTransactionsRecipient: created new account for", common.Bytes2Hex(address[:]))
	}
	if err := appendTxHistory(common.TxHistoryReceivedDBPrefix, address, acc.ReceivedCount, hashTxn); err != nil {
		logger.GetLogger().Println("cannot store recipient tx history entry:", err)
	} else {
		acc.ReceivedCount++
	}
	nativeAccounts.AllAccounts[address] = acc
}

// error is not checked one should do the checking before
func SetBalance(address [common.AddressLength]byte, balance int64) {
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	acc := nativeAccounts.AllAccounts[address]
	acc.Balance = balance
	acc.Address = address
	nativeAccounts.AllAccounts[address] = acc
}

// error is not checked one should do the checking before
func GetBalance(address [common.AddressLength]byte) int64 {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	return nativeAccounts.AllAccounts[address].Balance
}

// Marshal encodes the account family under the AC key for the snapshot height.
func (at AccountsType) Marshal() []byte {
	return encodeFamilySnapshot(at.records(true))
}

func (at AccountsType) records(includeHistory bool) familyRecords {
	rows := familyRecords{}
	var supply SupplyTotals
	for addr, a := range at.AllAccounts {
		rows.put(TypeAccount, string(addr[:]), EncodeAccount(a))
		if includeHistory {
			rows.put(TypeHistoryCounters, string(addr[:]), EncodeCounters(Counters{Sent: a.SentCount, Received: a.ReceivedCount}))
		}
		total, ok := common.AddInt64Checked(supply.Balances, a.Balance)
		if !ok {
			panic("account snapshot balance total overflow")
		}
		supply.Balances = total
	}
	for key, b := range at.RecoveryBinds {
		rows.put(TypeRecoveryBind, string(key[:]), EncodeRecoveryBind(b))
	}
	rows.put(TypeSupplyTotals, "", EncodeSupplyTotals(supply))
	return rows
}

func (at *AccountsType) Unmarshal(data []byte) error {
	rows, err := decodeFamilySnapshot(data, validateAccountRecord)
	if err != nil {
		return err
	}
	restored := AccountsType{AllAccounts: make(map[[20]byte]Account), RecoveryBinds: make(map[[32]byte]RecoveryBind)}
	var total int64
	for key, value := range rows[TypeAccount] {
		addr := [20]byte([]byte(key))
		acc, _ := DecodeAccount(addr, value)
		sum, ok := common.AddInt64Checked(total, acc.Balance)
		if !ok {
			return fmt.Errorf("account snapshot balance total overflow")
		}
		total = sum
		restored.AllAccounts[addr] = acc
	}
	var supply SupplyTotals
	if value := rows[TypeSupplyTotals][""]; value != nil {
		supply, _ = DecodeSupplyTotals(value)
	}
	if supply != (SupplyTotals{Balances: total}) {
		return fmt.Errorf("account snapshot totals do not match balances")
	}
	for key, value := range rows[TypeHistoryCounters] {
		addr := [20]byte([]byte(key))
		counters, _ := DecodeCounters(value)
		if counters.StakeEvents != 0 {
			return fmt.Errorf("unexpected stake event count")
		}
		a := restored.AllAccounts[addr]
		a.Address = addr
		a.SentCount = counters.Sent
		a.ReceivedCount = counters.Received
		restored.AllAccounts[addr] = a
	}
	for key, value := range rows[TypeRecoveryBind] {
		b, _ := DecodeRecoveryBind(value)
		restored.RecoveryBinds[[32]byte([]byte(key))] = b
	}
	restored.rebuildBindExpiry()
	*at = restored
	return nil
}

func StoreAccounts(height int64) error {
	if height < 0 {
		height = common.GetHeight()
	}
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	k := nativeAccounts.Marshal()
	hb := common.GetByteInt64(height)
	prefix := append(common.AccountsDBPrefix[:], hb...)
	err := database.MainDB.Put(prefix, k[:])
	if err != nil {
		logger.GetLogger().Println("cannot store accounts", err)
		return err
	}
	raiseLastStoredHeightMeta(common.AccountsDBPrefix, height)
	return nil
}

func RemoveAccountsFromDB(height int64) error {
	hb := common.GetByteInt64(height)
	prefix := append(common.AccountsDBPrefix[:], hb...)
	err := database.MainDB.Delete(prefix)
	if err != nil {
		logger.GetLogger().Println("cannot remove account", err)
		return err
	}
	return nil
}

func LoadAccounts(height int64) error {
	var err error
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	if height < 0 {
		height, err = LastHeightStoredInAccounts()
		if err != nil {
			logger.GetLogger().Println(err)
		}
	}

	hb := common.GetByteInt64(height)
	prefix := append(common.AccountsDBPrefix[:], hb...)
	b, err := database.MainDB.Get(prefix)
	if err != nil || b == nil {
		logger.GetLogger().Println("cannot load accounts", err)
		return err
	}
	var restored AccountsType
	err = restored.Unmarshal(b)
	if err != nil {
		logger.GetLogger().Println("cannot unmarshal accounts")
		return err
	}
	restored.Height = height
	nativeAccounts = restored
	// The pending-policy index is derived from the state (policy.go).
	rebuildPendingPolicyIndexLocked()
	return nil
}

// AccountsStoredAtHeight reports whether an accounts snapshot exists for height.
// Used by the rewind path to find a height it can actually restore state from,
// instead of aborting on the first missing snapshot.
func AccountsStoredAtHeight(height int64) bool {
	if height < 0 {
		return false
	}
	ib := common.GetByteInt64(height)
	prefix := append(common.AccountsDBPrefix[:], ib...)
	ok, err := database.MainDB.IsKey(prefix)
	return err == nil && ok
}

func LastHeightStoredInAccounts() (int64, error) {
	// Snapshots are stored once per sync batch, so heights have gaps and the
	// authoritative answer lives in the meta key. The contiguity-assuming
	// search below remains only as the fallback for databases from before the
	// meta key existed - those really are contiguous.
	if h, ok := lastStoredHeightMeta(common.AccountsDBPrefix); ok {
		return h, nil
	}
	// AC-M8: find the highest stored height in O(log n) instead of an O(n) linear
	// scan from 0.
	return database.LastContiguousHeight(database.MainDB, func(h int64) []byte {
		return append(common.AccountsDBPrefix[:], common.GetByteInt64(h)...)
	})
}
