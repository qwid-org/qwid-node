package account

import (
	"fmt"
	"github.com/qwid-org/qwid-node/common"
)

// accountFamily owns the canonical account-family records and their derived
// indexes. Callers hold accountsRWMutex across every read or update.
type accountFamily struct {
	recordStore
	totals SupplyTotals
	breaks []int64

	bindExpiry dueIndex
	policyDue  dueIndex
	writes     uint64
}

func (f *accountFamily) put(typ byte, key string, value []byte) {
	if f.write(typ, key, value) {
		if typ == TypeSupplyTotals {
			f.totals = SupplyTotals{}
			if value != nil {
				f.totals = decoded(DecodeSupplyTotals(value))
			}
		}
		f.writes++
	}
}
func decoded[T any](v T, err error) T {
	if err != nil {
		panic(common.StorageError{Err: err})
	}
	return v
}
func (f *accountFamily) account(addr [common.AddressLength]byte) (Account, bool) {
	b := f.read(TypeAccount, string(addr[:]))
	if b == nil {
		return Account{Address: addr}, false
	}
	return decoded(DecodeAccount(addr, b)), true
}
func (f *accountFamily) supplyTotals() SupplyTotals { return f.totals }

// The staking write lock is held by the caller. Supply updates use the
// account lock so concurrent balance changes preserve the staking fields.
func addStakingSupply(staked, rewards int64) error {
	if staked == 0 && rewards == 0 {
		return nil
	}
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	s := nativeAccounts.supplyTotals()
	var ok bool
	if s.Staked, ok = common.AddInt64Checked(s.Staked, staked); !ok || s.Staked < 0 {
		return fmt.Errorf("invalid total staked after change %d", staked)
	}
	if s.Rewards, ok = common.AddInt64Checked(s.Rewards, rewards); !ok || s.Rewards < 0 {
		return fmt.Errorf("invalid total rewards after change %d", rewards)
	}
	nativeAccounts.put(TypeSupplyTotals, "", EncodeSupplyTotals(s))
	return nil
}
func (f *accountFamily) store(a Account) error {
	old, _ := f.account(a.Address)
	if err := accountRefusal(a); err != nil {
		return err
	}
	value := EncodeAccount(a)
	if old.Balance != a.Balance {
		s := f.supplyTotals()
		sum, ok := common.AddInt64Checked(s.Balances, a.Balance-old.Balance)
		if !ok {
			return fmt.Errorf("account balances exceed int64")
		}
		s.Balances = sum
		f.put(TypeSupplyTotals, "", EncodeSupplyTotals(s))
	}
	if old.HasPendingPolicy() && (!a.HasPendingPolicy() || old.PolicyPendingHeight != a.PolicyPendingHeight) {
		f.policyDue.remove(KeyPolicyDue(old.PolicyPendingHeight, a.Address))
	}
	if a.HasPendingPolicy() && (!old.HasPendingPolicy() || old.PolicyPendingHeight != a.PolicyPendingHeight) {
		f.policyDue.add(KeyPolicyDue(a.PolicyPendingHeight, a.Address))
	}
	f.put(TypeAccount, string(a.Address[:]), value)
	return nil
}
func (f *accountFamily) counters(addr [common.AddressLength]byte) Counters {
	b := f.read(TypeHistoryCounters, string(addr[:]))
	if b == nil {
		return Counters{}
	}
	return decoded(DecodeCounters(b))
}
func (f *accountFamily) setCounters(addr [common.AddressLength]byte, c Counters) {
	f.put(TypeHistoryCounters, string(addr[:]), EncodeCounters(c))
}
func (f *accountFamily) bind(key [32]byte) (RecoveryBind, bool) {
	b := f.read(TypeRecoveryBind, string(key[:]))
	if b == nil {
		return RecoveryBind{}, false
	}
	return decoded(DecodeRecoveryBind(b)), true
}

var assertBalances bool

// checkedTotal returns the committed balances and, in assertion builds,
// compares them to a recount of the account records under the same read lock.
func (f *accountFamily) checkedTotal() int64 {
	total := f.supplyTotals().Balances
	if assertBalances {
		nativeRecordScans.Add(1)
		var sum int64
		for key, b := range f.records(TypeAccount, nil) {
			a := decoded(DecodeAccount([common.AddressLength]byte([]byte(key)), b))
			var ok bool
			sum, ok = common.AddInt64Checked(sum, a.Balance)
			if !ok {
				panic("account balance recount overflow")
			}
		}
		if sum != total {
			panic(fmt.Sprintf("account balances total %d, recount %d", total, sum))
		}
	}
	return total
}
