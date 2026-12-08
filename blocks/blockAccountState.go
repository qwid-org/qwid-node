package blocks

import (
	"fmt"
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

func AddBalance(address [common.AddressLength]byte, addedAmount int64) error {
	// AC-C1: hold the write lock across the entire read-check-write so two
	// concurrent AddBalance calls cannot both pass the funds check against the
	// same starting balance and overspend. The final write is done inline rather
	// than via SetBalance (which re-acquires the same non-reentrant lock).
	account.AccountsRWMutex.Lock()
	defer account.AccountsRWMutex.Unlock()

	acc, ok := account.Accounts.AllAccounts[address]
	if !ok {
		acc = account.Account{
			Balance:               0,
			Address:               address,
			TransactionDelay:      0,
			MultiSignNumber:       0,
			MultiSignAddresses:    make([][20]byte, 0),
			TransactionsSender:    make([]common.Hash, 0),
			TransactionsRecipient: make([]common.Hash, 0),
		}
		account.Accounts.AllAccounts[address] = acc
	}
	if acc.Balance+addedAmount < 0 {
		return fmt.Errorf("Not enough funds on account")
	}
	acc.Balance += addedAmount
	account.Accounts.AllAccounts[address] = acc
	return nil
}

func GetSupplyInAccounts() int64 {
	return account.Totals().Balances
}

func GetSupplyInStakedAccounts() (int64, int64) {
	t := account.Totals()
	return t.Staked, t.Rewards
}

// SupplyDeltaAfter is the per-height supply invariant on the live state after
// bl was applied: accounts + staked + rewarded + bl's BlockFee - bl's supply.
// Zero when it holds (cmd/checkSupply; services.SupplyInvariantDelta reads the
// stored snapshot instead).
func SupplyDeltaAfter(bl Block) int64 {
	staked, rewarded := GetSupplyInStakedAccounts()
	return GetSupplyInAccounts() + staked + rewarded + bl.BlockFee - bl.GetBlockSupply()
}
