package blocks

// Stage 3F Task 4 (design 8.2): DEX pool shares in integers - isqrt of a
// 128-bit product, the first mint with DexMinimumLiquidity locked, deposits
// taken in the pool's ratio, burns by shares - checked against math/big and
// against the frozen section 6 of account/testdata/native_vectors.json.

import (
	"encoding/json"
	"math"
	"math/big"
	"math/bits"
	"math/rand"
	"os"
	"strconv"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

func TestIsqrt128(t *testing.T) {
	check := func(hi, lo uint64) {
		t.Helper()
		n := new(big.Int).Lsh(new(big.Int).SetUint64(hi), 64)
		n.Or(n, new(big.Int).SetUint64(lo))
		want := new(big.Int).Sqrt(n)
		if got := isqrt128(hi, lo); new(big.Int).SetUint64(got).Cmp(want) != 0 {
			t.Fatalf("isqrt128(%d, %d) = %d, want %v", hi, lo, got, want)
		}
	}
	check(0, 0)
	check(0, 1)
	check(0, 3)
	check(0, 4)
	check(0, 1002001) // 1001^2
	check(0, 1002000) // one below
	hi, lo := bits.Mul64(1<<40+7, 1<<40+7)
	check(hi, lo) // a square above 2^64
	if lo == 0 {
		check(hi-1, math.MaxUint64)
	} else {
		check(hi, lo-1)
	}
	hi, lo = bits.Mul64(math.MaxInt64, math.MaxInt64)
	check(hi, lo)
	check(math.MaxUint64, math.MaxUint64) // the maximum
	r := rand.New(rand.NewSource(3))
	for i := 0; i < 100000; i++ {
		check(r.Uint64()>>uint(r.Intn(64)), r.Uint64())
	}
}

func TestFirstDepositLocksMinimum(t *testing.T) {
	if common.DexMinimumLiquidity != 1000 {
		t.Fatalf("DexMinimumLiquidity %d", common.DexMinimumLiquidity)
	}
	z, zPool, c, k, ok := mintShares(1001, 1001, account.Pool{})
	if !ok || z != 1 || zPool != 1+common.DexMinimumLiquidity || c != 1001 || k != 1001 {
		t.Fatalf("first deposit 1001/1001: z %d c %d k %d ok %v", z, c, k, ok)
	}
	for _, ck := range [][2]int64{{1000, 1000}, {1000, 1001}, {1, 1000000}, {1001, 1000}} {
		if z, _, _, _, ok := mintShares(ck[0], ck[1], account.Pool{}); ok {
			t.Fatalf("first deposit %v with isqrt <= 1000 minted %d", ck, z)
		}
	}
	z, zPool, c, k, ok = mintShares(1000000, 4000000, account.Pool{})
	if !ok || z != 2000000-1000 || zPool != 2000000 || c != 1000000 || k != 4000000 {
		t.Fatalf("perfect square: %d %d %d %v", z, c, k, ok)
	}
	z, _, _, _, ok = mintShares(3, 1333333333333, account.Pool{})
	if !ok || z != 1999999-1000 {
		t.Fatalf("one below a square: %d %v", z, ok)
	}
	z, _, _, _, ok = mintShares(math.MaxInt64, math.MaxInt64, account.Pool{})
	if !ok || z != math.MaxInt64-1000 {
		t.Fatalf("the largest first deposit: %d %v", z, ok)
	}
	// R9: a zero or negative side is refused, never a panic
	for _, ck := range [][2]int64{{0, 5000}, {5000, 0}, {-1, 5000}, {5000, -1}, {math.MinInt64, math.MinInt64}} {
		if _, _, _, _, ok := mintShares(ck[0], ck[1], account.Pool{}); ok {
			t.Fatalf("first deposit %v accepted", ck)
		}
		if _, _, _, _, ok := mintShares(ck[0], ck[1], account.Pool{CoinPool: 10, TokenPool: 10, TotalShares: 1010}); ok {
			t.Fatalf("deposit %v accepted", ck)
		}
	}
}

func TestMintOffRatioTakesOnlyInRatioPart(t *testing.T) {
	p := account.Pool{CoinPool: 1000000, TokenPool: 2000000, TotalShares: 1414213}
	c, k := int64(1000), int64(5000)
	z, zPool, cTaken, kTaken, ok := mintShares(c, k, p)
	bz1 := new(big.Int).Quo(new(big.Int).Mul(big.NewInt(c), big.NewInt(p.TotalShares)), big.NewInt(p.CoinPool))
	bz2 := new(big.Int).Quo(new(big.Int).Mul(big.NewInt(k), big.NewInt(p.TotalShares)), big.NewInt(p.TokenPool))
	wantZ := bz1
	if bz2.Cmp(bz1) < 0 {
		wantZ = bz2
	}
	ceilDiv := func(a, b *big.Int) *big.Int {
		q, r := new(big.Int).QuoRem(a, b, new(big.Int))
		if r.Sign() != 0 {
			q.Add(q, big.NewInt(1))
		}
		return q
	}
	wantC := ceilDiv(new(big.Int).Mul(wantZ, big.NewInt(p.CoinPool)), big.NewInt(p.TotalShares))
	wantK := ceilDiv(new(big.Int).Mul(wantZ, big.NewInt(p.TokenPool)), big.NewInt(p.TotalShares))
	if !ok || z != wantZ.Int64() || cTaken != wantC.Int64() || kTaken != wantK.Int64() {
		t.Fatalf("z %d c' %d k' %d ok %v; want %v %v %v", z, cTaken, kTaken, ok, wantZ, wantC, wantK)
	}
	if z != 1414 || zPool != z || cTaken != 1000 || kTaken != 2000 || cTaken > c || kTaken > k {
		t.Fatalf("the design's example: z %d c' %d k' %d", z, cTaken, kTaken)
	}
	// an offer too small for one share is refused
	if _, _, _, _, ok := mintShares(1, 1, p); ok {
		t.Fatal("a deposit worth less than one share was accepted")
	}
}

// applyMint / applyBurn move a pool by the results: the pool takes c and k
// and its shares grow by zPool, mintShares' pool delta (ruling R21 c: the
// first mint's delta includes the locked DexMinimumLiquidity) - nothing is
// re-derived here.
func applyMint(p account.Pool, zPool, c, k int64) account.Pool {
	return account.Pool{CoinPool: p.CoinPool + c, TokenPool: p.TokenPool + k, TotalShares: p.TotalShares + zPool}
}

func applyBurn(p account.Pool, z, c, k int64) account.Pool {
	return account.Pool{CoinPool: p.CoinPool - c, TokenPool: p.TokenPool - k, TotalShares: p.TotalShares - z}
}

func mulBig(a, b int64) *big.Int { return new(big.Int).Mul(big.NewInt(a), big.NewInt(b)) }

// shareValueKept: C'*Z >= C*Z' and K'*Z >= K*Z' (a share's claim on each
// reserve did not fall), C' >= 1, K' >= 1, and the pool encodes.
func shareValueKept(t *testing.T, before, after account.Pool) {
	t.Helper()
	if before.TotalShares > 0 {
		if mulBig(after.CoinPool, before.TotalShares).Cmp(mulBig(before.CoinPool, after.TotalShares)) < 0 ||
			mulBig(after.TokenPool, before.TotalShares).Cmp(mulBig(before.TokenPool, after.TotalShares)) < 0 {
			t.Fatalf("share value fell: %+v -> %+v", before, after)
		}
	}
	if after.CoinPool < 1 || after.TokenPool < 1 || after.TotalShares <= common.DexMinimumLiquidity-1 {
		t.Fatalf("pool emptied: %+v", after)
	}
	account.EncodePool(after)
}

func TestMintBurnNeverLowersShareValue(t *testing.T) {
	// QWID_HEAVY_TESTS: a seeded 10^5-run property run beside
	// FuzzMintBurnShares.
	runs := 2000
	if os.Getenv("QWID_HEAVY_TESTS") != "" {
		runs = 100000
	}
	r := rand.New(rand.NewSource(11))
	for i := 0; i < runs; i++ {
		mintBurnRun(t, r.Int63(), 50)
	}
}

func FuzzMintBurnShares(f *testing.F) {
	f.Add(int64(1), uint8(40))
	f.Fuzz(func(t *testing.T, seed int64, steps uint8) {
		mintBurnRun(t, seed, int(steps))
	})
}

func mintBurnRun(t *testing.T, seed int64, steps int) {
	r := rand.New(rand.NewSource(seed))
	amt := func() int64 { return 1 + r.Int63n(int64(1)<<uint(1+r.Intn(62))) }
	p := account.Pool{}
	provided := int64(0) // shares held by providers
	for i := 0; i < steps; i++ {
		if p.TotalShares == 0 || r.Intn(3) > 0 {
			c, k := amt(), amt()
			z, zPool, cT, kT, ok := mintShares(c, k, p)
			if !ok {
				continue
			}
			if cT > c || kT > k || z < 1 || cT < 1 || kT < 1 {
				t.Fatalf("mint took %d/%d of %d/%d for %d shares", cT, kT, c, k, z)
			}
			if want := z + map[bool]int64{true: common.DexMinimumLiquidity}[p.TotalShares == 0]; zPool != want {
				t.Fatalf("pool delta %d for %d provider shares into %+v", zPool, z, p)
			}
			after := applyMint(p, zPool, cT, kT)
			shareValueKept(t, p, after)
			p = after
			provided += z
		} else {
			if provided == 0 {
				continue
			}
			z := 1 + r.Int63n(provided)
			c, k, ok := burnShares(z, p)
			if !ok {
				t.Fatalf("a burn of %d of the providers' %d shares was refused: %+v", z, provided, p)
			}
			after := applyBurn(p, z, c, k)
			shareValueKept(t, p, after)
			p = after
			provided -= z
		}
		if p.TotalShares != provided+common.DexMinimumLiquidity {
			t.Fatalf("Z %d, providers %d", p.TotalShares, provided)
		}
	}
}

func TestLiquidityRoundTripNoProfit(t *testing.T) {
	r := rand.New(rand.NewSource(12))
	for i := 0; i < 100000; i++ {
		p := account.Pool{CoinPool: 1 + r.Int63n(1<<50), TokenPool: 1 + r.Int63n(1<<50)}
		p.TotalShares = common.DexMinimumLiquidity + 1 + r.Int63n(1<<50)
		c, k := 1+r.Int63n(1<<50), 1+r.Int63n(1<<50)
		z, zPool, cT, kT, ok := mintShares(c, k, p)
		if !ok {
			continue
		}
		after := applyMint(p, zPool, cT, kT)
		cb, kb, ok := burnShares(z, after)
		if !ok {
			t.Fatalf("burning freshly minted shares refused")
		}
		if cb > cT || kb > kT {
			t.Fatalf("round trip returned %d/%d for %d/%d", cb, kb, cT, kT)
		}
	}
	// a first depositor gets back at most what it put in
	z, zPool, c, k, _ := mintShares(5000, 7000, account.Pool{})
	p := applyMint(account.Pool{}, zPool, c, k)
	cb, kb, ok := burnShares(z, p)
	if !ok || cb > 5000 || kb > 7000 || cb == 0 || kb == 0 {
		t.Fatalf("first depositor round trip: %d %d %v", cb, kb, ok)
	}
}

func TestBurnSharesRefusals(t *testing.T) {
	p := account.Pool{CoinPool: 100, TokenPool: 100, TotalShares: 1100}
	for _, z := range []int64{0, -1, math.MinInt64, 101, math.MaxInt64} {
		if _, _, ok := burnShares(z, p); ok {
			t.Fatalf("burn of %d accepted", z)
		}
	}
	if c, k, ok := burnShares(100, p); !ok || c != 9 || k != 9 {
		t.Fatalf("burn of 100: %d %d %v", c, k, ok)
	}
	for _, bad := range []account.Pool{{}, {CoinPool: 0, TokenPool: 5, TotalShares: 2000}, {CoinPool: 5, TokenPool: 0, TotalShares: 2000}} {
		if _, _, ok := burnShares(1, bad); ok {
			t.Fatalf("burn from %+v accepted", bad)
		}
		if _, _, _, _, ok := mintShares(10, 10, bad); ok && bad.TotalShares != 0 {
			t.Fatalf("mint into %+v accepted", bad)
		}
	}
	// a pool without shares but with reserves is not empty: refused
	if _, _, _, _, ok := mintShares(5000, 5000, account.Pool{CoinPool: 1}); ok {
		t.Fatal("a mint into a pool with reserves and no shares was accepted")
	}
}

func TestDexSpotPrice(t *testing.T) {
	for _, c := range []struct {
		p   account.Pool
		dec uint8
	}{{account.Pool{CoinPool: 1000000, TokenPool: 2000000, TotalShares: 5}, 8}, {account.Pool{}, 8},
		{account.Pool{CoinPool: math.MaxInt64, TokenPool: 1, TotalShares: 1}, 18}, {account.Pool{CoinPool: 7, TokenPool: 3}, 0}} {
		if got, want := dexSpotPrice(c.p, c.dec), dexTokenPrice(c.p.CoinPool, c.p.TokenPool, c.dec); got != want {
			t.Fatalf("dexSpotPrice(%+v, %d) = %d, want %d", c.p, c.dec, got, want)
		}
	}
}

// TestDexShareVectors: section 6 of the frozen vector file (generated by
// account's tests from an independent math/big statement of design 8.2).
func TestDexShareVectors(t *testing.T) {
	raw, err := os.ReadFile("../account/testdata/native_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Dex struct {
			Items []struct {
				Name  string            `json:"name"`
				Op    string            `json:"op"`
				Pool  map[string]string `json:"pool"`
				In    map[string]string `json:"in"`
				OK    bool              `json:"ok"`
				Out   map[string]string `json:"out"`
				After map[string]string `json:"pool_after"`
				Isqrt string            `json:"isqrt"`
			} `json:"items"`
		} `json:"dex_shares"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Dex.Items) < 8 {
		t.Fatalf("%d dex vectors", len(f.Dex.Items))
	}
	num := func(m map[string]string, k string) int64 {
		v, err := strconv.ParseInt(m[k], 10, 64)
		if err != nil {
			t.Fatalf("bad number %q: %v", m[k], err)
		}
		return v
	}
	pool := func(m map[string]string) account.Pool {
		return account.Pool{CoinPool: num(m, "coin_pool"), TokenPool: num(m, "token_pool"), TotalShares: num(m, "total_shares")}
	}
	for _, v := range f.Dex.Items {
		p := pool(v.Pool)
		switch v.Op {
		case "mint":
			c, k := num(v.In, "c"), num(v.In, "k")
			z, zPool, cT, kT, ok := mintShares(c, k, p)
			if ok != v.OK {
				t.Fatalf("%s: ok %v, file %v", v.Name, ok, v.OK)
			}
			if !ok {
				continue
			}
			if z != num(v.Out, "z") || cT != num(v.Out, "c_taken") || kT != num(v.Out, "k_taken") || applyMint(p, zPool, cT, kT) != pool(v.After) {
				t.Fatalf("%s: z %d c' %d k' %d", v.Name, z, cT, kT)
			}
			if p.TotalShares == 0 {
				hi, lo := bits.Mul64(uint64(c), uint64(k))
				if strconv.FormatUint(isqrt128(hi, lo), 10) != v.Isqrt {
					t.Fatalf("%s: isqrt %d, file %s", v.Name, isqrt128(hi, lo), v.Isqrt)
				}
			}
		case "burn":
			z := num(v.In, "z")
			c, k, ok := burnShares(z, p)
			if ok != v.OK {
				t.Fatalf("%s: ok %v, file %v", v.Name, ok, v.OK)
			}
			if ok && (c != num(v.Out, "c") || k != num(v.Out, "k") || applyBurn(p, z, c, k) != pool(v.After)) {
				t.Fatalf("%s: c %d k %d", v.Name, c, k)
			}
		default:
			t.Fatalf("%s: op %q", v.Name, v.Op)
		}
	}
}
