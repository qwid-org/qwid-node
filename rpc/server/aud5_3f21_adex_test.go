package serverrpc

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

func TestADEXFixedSize(t *testing.T) {
	defer account.TakeWriterForTest()()

	ltknState(t)
	account.ResetStateForTest()
	t.Cleanup(account.ResetStateForTest)
	token := ltknToken(1).ByteValue
	const n = 10000
	// A large pool forces the provider calculation past a signed 64-bit product.
	const coins int64 = 8_000_000_000_000_000_000
	const units int64 = 6_000_000_000_000_000_000
	const issued int64 = 100_000_000
	const total = issued*n + 1000
	account.SetPool(token, account.Pool{CoinPool: coins, TokenPool: units, TotalShares: total})
	var provider [common.AddressLength]byte
	for i := 1; i <= n; i++ {
		binary.BigEndian.PutUint64(provider[12:], uint64(i))
		account.SetShares(token, provider, issued)
	}
	var reply []byte
	handleADEX(token[:], &reply)
	plain, err := account.DecodeDexView(reply)
	if err != nil || plain != (account.DexView{CoinPool: coins, TokenPool: units, TotalShares: total, SpotPrice: 133}) {
		t.Fatalf("anonymous reply %+v: %v", plain, err)
	}
	handleADEX(append(token[:], provider[:]...), &reply)
	with, err := account.DecodeDexView(reply)
	want := plain
	want.ProviderShares = issued
	want.ProviderCoin = 799999999200000
	want.ProviderToken = 599999999400000
	if err != nil || with != want {
		t.Fatalf("provider reply %+v, want %+v: %v", with, want, err)
	}
	unknown := ltknToken(99)
	handleADEX(unknown.GetBytes(), &reply)
	if !bytes.Equal(reply, make([]byte, 56)) {
		t.Fatalf("unknown token reply %x", reply)
	}
	for _, n := range []int{0, 19, 21, 39, 41} {
		handleADEX(make([]byte, n), &reply)
		if _, err := account.DecodeDexView(reply); err == nil {
			t.Fatalf("accepted request length %d", n)
		}
	}
}
