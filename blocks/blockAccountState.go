package blocks

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

func AddBalance(address [common.AddressLength]byte, delta int64) error {
	return account.AddBalance(address, delta)
}

// SupplyDeltaAfter is the per-height supply invariant on the live state after
// bl was applied: accounts + staked + rewarded + bl's BlockFee - bl's supply.
// Zero when it holds (cmd/checkSupply; services.SupplyInvariantDelta reads the
// stored snapshot instead).
func SupplyDeltaAfter(bl Block) int64 {
	totals := account.Totals()
	return totals.Balances + totals.Staked + totals.Rewards + bl.BlockFee - bl.GetBlockSupply()
}
