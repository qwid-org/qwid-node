package account

import (
	"fmt"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// CheckSnapshotsLoadable reads and decodes the accounts and staking snapshots
// of height and the DEX snapshot LoadDexAccounts would load for it (at height,
// or the closest at or below within common.MaxStartupRewind) into throwaway
// values; it changes no live state. A rewind runs it before the native loads
// (stage 2D): a snapshot that cannot be loaded refuses the rewind before
// anything is touched, so a load failing after it is a local fault.
func CheckSnapshotsLoadable(height int64) error {
	if _, err := readAccountsSnapshot(height); err != nil {
		return err
	}
	if _, err := readStakingShards(height); err != nil {
		return err
	}
	b, err := dexSnapshotAtOrBelow(height)
	if err != nil {
		return err
	}
	var dex DexAccountsType
	if err := (&dex).Unmarshal(b); err != nil {
		return fmt.Errorf("DEX snapshot for height %d does not decode: %w", height, err)
	}
	return nil
}

// SnapshotSupply sums the balances, staked coins and staking rewards of the
// accounts and staking snapshots of height without touching the live state.
func SnapshotSupply(height int64) (balances, staked, rewarded int64, err error) {
	accs, err := readAccountsSnapshot(height)
	if err != nil {
		return 0, 0, 0, err
	}
	for _, a := range accs.AllAccounts {
		balances += a.Balance
	}
	st, err := readStakingShards(height)
	if err != nil {
		return 0, 0, 0, err
	}
	for _, del := range st {
		for _, sa := range del.AllStakingAccounts {
			staked += sa.StakedBalance
			rewarded += sa.StakingRewards
		}
	}
	return balances, staked, rewarded, nil
}

// readAccountsSnapshot decodes the accounts snapshot of height into a new
// value.
func readAccountsSnapshot(height int64) (*AccountsType, error) {
	if database.MainDB == nil {
		return nil, fmt.Errorf("no database")
	}
	b, found, err := database.MainDB.GetOptional(append(common.AccountsDBPrefix[:], common.GetByteInt64(height)...))
	if err != nil {
		return nil, fmt.Errorf("reading the accounts snapshot of %d: %w", height, err)
	}
	if !found {
		return nil, fmt.Errorf("no accounts snapshot at height %d", height)
	}
	var accs AccountsType
	if err := (&accs).Unmarshal(b); err != nil {
		return nil, fmt.Errorf("accounts snapshot of %d does not decode: %w", height, err)
	}
	return &accs, nil
}

// dexSnapshotAtOrBelow returns the bytes of the DEX snapshot LoadDexAccounts
// reads for height.
func dexSnapshotAtOrBelow(height int64) ([]byte, error) {
	floor := max(height-common.MaxStartupRewind, 0)
	for h := height; h >= floor; h-- {
		b, found, err := database.MainDB.GetOptional(append(common.DexAccountsDBPrefix[:], common.GetByteInt64(h)...))
		if err != nil {
			return nil, fmt.Errorf("reading the DEX snapshot of %d: %w", h, err)
		}
		if found {
			return b, nil
		}
	}
	return nil, fmt.Errorf("no DEX snapshot at or below height %d", height)
}
