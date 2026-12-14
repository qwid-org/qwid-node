package blocks

import (
	"encoding/binary"
	"math/big"
	"math/rand"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

func TestDexLiquidityThroughBlocks(t *testing.T) {
	c := newSwitchChain(t)
	c.sealParentAt(t, common.GetCurrentTimeStampInSecond()-86400)
	r, apply, tx := deployDexTradeToken(t, c.opA, c.x, c.parent, nil, 1)
	token, provider := r.token.ByteValue, c.x.addr.ByteValue
	next := func() int64 { return r.sealed[len(r.sealed)-1].GetHeader().Height + 1 }
	order := func(op int, coins, quantity int64) Block {
		h := next()
		return apply(tx(h, common.GetDelegatedAccountAddress(int16(512+op)), coins, common.GetByteInt64(quantity), 800000, 1000+h, r.token))
	}
	check := func(coins, units, shares, held int64) {
		t.Helper()
		want := account.Pool{CoinPool: coins, TokenPool: units, TotalShares: shares}
		if p, z := account.PoolAndShares(token, &provider); p != want || z != held {
			t.Fatalf("pool %+v, shares %d; want %+v,%d", p, z, want, held)
		}
	}
	order(2, 2000, 2000)
	check(2000, 2000, 2000, 1000)
	order(5, 0, 1000)
	check(1000, 1000, 1000, 0)
	top := order(2, 9000, 5000)
	check(6000, 6000, 6000, 5000)
	if b, err := GetBalance(r.token, c.x.addr, top); err != nil || b != 994000 {
		t.Fatalf("provider balance %d: %v", b, err)
	}
	// A direct ERC transfer increases the contract's balance while the pool keeps its reserves.
	dex := common.GetDexAccountAddress()
	gift := append(dexTradeSelector("transfer(address,int64)"), common.LeftPadBytes(dex.GetBytes(), 32)...)
	gift = append(gift, common.LeftPadBytes(common.GetInt64ToBytesSC(17), 32)...)
	h := next()
	top = apply(tx(h, r.token, 0, gift, 300000, 1000+h, common.Address{}))
	check(6000, 6000, 6000, 5000)
	if raw, err := tokenContractBalance(r.token, dex, top); err != nil || raw != 6017 {
		t.Fatalf("raw reserves %d: %v", raw, err)
	}
	if read, err := GetBalance(r.token, dex, top); err != nil || read != 6000 {
		t.Fatalf("recorded reserves %d: %v", read, err)
	}
	h = next()
	apply(tx(h, dex, 19, nil, 800000, 1000+h, common.Address{}))
	check(6000, 6000, 6000, 5000)
	rng := rand.New(rand.NewSource(320))
	product := func(x, y int64) *big.Int { return new(big.Int).Mul(big.NewInt(x), big.NewInt(y)) }
	for i := 0; i < 300; i++ {
		before, z := account.PoolAndShares(token, &provider)
		op := 2 + rng.Intn(4)
		coins, units := int64(0), int64(2+rng.Intn(15))
		if op == 2 {
			coins = int64(20 + rng.Intn(20))
		}
		pw, sw := account.DexWritesForTest()
		order(op, coins, units)
		after, held := account.PoolAndShares(token, &provider)
		if after == before {
			t.Fatalf("order %d operation %d skipped", i, op)
		}
		if held+1000 != after.TotalShares {
			t.Fatalf("share sum %d pool %+v", held, after)
		}
		if op == 3 || op == 4 {
			ap, as := account.DexWritesForTest()
			if ap != pw+1 || as != sw || z != held || product(after.CoinPool, after.TokenPool).Cmp(product(before.CoinPool, before.TokenPool)) < 0 {
				t.Fatalf("trade %d pool or write invariant", i)
			}
		} else if product(after.CoinPool, before.TotalShares).Cmp(product(before.CoinPool, after.TotalShares)) < 0 || product(after.TokenPool, before.TotalShares).Cmp(product(before.TokenPool, after.TotalShares)) < 0 {
			t.Fatalf("liquidity order %d reduced reserves per share", i)
		}
	}
}

func TestTradeTouchesOnlyPool(t *testing.T) {
	defer account.TakeWriterForTest()()

	c := newSwitchChain(t)
	c.sealParent(t)
	r, apply, tx := deployDexTradeToken(t, c.opA, c.x, c.parent, nil, 1)
	h := r.sealed[len(r.sealed)-1].GetHeader().Height + 1
	order := func(op int16, coins, units int64) {
		apply(tx(h, common.GetDelegatedAccountAddress(512+op), coins, common.GetByteInt64(units), 800000, 1000+h, r.token))
		h++
	}
	order(2, 50000, 50000)
	token := r.token.ByteValue
	for i := 1; i <= 10000; i++ {
		var a [common.AddressLength]byte
		binary.BigEndian.PutUint64(a[12:], uint64(i))
		account.SetShares(token, a, 1)
	}
	account.SetShares(token, c.x.addr.ByteValue, 39000)
	for _, op := range []int16{3, 4} {
		p, s := account.DexWritesForTest()
		order(op, 0, 20)
		pp, ss := account.DexWritesForTest()
		if pp != p+1 || ss != s {
			t.Fatalf("trade %d pool writes %d, share writes %d", op, pp-p, ss-s)
		}
	}
}
