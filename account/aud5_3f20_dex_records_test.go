package account

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func TestDexRecordScansAndNoOpWrites(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	a, b, c := [common.AddressLength]byte{1}, [common.AddressLength]byte{2}, [common.AddressLength]byte{3}
	pool := Pool{3000, 4000, 3000}
	SetLiquidity(a, c, pool, 1100)
	SetLiquidity(a, b, pool, 900)
	SetLiquidity(b, a, pool, 2000)
	p, s := DexWritesForTest()
	SetLiquidity(a, b, pool, 900)
	q, r := DexWritesForTest()
	if p != q || s != r {
		t.Fatal("identical records counted as writes")
	}
	if got := ScanPools(a, 1); len(got) != 1 || got[0] != (PoolOfToken{b, pool}) {
		t.Fatalf("pool cursor %+v", got)
	}
	if got := ScanProviders(a, b, 5); len(got) != 1 || got[0] != (ProviderShare{c, 1100}) {
		t.Fatalf("provider cursor %+v", got)
	}
	SetShares(a, c, 0)
	SetLiquidity(b, a, Pool{}, 0)
	if got := ScanPools([common.AddressLength]byte{}, 10); len(got) != 1 || got[0].Token != a {
		t.Fatalf("after delete %+v", got)
	}
	if got := ScanProviders(a, [common.AddressLength]byte{}, 10); len(got) != 1 || got[0] != (ProviderShare{b, 900}) {
		t.Fatalf("after delete %+v", got)
	}
	if got := ScanProviders(b, [common.AddressLength]byte{}, 10); len(got) != 0 {
		t.Fatalf("deleted pool %+v", got)
	}
}
