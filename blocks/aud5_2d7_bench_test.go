package blocks

// Stage 2D, Task 7 (T7): the cost of the EVM root and the persist of one
// block that changes 10 slots of one contract must not grow with the total
// number of slots the store holds - the sparse trees touch O(log n) nodes.
// Hashes and backend reads are counted (deterministic), time is measured.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
)

// slotReadCounter counts the backend reads per key prefix.
type slotReadCounter struct {
	*stateDB.MemBackend
	mu    sync.Mutex
	reads map[[2]byte]int
}

func (c *slotReadCounter) GetOptional(key []byte) ([]byte, bool, error) {
	if len(key) >= 2 {
		c.mu.Lock()
		c.reads[[2]byte{key[0], key[1]}]++
		c.mu.Unlock()
	}
	return c.MemBackend.GetOptional(key)
}

func (c *slotReadCounter) reset() {
	c.mu.Lock()
	c.reads = map[[2]byte]int{}
	c.mu.Unlock()
}

func (c *slotReadCounter) count(p [2]byte) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads[p]
}

// slotStore is a store holding n slots of one contract, persisted at
// heights 0..; height is the next free height.
type slotStore struct {
	b      *slotReadCounter
	s      *stateDB.Store
	addr   [20]byte
	n      int
	height int64
}

func benchSlotKey(i int) common.Hash {
	var k common.Hash
	binary.BigEndian.PutUint64(k[24:], uint64(i))
	k[0] = 0x51
	return k
}

const slotStoreChunk = 100_000

var (
	slotStoresMu sync.Mutex
	slotStores   = map[int]*slotStore{}
)

// slotStoreOf builds (once per process) a store with n slots of one
// contract, persisted in chunks of at most 100,000 slots.
func slotStoreOf(tb testing.TB, n int) *slotStore {
	tb.Helper()
	slotStoresMu.Lock()
	defer slotStoresMu.Unlock()
	if st, ok := slotStores[n]; ok {
		return st
	}
	b := &slotReadCounter{MemBackend: stateDB.NewMemBackend(), reads: map[[2]byte]int{}}
	s, err := stateDB.OpenStore(b)
	if err != nil {
		tb.Fatal(err)
	}
	st := &slotStore{b: b, s: s, n: n}
	copy(st.addr[:], bytes.Repeat([]byte{0xC0}, 20))
	if err := s.SetCode(st.addr, []byte{0x60, 0x00, 0x54, 0x00}); err != nil {
		tb.Fatal(err)
	}
	if err := s.SetNonce(st.addr, 1); err != nil {
		tb.Fatal(err)
	}
	for i := 0; i < n; i++ {
		var v common.Hash
		binary.BigEndian.PutUint64(v[24:], uint64(i)+1)
		if err := s.SetSlot(st.addr, benchSlotKey(i), v); err != nil {
			tb.Fatal(err)
		}
		if (i+1)%slotStoreChunk == 0 || i == n-1 {
			st.persist(tb)
		}
	}
	slotStores[n] = st
	return st
}

func (st *slotStore) persist(tb testing.TB) {
	tb.Helper()
	if _, err := st.s.EVMRoot(); err != nil {
		tb.Fatal(err)
	}
	if err := st.s.Persist(st.height, nil); err != nil {
		tb.Fatal(err)
	}
	st.height++
	if err := st.s.DropCleanReads(); err != nil {
		tb.Fatal(err)
	}
}

// block is one block's EVM work: 10 slots spread over the contract
// rewritten (values differ per round), EVMRoot, Persist; the overlay's
// clean reads are dropped after it, so every block reads cold.
func (st *slotStore) block(tb testing.TB, round int) {
	tb.Helper()
	for j := 0; j < 10; j++ {
		i := (j*st.n/10 + round*7919) % st.n
		var v common.Hash
		binary.BigEndian.PutUint64(v[24:], uint64(round)<<32|uint64(j))
		v[0] = 0xB0
		if err := st.s.SetSlot(st.addr, benchSlotKey(i), v); err != nil {
			tb.Fatal(err)
		}
	}
	st.persist(tb)
}

// blockCost is the mean of hashes, ES and EN reads and time over rounds
// blocks.
type blockCost struct {
	hashes, esReads, enReads float64
	time                     time.Duration
}

func (c blockCost) String() string {
	return fmt.Sprintf("%.0f hashes, %.0f ES reads, %.0f EN reads, %v", c.hashes, c.esReads, c.enReads, c.time)
}

func measureBlocks(tb testing.TB, st *slotStore, rounds int) blockCost {
	tb.Helper()
	st.block(tb, 0) // warm the code paths
	stateDB.ResetTreeHashCount()
	st.b.reset()
	start := time.Now()
	for r := 1; r <= rounds; r++ {
		st.block(tb, r)
	}
	el := time.Since(start)
	f := float64(rounds)
	return blockCost{hashes: float64(stateDB.TreeHashCount()) / f,
		esReads: float64(st.b.count(common.EVMSlotDBPrefix)) / f,
		enReads: float64(st.b.count(common.EVMStorageNodeDBPrefix)) / f,
		time:    el / time.Duration(rounds)}
}

func benchmarkRootAndPersist10Slots(b *testing.B, n int) {
	if n >= 1_000_000 && testing.Short() {
		b.Skip("10^6 slots: skipped under -short")
	}
	st := slotStoreOf(b, n)
	stateDB.ResetTreeHashCount()
	st.b.reset()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st.block(b, 1000+i)
	}
	b.StopTimer()
	b.ReportMetric(float64(stateDB.TreeHashCount())/float64(b.N), "hashes/block")
	b.ReportMetric(float64(st.b.count(common.EVMSlotDBPrefix))/float64(b.N), "ES-reads/block")
	b.ReportMetric(float64(st.b.count(common.EVMStorageNodeDBPrefix))/float64(b.N), "EN-reads/block")
}

func BenchmarkRootAndPersist10Slots1e3(b *testing.B) { benchmarkRootAndPersist10Slots(b, 1_000) }
func BenchmarkRootAndPersist10Slots1e5(b *testing.B) { benchmarkRootAndPersist10Slots(b, 100_000) }
func BenchmarkRootAndPersist10Slots1e6(b *testing.B) { benchmarkRootAndPersist10Slots(b, 1_000_000) }

// TestRootCostIndependentOfTotalSlots (T7, PASS CRITERION): for one block
// changing 10 slots of one contract, the hash count of EVMRoot + Persist at
// 10^6 total slots is at most 3x that at 10^3, the ES and EN reads at most
// 3x, the time at most 5x (a full rehash would be 1000x). Under -short the
// largest store is 10^5.
func TestRootCostIndependentOfTotalSlots(t *testing.T) {
	big := 1_000_000
	if testing.Short() {
		big = 100_000
	}
	const rounds = 50
	small := measureBlocks(t, slotStoreOf(t, 1_000), rounds)
	large := measureBlocks(t, slotStoreOf(t, big), rounds)
	t.Logf("10^3 slots: %v", small)
	t.Logf("%d slots: %v", big, large)
	ratio := func(a, b float64) float64 {
		if b == 0 {
			b = 1
		}
		return a / b
	}
	hr := ratio(large.hashes, small.hashes)
	es := ratio(large.esReads, small.esReads)
	en := ratio(large.enReads, small.enReads)
	tr := float64(large.time) / float64(small.time)
	t.Logf("ratios: hashes %.2f, ES reads %.2f, EN reads %.2f, time %.2f", hr, es, en, tr)
	if hr > 3 || es > 3 || en > 3 {
		t.Errorf("the root cost grows with the total slots: hashes %.2fx, ES reads %.2fx, EN reads %.2fx (limit 3x)", hr, es, en)
	}
	if tr > 5 {
		t.Errorf("the time grows with the total slots: %.2fx (limit 5x)", tr)
	}
}

// BenchmarkStateRootNativeSections records the share of the native sections
// (accounts, staking, DEX - O(accounts)) in the state root at 50,000
// accounts against the EVM root of a 10-slot block on a 10^5-slot store.
// No threshold: the number goes into the task report.
func BenchmarkStateRootNativeSections(b *testing.B) {
	account.AccountsRWMutex.Lock()
	saved := account.Accounts.AllAccounts
	accs := make(map[[common.AddressLength]byte]account.Account, 50_000)
	for i := 0; i < 50_000; i++ {
		var a [common.AddressLength]byte
		binary.BigEndian.PutUint64(a[:8], uint64(i)*0x9E3779B97F4A7C15)
		accs[a] = account.Account{Balance: int64(i) + 1, Address: a}
	}
	account.Accounts.AllAccounts = accs
	account.AccountsRWMutex.Unlock()
	b.Cleanup(func() {
		account.AccountsRWMutex.Lock()
		account.Accounts.AllAccounts = saved
		account.AccountsRWMutex.Unlock()
	})
	st := slotStoreOf(b, 100_000)
	var native, evm time.Duration
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t0 := time.Now()
		st.block(b, 5000+i)
		t1 := time.Now()
		if _, err := computeStateRootWithEVMRoot(100, common.Hash{}, nil); err != nil {
			b.Fatal(err)
		}
		native += time.Since(t1)
		evm += t1.Sub(t0)
	}
	b.StopTimer()
	b.ReportMetric(float64(native)/float64(b.N)/1e6, "native-ms/root")
	b.ReportMetric(float64(evm)/float64(b.N)/1e6, "evm-ms/block")
	b.ReportMetric(100*float64(native)/float64(native+evm), "native-%")
}
