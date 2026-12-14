package account_test

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/stretchr/testify/require"
)

// Discard between the pool read and its provider's shares.
type discardOnRead struct {
	account.KV
	afterPool func()
}

func (k *discardOnRead) Get(typ byte, key []byte) ([]byte, bool, error) {
	v, ok, err := k.KV.Get(typ, key)
	if typ == account.TypeDexPool && k.afterPool != nil {
		discard := k.afterPool
		k.afterPool = nil
		discard()
	}
	return v, ok, err
}

func TestMultiRecordReadersRetryAcrossDiscard(t *testing.T) {
	defer account.TakeWriterForTest()()
	s, err := stateDB.OpenStore(stateDB.NewMemBackend())
	require.NoError(t, err)
	kv := &discardOnRead{KV: s.Native()}
	defer account.BindStoreForTest(kv)()
	token, provider := [common.AddressLength]byte{1}, [common.AddressLength]byte{2}
	durable := account.Pool{CoinPool: 5000, TokenPool: 5000, TotalShares: 5000}
	account.SetLiquidity(token, provider, durable, 4000)
	require.NoError(t, s.Persist(0, nil, nil))
	account.SetLiquidity(token, provider, account.Pool{CoinPool: 6000, TokenPool: 6000, TotalShares: 6000}, 5000)
	kv.afterPool = func() { require.NoError(t, s.Discard()) }
	pool, shares := account.PoolAndShares(token, &provider)
	require.Equal(t, durable, pool)
	require.EqualValues(t, 4000, shares)
}
