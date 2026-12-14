package blocks

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/bits"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/stretchr/testify/require"
)

func costAddress(i int) (a [common.AddressLength]byte) {
	binary.BigEndian.PutUint64(a[12:], uint64(i+1))
	return
}

type measuredNativeCost struct {
	hashes  uint64
	reads   int
	elapsed time.Duration
}

// A leaf has an inner ancestor at each depth where its prefix still covers
// another stored leaf. Its closest neighbour in sorted order determines that
// depth. Adjacent changed paths share their common ancestors, counted once.
func transferHashBound(paths, changed []common.Hash) int {
	commonBits := func(a, b common.Hash) int {
		for i := range a {
			if v := a[i] ^ b[i]; v != 0 {
				return i*8 + bits.LeadingZeros8(v)
			}
		}
		return len(a) * 8
	}
	slices.SortFunc(changed, func(a, b common.Hash) int { return bytes.Compare(a[:], b[:]) })
	count := len(changed)
	for i, p := range changed {
		j := sort.Search(len(paths), func(i int) bool { return bytes.Compare(paths[i][:], p[:]) >= 0 })
		depth := 0
		if j > 0 {
			depth = commonBits(p, paths[j-1]) + 1
		}
		if j+1 < len(paths) {
			depth = max(depth, commonBits(p, paths[j+1])+1)
		}
		if i > 0 {
			depth -= commonBits(p, changed[i-1]) + 1
		}
		count += depth
	}
	return count
}

func nativeTransferCost(t *testing.T, n int) measuredNativeCost {
	t.Helper()
	b := &slotReadCounter{MemBackend: stateDB.NewMemBackend(), reads: map[[2]byte]int{}}
	s, err := stateDB.OpenStore(b)
	require.NoError(t, err)
	defer account.BindStoreForTest(s.Native())()
	var h int64
	paths := make([]common.Hash, 0, n+1)
	paths = append(paths, stateDB.NativePath(account.TypeSupplyTotals, nil))
	for i := 0; i < n; i++ {
		addr := costAddress(i)
		paths = append(paths, stateDB.NativePath(account.TypeAccount, addr[:]))
		account.SetBalance(addr, 100)
		if (i+1)%50000 == 0 || i+1 == n {
			require.NoError(t, s.Persist(h, nil, nil))
			h++
		}
	}
	slices.SortFunc(paths, func(a, b common.Hash) int { return bytes.Compare(a[:], b[:]) })
	var times []time.Duration
	var result measuredNativeCost
	for r := 0; r < 5; r++ {
		require.NoError(t, s.DropCleanReads())
		var changed []common.Hash
		for i := 0; i < 50; i++ {
			from := (2*i*n/100 + r) % n
			to := ((2*i+1)*n/100 + r) % n
			for _, idx := range []int{from, to} {
				addr := costAddress(idx)
				changed = append(changed, stateDB.NativePath(account.TypeAccount, addr[:]))
			}
			require.NoError(t, account.AddBalance(costAddress(from), -1))
			require.NoError(t, account.AddBalance(costAddress(to), 1))
		}
		b.reset()
		stateDB.ResetTreeHashCount()
		start := time.Now()
		_, err = s.NativeRoot()
		require.NoError(t, err)
		require.NoError(t, s.Persist(h, nil, nil))
		h++
		times = append(times, time.Since(start))
		want := transferHashBound(paths, changed)
		require.EqualValues(t, want, stateDB.TreeHashCount(), "hash each changed leaf and ancestor exactly once")
		result.hashes += stateDB.TreeHashCount()
		for _, count := range b.reads {
			result.reads += count
		}
	}
	slices.Sort(times)
	result.elapsed = times[len(times)/2]
	result.hashes /= 5
	result.reads /= 5
	t.Logf("%d accounts: %d hashes, %d point reads, median root + persist %v", n, result.hashes, result.reads, result.elapsed)
	return result
}

func TestNativeRootCostIndependentOfTotal(t *testing.T) {
	defer account.TakeWriterForTest()()
	n := 100000
	if heavyTests() {
		n = 1000000
	}
	nativeTransferCost(t, 1000)
	large := nativeTransferCost(t, n)
	if heavyTests() {
		require.Less(t, large.elapsed, 50*time.Millisecond)
	}
}

type tradeRecordWrites struct {
	account.KV
	keys map[string]bool
}

func (w *tradeRecordWrites) mark(typ byte, k []byte) {
	if typ < 0x40 && typ != account.TypeSupplyTotals {
		w.keys[string(append([]byte{typ}, k...))] = true
	}
}
func (w *tradeRecordWrites) Put(typ byte, k, v []byte) error {
	w.mark(typ, k)
	return w.KV.Put(typ, k, v)
}
func (w *tradeRecordWrites) Delete(typ byte, k []byte) error {
	w.mark(typ, k)
	return w.KV.Delete(typ, k)
}

func TestTradeWritesThreeRecords(t *testing.T) {
	defer account.TakeWriterForTest()()
	c := newSwitchChain(t)
	c.sealParent(t)
	r, apply, tx := deployDexTradeToken(t, c.opA, c.x, c.parent, nil, 1)
	h := r.sealed[len(r.sealed)-1].GetHeader().Height + 1
	parent := apply(tx(h, common.GetDelegatedAccountAddress(514), 50000, common.GetByteInt64(50000), 800000, 1000+h, r.token))
	for i := 0; i < 10000; i++ {
		account.SetShares(r.token.ByteValue, costAddress(i), 1)
	}
	account.SetShares(r.token.ByteValue, c.x.addr.ByteValue, 39000)
	w := &tradeRecordWrites{KV: State.Native(), keys: map[string]bool{}}
	defer account.BindStoreForTest(w)()
	h++
	trade := tx(h, common.GetDelegatedAccountAddress(515), 0, common.GetByteInt64(20), 800000, 1000+h, r.token)
	bl := realBlock(t, c.opA, h, parent, seedOf(3), seedOf(4), trade)
	require.True(t, EvaluateSmartContracts(&bl, parent))
	expected := map[string]bool{}
	for _, addr := range []common.Address{c.x.addr, common.GetDexAccountAddress()} {
		expected[string(append([]byte{account.TypeAccount}, addr.GetBytes()...))] = true
	}
	expected[string(append([]byte{account.TypeDexPool}, r.token.GetBytes()...))] = true
	require.Equal(t, expected, w.keys)
}
func TestViewInputRecordIndependentOfStakers(t *testing.T) {
	defer account.TakeWriterForTest()()
	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	size := 0
	for i := 0; i < 10000; i++ {
		account.SetStakingEntryForTest(i%3+1, account.StakingEntry{Stake: 1, Staker: costAddress(i)})
		if i == 9 || i == 9999 {
			_, v := account.ViewInputsPut(30)
			if size == 0 {
				size = len(v)
			}
			require.Len(t, v, size)
		}
	}
	t.Logf("NW record: %d bytes", size)
}
func TestBreakVoidCostFollowsYoungLocks(t *testing.T) {
	for _, l := range []int{0, 100, 1000} {
		t.Run(fmt.Sprint(l), func(t *testing.T) {
			defer account.TakeWriterForTest()()
			t.Cleanup(account.SnapshotStateForTest())
			account.ResetStateForTest()
			for i := 0; i < 10000; i++ {
				e := account.StakingEntry{Staker: costAddress(i), Stake: 100}
				if i < l {
					e.Locks = []account.Lock{{InitBlock: 10, Amount: 10, Slots: 1, Sender: [common.AddressLength]byte{99}}}
				}
				account.SetStakingEntryForTest(i%3+1, e)
			}
			d, a := account.StakingWritesForTest()
			_, err := account.VoidLocks(1, 11, 101)
			require.NoError(t, err)
			dd, aa := account.StakingWritesForTest()
			require.Equal(t, uint64(l), aa-a)
			require.EqualValues(t, min(3, l), dd-d)
			t.Logf("%d masked locks: %d entry writes, %d delegated writes", l, aa-a, dd-d)
		})
	}
}

func TestStartupReadsIndependentOfAccounts(t *testing.T) {
	defer account.TakeWriterForTest()()
	for _, n := range []int{1000, 100000} {
		b := &startupReads{Backend: stateDB.NewMemBackend()}
		store, err := stateDB.OpenStore(b)
		require.NoError(t, err)
		for i := 0; i < n; i++ {
			a := costAddress(i)
			require.NoError(t, store.Native().Put(account.TypeAccount, a[:], account.EncodeAccount(account.Account{Balance: 1})))
		}
		require.NoError(t, store.Native().Put(account.TypeSupplyTotals, nil, account.EncodeSupplyTotals(account.SupplyTotals{Balances: int64(n)})))
		require.NoError(t, store.Persist(0, nil, nil))
		b.nativeGets, b.nativeScans = 0, 0
		store, err = stateDB.OpenStore(b)
		require.NoError(t, err)
		restore := account.BindStoreForTest(store.Native())
		restore()
		require.Equal(t, 257, b.nativeGets)
		require.Zero(t, b.nativeScans)
		t.Logf("%d accounts: %d NV reads, %d scans", n, b.nativeGets, b.nativeScans)
	}
}

func TestRewardWritesAtMostThreeStakingRecords(t *testing.T) {
	defer account.TakeWriterForTest()()
	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	n := 1000
	if heavyTests() {
		n = 100000
	}
	for i := 0; i < n; i++ {
		account.SetStakingEntryForTest(7, account.StakingEntry{Staker: costAddress(i), Stake: 1})
	}
	d, e := account.StakingWritesForTest()
	require.NoError(t, payBlockRewards(rewardBlock(7, costAddress(0), 100, 200), AttestationSettlement{Minted: 1000}))
	dd, ee := account.StakingWritesForTest()
	require.EqualValues(t, 1, dd-d)
	require.EqualValues(t, 1, ee-e)
	t.Logf("%d stakers: %d delegated writes, %d entry writes", n, dd-d, ee-e)
}
