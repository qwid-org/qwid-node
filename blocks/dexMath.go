package blocks

import (
	"fmt"
	"math"
	"math/big"
	"math/bits"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// DEX arithmetic, in whole base units (audit 2026-11-12).
//
// Orders used to be priced in float64 - pools and amounts converted to whole
// units, a price rounded to coin+token decimals, amounts converted back - and
// the price stored as price * 10^(coinDecimals + tokenDecimals) in an int64.
// That representation overflowed at ~922 QWD per token for an 8-decimal token
// and held no realistic price at all for an 18-decimal one, amounts above 2^53
// base units lost precision, and every step depended on float rounding staying
// identical on every architecture. Nothing here touches a float: products are
// taken in big.Int and every result is checked to fit in int64.

// MaxTokenDecimals is the most decimals a token may declare to be registered
// for the DEX: 10^18 base units per token is the largest power of ten an
// int64 amount can hold.
const MaxTokenDecimals = 18

// dexMulDiv returns a*b/c, rounded towards zero, or up in magnitude with
// roundUp. ok is false when c is zero or the result does not fit in int64.
func dexMulDiv(a, b, c int64, roundUp bool) (int64, bool) {
	if c == 0 {
		return 0, false
	}
	num := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	q, r := new(big.Int).QuoRem(num, big.NewInt(c), new(big.Int))
	if roundUp && r.Sign() != 0 {
		if (num.Sign() < 0) != (c < 0) {
			q.Sub(q, big.NewInt(1))
		} else {
			q.Add(q, big.NewInt(1))
		}
	}
	if !q.IsInt64() {
		return 0, false
	}
	return q.Int64(), true
}

// dexTokenPrice is the price the DEX account stores: coin base units per ONE
// WHOLE token, i.e. price * 10^common.Decimals, for coin base units exchanged
// against token base units of a token with tokenDecimals. It does not depend
// on the token's decimals beyond that, so it ranges up to ~9.2e10 QWD per
// token for every token. A price that does not fit is stored as MaxInt64, an
// undefined one (no tokens) as 0. The value is informational: trades are
// computed from the pools, never from it.
func dexTokenPrice(coin, token int64, tokenDecimals uint8) int64 {
	if coin <= 0 || token <= 0 {
		return 0
	}
	num := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(tokenDecimals)), nil)
	num.Mul(num, big.NewInt(coin))
	num.Quo(num, big.NewInt(token))
	if !num.IsInt64() {
		return int64(^uint64(0) >> 1)
	}
	return num.Int64()
}

// dexShareDelta is balance*amount/pool, towards zero: what a liquidity
// provider's balance moves by when amount enters (or leaves) a pool side
// holding pool. An empty pool side moves nothing.
func dexShareDelta(balance, amount, pool int64) (int64, bool) {
	if pool <= 0 {
		return 0, true
	}
	return dexMulDiv(balance, amount, pool, false)
}

// tokenDecimalsFromWord reads a token's decimals() return word. ok is false
// when it is not a number in 0..MaxTokenDecimals.
func tokenDecimalsFromWord(word []byte) (uint8, bool) {
	v, ok := common.Int64FromSCWord(word)
	if !ok || v < 0 || v > MaxTokenDecimals {
		return 0, false
	}
	return uint8(v), true
}

// dexOrderAmounts prices one DEX order against a pool. coins is the
// transaction's Amount and tokens the token amount of its data, both in base
// units. amountCoin and amountToken are what the SENDER receives (negative:
// pays). Operations: 2 add liquidity, 3 buy, 4 sell, 5 withdraw tokens,
// 6 withdraw coins.
//
// Trades are exact constant product (x*y=k), rounded in the pool's favour:
//
//	buy  d tokens: pays     ceil (coinPool*d / (tokenPool-d))
//	sell d tokens: receives floor(coinPool*d / (tokenPool+d))
//
// so coinPool*tokenPool never decreases. A trade the pool cannot price - an
// empty side, a buy of the whole token pool, a result beyond int64 - is an
// error, and the caller skips the order.
func dexOrderAmounts(operation int, coins, tokens, coinPool, tokenPool int64, tokenDecimals uint8) (amountCoin, amountToken, price int64, err error) {
	switch operation {
	case 2:
		if tokens == 0 {
			return 0, 0, 0, fmt.Errorf("dex add liquidity: no tokens")
		}
		return -coins, -tokens, dexTokenPrice(coins, tokens, tokenDecimals), nil
	case 5:
		if coinPool <= 0 || tokenPool <= 0 {
			return 0, 0, 0, nil
		}
		c, ok := dexMulDiv(coinPool, tokens, tokenPool, false)
		if !ok {
			return 0, 0, 0, fmt.Errorf("dex withdraw token: amount does not fit in int64")
		}
		return c, tokens, dexTokenPrice(coinPool, tokenPool, tokenDecimals), nil
	case 6:
		if coinPool <= 0 || tokenPool <= 0 {
			return 0, 0, 0, nil
		}
		t, ok := dexMulDiv(tokenPool, coins, coinPool, false)
		if !ok {
			return 0, 0, 0, fmt.Errorf("dex withdraw coin: amount does not fit in int64")
		}
		return coins, t, dexTokenPrice(coinPool, tokenPool, tokenDecimals), nil
	case 3, 4:
		// A negative amount turns the order round, as it always did: a buy
		// of -d is a sell of d.
		if operation == 4 {
			if tokens == -tokens && tokens != 0 {
				return 0, 0, 0, fmt.Errorf("dex trade: amount does not fit in int64")
			}
			tokens = -tokens
		}
		if coinPool <= 0 || tokenPool <= 0 {
			return 0, 0, 0, fmt.Errorf("dex trade: the pool is empty")
		}
		if tokens > 0 { // tokens leave the pool
			if tokens >= tokenPool {
				return 0, 0, 0, fmt.Errorf("dex trade: cannot buy %d of the pool's %d tokens", tokens, tokenPool)
			}
			cost, ok := dexMulDiv(coinPool, tokens, tokenPool-tokens, true)
			if !ok {
				return 0, 0, 0, fmt.Errorf("dex trade: amount does not fit in int64")
			}
			return -cost, tokens, dexTokenPrice(cost, tokens, tokenDecimals), nil
		}
		if tokens == 0 {
			return 0, 0, 0, fmt.Errorf("dex trade: no tokens")
		}
		sold := new(big.Int).Neg(big.NewInt(tokens)) // tokens enter the pool
		den := new(big.Int).Add(big.NewInt(tokenPool), sold)
		payout := new(big.Int).Mul(big.NewInt(coinPool), sold)
		payout.Quo(payout, den)
		if !payout.IsInt64() || !sold.IsInt64() {
			return 0, 0, 0, fmt.Errorf("dex trade: amount does not fit in int64")
		}
		return payout.Int64(), tokens, dexTokenPrice(payout.Int64(), sold.Int64(), tokenDecimals), nil
	}
	return 0, 0, 0, fmt.Errorf("wrong operation on dex")
}

// dexCoversReserved reports whether a sender holding balance can take a DEX
// order moving amountCoin (negative: pays) and still cover reserved - what its
// other transactions of the same block will debit when the block's transfers
// are applied (audit 2026-11-12 F-TX-04). An order that pays the sender is
// always covered.
func dexCoversReserved(balance, amountCoin, reserved int64) bool {
	if amountCoin >= 0 {
		return true
	}
	return balance+amountCoin >= reserved
}

// DEX pool shares (stage 3F, design 8.2, D3): liquidity in integers on 128
// bits, no float and no big.Int. A provider's claim is a number of shares of
// the pool's RECORDED reserves; every rounding is in the pool's favour, so
// C/Z and K/Z never fall through a liquidity operation.

// isqrt128 is floor(sqrt(hi*2^64 + lo)), bit by bit (the root of a 128-bit
// number fits in 64 bits).
func isqrt128(hi, lo uint64) uint64 {
	var r uint64
	for b := 63; b >= 0; b-- {
		c := r | 1<<uint(b)
		sh, sl := bits.Mul64(c, c)
		if sh < hi || (sh == hi && sl <= lo) {
			r = c
		}
	}
	return r
}

// mulDivFloor128 is floor(a*b/c) for a, b, c > 0 on 128 bits; ok is false
// when the quotient does not fit in int64.
func mulDivFloor128(a, b, c int64) (q int64, rem uint64, ok bool) {
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	qhi, r := bits.Div64(0, hi, uint64(c))
	qlo, r := bits.Div64(r, lo, uint64(c))
	if qhi != 0 || qlo > math.MaxInt64 {
		return 0, 0, false
	}
	return int64(qlo), r, true
}

// mulDivCeil128 is ceil(a*b/c) for a, b, c > 0; ok is false beyond int64.
func mulDivCeil128(a, b, c int64) (int64, bool) {
	q, r, ok := mulDivFloor128(a, b, c)
	if !ok {
		return 0, false
	}
	if r != 0 {
		if q == math.MaxInt64 {
			return 0, false
		}
		q++
	}
	return q, true
}

// mintShares prices operation 2 (add liquidity) of c coins and k tokens
// offered into pool p. Into an empty pool (no shares and no reserves) the
// pool gets Z = isqrt(c*k) shares, of which the provider gets z = Z -
// common.DexMinimumLiquidity (refused unless Z > DexMinimumLiquidity) and
// takes c and k; the pool's shares grow by zPool = z + DexMinimumLiquidity
// (the locked units), so the pool after is {c, k, zPool}. Into a
// pool with shares z = min(c*Z/C, k*Z/K) (refused unless z >= 1) and only
// c' = ceil(z*C/Z) <= c coins and k' = ceil(z*K/Z) <= k tokens are taken;
// the pool after is {C + c', K + k', Z + zPool}, zPool = z. The caller
// credits z to the provider and adds zPool to the pool's shares (ruling R21
// c: both are returned, nobody re-derives the locked units). ok is false - a skip of the
// order, never a block error and never a panic - for a side <= 0 (refused in
// Verify from Task 20, ruling R9), a pool with shares but an empty side or
// with reserves but no shares (no reachable state), and any result outside
// int64.
func mintShares(c, k int64, p account.Pool) (z, zPool, cTaken, kTaken int64, ok bool) {
	if c <= 0 || k <= 0 || p.CoinPool < 0 || p.TokenPool < 0 || p.TotalShares < 0 {
		return 0, 0, 0, 0, false
	}
	if p.TotalShares == 0 {
		if p.CoinPool != 0 || p.TokenPool != 0 {
			return 0, 0, 0, 0, false
		}
		z0 := isqrt128(bits.Mul64(uint64(c), uint64(k))) // < 2^63: c, k < 2^63
		if z0 <= uint64(common.DexMinimumLiquidity) {
			return 0, 0, 0, 0, false
		}
		return int64(z0) - common.DexMinimumLiquidity, int64(z0), c, k, true
	}
	C, K, Z := p.CoinPool, p.TokenPool, p.TotalShares
	if C <= 0 || K <= 0 {
		return 0, 0, 0, 0, false
	}
	z1, _, ok1 := mulDivFloor128(c, Z, C)
	z2, _, ok2 := mulDivFloor128(k, Z, K)
	switch {
	case !ok1 && !ok2:
		return 0, 0, 0, 0, false
	case !ok1:
		z = z2
	case !ok2:
		z = z1
	default:
		z = min(z1, z2)
	}
	if z < 1 {
		return 0, 0, 0, 0, false
	}
	cTaken, okc := mulDivCeil128(z, C, Z)
	kTaken, okk := mulDivCeil128(z, K, Z)
	if !okc || !okk {
		return 0, 0, 0, 0, false
	}
	if _, ok := common.AddInt64Checked(C, cTaken); !ok {
		return 0, 0, 0, 0, false
	}
	if _, ok := common.AddInt64Checked(K, kTaken); !ok {
		return 0, 0, 0, 0, false
	}
	if _, ok := common.AddInt64Checked(Z, z); !ok {
		return 0, 0, 0, 0, false
	}
	return z, z, cTaken, kTaken, true
}

// burnShares prices operation 5 (remove liquidity) of z shares from pool p:
// c' = floor(z*C/Z) coins and k' = floor(z*K/Z) tokens; the pool after is
// {C - c', K - k', Z - z}. ok is false for z <= 0, for more than the shares
// providers can hold (Z - common.DexMinimumLiquidity: the locked units are
// nobody's, so C and K stay >= 1) and for a pool with an empty side (no
// reachable state). The caller also refuses z above the provider's shares.
func burnShares(z int64, p account.Pool) (c, k int64, ok bool) {
	C, K, Z := p.CoinPool, p.TokenPool, p.TotalShares
	if z <= 0 || C <= 0 || K <= 0 || Z <= common.DexMinimumLiquidity || z > Z-common.DexMinimumLiquidity {
		return 0, 0, false
	}
	c, _, okc := mulDivFloor128(z, C, Z) // z < Z: c < C
	k, _, okk := mulDivFloor128(z, K, Z)
	if !okc || !okk {
		return 0, 0, false
	}
	return c, k, true
}

// dexSpotPrice is the informational price of a pool, coin base units per one
// whole token: today's dexTokenPrice on the RECORDED reserves (stage 3F does
// not store it; replies compute it).
func dexSpotPrice(p account.Pool, tokenDecimals uint8) int64 {
	return dexTokenPrice(p.CoinPool, p.TokenPool, tokenDecimals)
}
