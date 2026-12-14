package account

import (
	"fmt"

	"github.com/qwid-org/qwid-node/common"
)

type DexView struct {
	CoinPool, TokenPool, TotalShares                       int64
	ProviderShares, ProviderCoin, ProviderToken, SpotPrice int64
}

func EncodeDexView(v DexView) []byte {
	w := recWriter{b: make([]byte, 0, 56)}
	w.i64(v.CoinPool)
	w.i64(v.TokenPool)
	w.i64(v.TotalShares)
	w.i64(v.ProviderShares)
	w.i64(v.ProviderCoin)
	w.i64(v.ProviderToken)
	w.i64(v.SpotPrice)
	return w.b
}
func DecodeDexView(b []byte) (DexView, error) {
	if len(b) != 56 {
		return DexView{}, fmt.Errorf("invalid DEX view length %d", len(b))
	}
	r := recReader{b: b}
	v := DexView{r.i64(), r.i64(), r.i64(), r.i64(), r.i64(), r.i64(), r.i64()}
	if v.CoinPool < 0 || v.TokenPool < 0 || v.TotalShares < 0 || v.ProviderShares < 0 || v.ProviderShares > v.TotalShares || v.ProviderCoin < 0 || v.ProviderCoin > v.CoinPool || v.ProviderToken < 0 || v.ProviderToken > v.TokenPool || v.SpotPrice < 0 {
		return DexView{}, fmt.Errorf("invalid DEX view amounts")
	}
	return v, nil
}

func PoolAndShares(token [common.AddressLength]byte, provider *[common.AddressLength]byte) (Pool, int64) {
	dexRWMutex.RLock()
	defer dexRWMutex.RUnlock()
	if provider == nil {
		return dexState.pool(token), 0
	}
	type holding struct {
		pool   Pool
		shares int64
	}
	result := generationRead(dexState.kv, func() holding { return holding{dexState.pool(token), dexState.share(token, *provider)} })
	return result.pool, result.shares
}
