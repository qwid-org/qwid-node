package account

import "fmt"

type dexFamily struct {
	recordStore
	rows                    familyRecords
	pools, shares           orderedIndex
	poolWrites, shareWrites uint64
}

func (f *dexFamily) put(typ byte, key, value []byte) {
	if !f.write(&f.rows, typ, string(key), value) {
		return
	}
	if typ == TypeDexPool {
		if f.kv == nil {
			f.pools.set(key, value != nil)
		}
		f.poolWrites++
	} else {
		if f.kv == nil {
			f.shares.set(key, value != nil)
		}
		f.shareWrites++
	}
}

func decodeDexFamily(b []byte) (dexFamily, error) {
	var f dexFamily
	rows, err := decodeFamilySnapshot(b, func(typ byte, k, v []byte) error {
		switch {
		case typ == TypeDexPool && len(k) == 20:
			if _, err := DecodePool(v); err != nil {
				return err
			}
			f.pools.set(k, true)
		case typ == TypeDexShare && len(k) == 40:
			if _, err := DecodeShares(v); err != nil {
				return err
			}
			f.shares.set(k, true)
		default:
			return fmt.Errorf("invalid DEX record %02x, key length %d", typ, len(k))
		}
		return nil
	})
	f.rows = rows
	return f, err
}

func (f *dexFamily) pool(token [20]byte) Pool {
	if b := f.read(f.rows, TypeDexPool, string(token[:])); b != nil {
		return decoded(DecodePool(b))
	}
	return Pool{}
}
func (f *dexFamily) share(token, provider [20]byte) int64 {
	if b := f.read(f.rows, TypeDexShare, string(KeyDexShare(token, provider))); b != nil {
		return decoded(DecodeShares(b))
	}
	return 0
}

func GetPool(token [20]byte) Pool {
	dexRWMutex.RLock()
	defer dexRWMutex.RUnlock()
	return dexState.pool(token)
}
func GetShares(token, provider [20]byte) int64 {
	dexRWMutex.RLock()
	defer dexRWMutex.RUnlock()
	return dexState.share(token, provider)
}
func SetPool(token [20]byte, p Pool) {
	dexRWMutex.Lock()
	defer dexRWMutex.Unlock()
	dexState.put(TypeDexPool, token[:], EncodePool(p))
}
func SetShares(token, provider [20]byte, z int64) {
	dexRWMutex.Lock()
	defer dexRWMutex.Unlock()
	dexState.put(TypeDexShare, KeyDexShare(token, provider), EncodeShares(z))
}

// SetLiquidity commits both sides of a provider's mint or burn under one lock.
func SetLiquidity(token, provider [20]byte, p Pool, z int64) {
	b, s := EncodePool(p), EncodeShares(z)
	dexRWMutex.Lock()
	defer dexRWMutex.Unlock()
	dexState.put(TypeDexPool, token[:], b)
	dexState.put(TypeDexShare, KeyDexShare(token, provider), s)
}

type PoolOfToken struct {
	Token [20]byte
	Pool  Pool
}
type ProviderShare struct {
	Provider [20]byte
	Shares   int64
}

func ScanPools(after [20]byte, limit int) []PoolOfToken {
	if limit <= 0 {
		return nil
	}
	dexRWMutex.RLock()
	defer dexRWMutex.RUnlock()
	var out []PoolOfToken
	if dexState.kv != nil {
		var cursor []byte
		if after != ([20]byte{}) {
			cursor = after[:]
		}
		keys, values := dexState.page(TypeDexPool, nil, cursor, limit)
		for i, key := range keys {
			out = append(out, PoolOfToken{[20]byte(key), decoded(DecodePool(values[i]))})
		}
		return out
	}
	dexState.pools.from(string(after[:]), func(k string) bool {
		a := [20]byte([]byte(k))
		if after != ([20]byte{}) && a == after {
			return true
		}
		out = append(out, PoolOfToken{a, dexState.pool(a)})
		return len(out) < limit
	})
	return out
}
func ScanProviders(token, after [20]byte, limit int) []ProviderShare {
	if limit <= 0 {
		return nil
	}
	dexRWMutex.RLock()
	defer dexRWMutex.RUnlock()
	var out []ProviderShare
	if dexState.kv != nil {
		var cursor []byte
		if after != ([20]byte{}) {
			cursor = KeyDexShare(token, after)
		}
		keys, values := dexState.page(TypeDexShare, token[:], cursor, limit)
		for i, key := range keys {
			out = append(out, ProviderShare{[20]byte(key[20:]), decoded(DecodeShares(values[i]))})
		}
		return out
	}
	dexState.shares.from(string(KeyDexShare(token, after)), func(k string) bool {
		if k[:20] != string(token[:]) {
			return false
		}
		a := [20]byte([]byte(k[20:]))
		if after != ([20]byte{}) && a == after {
			return true
		}
		out = append(out, ProviderShare{a, dexState.share(token, a)})
		return len(out) < limit
	})
	return out
}
func WalkDexRoot(count func(int), visit func(byte, string, []byte)) {
	dexRWMutex.RLock()
	defer dexRWMutex.RUnlock()
	count(len(dexState.rows[TypeDexPool]) + len(dexState.rows[TypeDexShare]))
	dexState.rows.ordered(visit)
}
