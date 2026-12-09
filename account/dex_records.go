package account

import "github.com/qwid-org/qwid-node/internal/lockrank"

type dexFamily struct {
	recordStore

	poolWrites, shareWrites uint64
}

func (f *dexFamily) put(typ byte, key, value []byte) {
	if !f.write(typ, string(key), value) {
		return
	}
	if typ == TypeDexPool {

		f.poolWrites++
	} else {

		f.shareWrites++
	}
}

func (f *dexFamily) pool(token [20]byte) Pool {
	if b := f.read(TypeDexPool, string(token[:])); b != nil {
		return decoded(DecodePool(b))
	}
	return Pool{}
}
func (f *dexFamily) share(token, provider [20]byte) int64 {
	if b := f.read(TypeDexShare, string(KeyDexShare(token, provider))); b != nil {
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
	AssertWriterRole()
	dexRWMutex.Lock()
	defer dexRWMutex.Unlock()
	dexState.put(TypeDexPool, token[:], EncodePool(p))
}
func SetShares(token, provider [20]byte, z int64) {
	AssertWriterRole()
	dexRWMutex.Lock()
	defer dexRWMutex.Unlock()
	dexState.put(TypeDexShare, KeyDexShare(token, provider), EncodeShares(z))
}

// SetLiquidity commits both sides of a provider's mint or burn under one lock.
func SetLiquidity(token, provider [20]byte, p Pool, z int64) {
	AssertWriterRole()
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
func ScanProviders(token, after [20]byte, limit int) []ProviderShare {
	if limit <= 0 {
		return nil
	}
	dexRWMutex.RLock()
	defer dexRWMutex.RUnlock()
	var out []ProviderShare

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

var dexState dexFamily
var dexRWMutex = lockrank.NewRWMutex(lockrank.Mirror)

func GetCoinLiquidityInDex() int64 {
	// AC-M1: guard the map iteration with the DEX lock, like other accessors.
	dexRWMutex.RLock()
	defer dexRWMutex.RUnlock()
	sum := int64(0)
	for _, v := range dexState.records(TypeDexPool, nil) {
		sum += decoded(DecodePool(v)).CoinPool
	}
	return sum
}
