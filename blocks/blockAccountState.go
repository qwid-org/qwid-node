package blocks

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

func AddBalance(address [common.AddressLength]byte, delta int64) error {
	return account.AddBalance(address, delta)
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
