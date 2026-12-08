package account

import (
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"sync"
)

var dexState dexFamily
var dexRWMutex sync.RWMutex

func StoreDexAccounts(height int64) error {
	// Normalize like StoreAccounts (QWID-2026-12). The shutdown path passes -1,
	// and the previous code wrote the snapshot under the literal signed
	// encoding of -1 — a key no load path can ever select, so every restart
	// silently fell back to the genesis DEX state and validators diverged on
	// pool reserves from then on.
	if height < 0 {
		height = common.GetHeight()
	}
	dexRWMutex.Lock()
	defer dexRWMutex.Unlock()

	k := encodeFamilySnapshot(dexState.rows)
	hb := common.GetByteInt64(height)
	prefix := append(common.DexAccountsDBPrefix[:], hb...)
	err := database.MainDB.Put(prefix, k[:])
	if err != nil {
		// Returned, not swallowed: the callers treat a failed accounts store as
		// fatal for the batch, and DEX state is exactly as consensus-relevant.
		logger.GetLogger().Println("cannot store dex accounts", err)
		return err
	}
	raiseLastStoredHeightMeta(common.DexAccountsDBPrefix, height)
	return nil
}

func LoadDexAccounts(height int64) error {
	var err error
	dexRWMutex.Lock()
	defer dexRWMutex.Unlock()
	if height < 0 {
		height, err = LastHeightStoredInDexAccounts()
		if err != nil {
			logger.GetLogger().Println(err)
		}
	}

	hb := common.GetByteInt64(height)
	prefix := append(common.DexAccountsDBPrefix[:], hb...)
	b, err := database.MainDB.Get(prefix)
	if err != nil {
		// Snapshots are written on the accounts cadence, so heights have gaps.
		// A rewind target between two snapshots falls back to the highest
		// stored height NOT ABOVE the request — never to a newer one, which
		// would resurrect post-rewind DEX state the chain no longer contains.
		// The meta key only records the newest snapshot overall, so this walks
		// downward; the walk is bounded the same way the rewind itself is
		// (MaxStartupRewind), which covers every height the rewind can target.
		found := int64(-1)
		floor := height - common.MaxStartupRewind
		if floor < 0 {
			floor = 0
		}
		for h := height - 1; h >= floor; h-- {
			key := append(common.DexAccountsDBPrefix[:], common.GetByteInt64(h)...)
			if ok, kerr := database.MainDB.IsKey(key); kerr == nil && ok {
				found = h
				break
			}
		}
		if found < 0 {
			logger.GetLogger().Println("cannot load dex accounts at", height, ":", err)
			return err
		}
		logger.GetLogger().Println("no dex snapshot at", height, "- loading the one at", found)
		hb = common.GetByteInt64(found)
		prefix = append(common.DexAccountsDBPrefix[:], hb...)
		if b, err = database.MainDB.Get(prefix); err != nil {
			logger.GetLogger().Println("cannot load dex accounts at fallback", found, ":", err)
			return err
		}
	}
	state, err := decodeDexFamily(b)
	if err != nil {
		logger.GetLogger().Println("cannot unmarshal dex accounts", err)
		return err
	}

	dexState = state
	return nil
}

func GetCoinLiquidityInDex() int64 {
	// AC-M1: guard the map iteration with the DEX lock, like other accessors.
	dexRWMutex.RLock()
	defer dexRWMutex.RUnlock()
	sum := int64(0)
	for _, v := range dexState.records(dexState.rows, TypeDexPool, nil) {
		sum += decoded(DecodePool(v)).CoinPool
	}
	return sum
}

func RemoveDexAccountsFromDB(height int64) error {
	hb := common.GetByteInt64(height)
	prefix := append(common.DexAccountsDBPrefix[:], hb...)
	err := database.MainDB.Delete(prefix)
	if err != nil {
		logger.GetLogger().Println("cannot remove account", err)
		return err
	}
	return nil
}

func LastHeightStoredInDexAccounts() (int64, error) {
	// Same rule as accounts: gaps between snapshots make the meta key the
	// authority; the contiguity-assuming search is only the legacy fallback.
	if h, ok := lastStoredHeightMeta(common.DexAccountsDBPrefix); ok {
		return h, nil
	}
	return database.LastContiguousHeight(database.MainDB, func(h int64) []byte {
		return append(common.DexAccountsDBPrefix[:], common.GetByteInt64(h)...)
	})
}
