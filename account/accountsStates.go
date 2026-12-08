package account

import (
	"fmt"
	"github.com/qwid-org/qwid-node/logger"
	"sync"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

type AccountsType struct {
	supply      SupplyTotals
	history     familyRecords
	breaks      []int64
	AllAccounts map[[common.AddressLength]byte]Account `json:"all_accounts"`
	// Phase-1 recovery binds keyed by common.RecoveryBindKey(identity, tag, payload).
	RecoveryBinds map[[32]byte]RecoveryBind `json:"recovery_binds,omitempty"`
	Height        int64                     `json:"height"`
}

var nativeAccounts accountFamily
var accountsRWMutex sync.RWMutex

// AddTransactionsSender records hashTxn as the sender's next history entry.
// The hash goes to the DB index at the account's current sequence number; the
// state keeps only the counter, so snapshots stay O(number of accounts). The
// counter moves only after the index write succeeded - on failure the entry is
// re-written when the transaction is re-applied.
func AddTransactionsSender(address [common.AddressLength]byte, hashTxn common.Hash) {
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

func AddTransactionsRecipient(address [20]byte, hashTxn common.Hash) {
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

// Marshal encodes the account family under the AC key for the snapshot height.
func (at AccountsType) Marshal() []byte {
	return encodeFamilySnapshot(at.records())
}

func (at AccountsType) records() familyRecords {
	rows := familyRecords{}
	supply := SupplyTotals{Staked: at.supply.Staked, Rewards: at.supply.Rewards}
	for addr, a := range at.AllAccounts {
		rows.put(TypeAccount, string(addr[:]), EncodeAccount(a))
		total, ok := common.AddInt64Checked(supply.Balances, a.Balance)
		if !ok {
			panic("account snapshot balance total overflow")
		}
		supply.Balances = total
	}
	rows[TypeHistoryCounters] = at.history[TypeHistoryCounters]
	rows.put(TypeSchemeBreaks, "", EncodeSchemeBreaks(at.breaks))
	for key, b := range at.RecoveryBinds {
		rows.put(TypeRecoveryBind, string(key[:]), EncodeRecoveryBind(b))
	}
	rows.put(TypeSupplyTotals, "", EncodeSupplyTotals(supply))
	return rows
}

func decodeAccountSnapshot(data []byte) (familyRecords, error) {
	rows, err := decodeFamilySnapshot(data, validateAccountRecord)
	if err != nil {
		return nil, err
	}
	var total int64
	for key, value := range rows[TypeAccount] {
		a := decoded(DecodeAccount([20]byte([]byte(key)), value))
		var ok bool
		total, ok = common.AddInt64Checked(total, a.Balance)
		if !ok {
			return nil, fmt.Errorf("account snapshot balance total overflow")
		}
	}
	var supply SupplyTotals
	if value := rows[TypeSupplyTotals][""]; value != nil {
		supply = decoded(DecodeSupplyTotals(value))
	}
	if supply.Balances != total {
		return nil, fmt.Errorf("account snapshot totals do not match balances")
	}
	return rows, nil
}

func (at *AccountsType) Unmarshal(data []byte) error {
	rows, err := decodeAccountSnapshot(data)
	if err != nil {
		return err
	}
	restored := AccountsType{AllAccounts: map[[20]byte]Account{}, RecoveryBinds: map[[32]byte]RecoveryBind{}}
	restored.supply = (&accountFamily{rows: rows}).supplyTotals()
	for key, value := range rows[TypeAccount] {
		addr := [20]byte([]byte(key))
		restored.AllAccounts[addr] = decoded(DecodeAccount(addr, value))
	}
	if v := rows[TypeSchemeBreaks][""]; v != nil {
		restored.breaks = decoded(DecodeSchemeBreaks(v))
	}
	restored.history = familyRecords{TypeHistoryCounters: rows[TypeHistoryCounters]}
	for key, value := range rows[TypeRecoveryBind] {
		b, _ := DecodeRecoveryBind(value)
		restored.RecoveryBinds[[32]byte([]byte(key))] = b
	}

	*at = restored
	return nil
}

func StoreAccounts(height int64) error {
	if height < 0 {
		height = common.GetHeight()
	}
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	k := encodeFamilySnapshot(nativeAccounts.rows)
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
	if err != nil {
		logger.GetLogger().Println("cannot load accounts", err)
		return err
	}
	if b == nil {
		return fmt.Errorf("no accounts snapshot at height %d", height)
	}
	rows, err := decodeAccountSnapshot(b)
	if err != nil {
		logger.GetLogger().Println("cannot unmarshal accounts")
		return err
	}
	nativeAccounts.install(rows)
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
