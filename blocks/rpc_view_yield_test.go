package blocks

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// R2-KEYSEVM-04: RPC views (RPCViewAt) take BlockMutex with TryLock, so
// block application waits for at most the one view in flight and nothing
// per contract call, and they answer busy while a due periodic sweep waits
// for BlockMutex. Adopted from the r3-state and r4-state research tests.

// pairingLoopRuntime copies its 192-byte pairing input (pairingInput) to memory and
// STATICCALLs the pairing precompile (0x08) until its gas runs out: a view
// that uses all of common.RPCViewGasLimit.
func pairingLoopRuntime(input []byte) []byte {
	code := []byte{0x60, 0xc0, 0x60, 0x00 /* patched */, 0x60, 0x00, 0x39}
	loopAt := len(code)
	code = append(code, 0x5b, 0x60, 0x20, 0x60, 0xc0, 0x60, 0xc0, 0x60, 0x00, 0x60, 0x08, 0x5a, 0xfa, 0x50, 0x60, byte(loopAt), 0x56)
	code[3] = byte(len(code))
	return append(code, input...)
}

// viewTip deploys the heavy view contract and a cheap one, stores a tip at
// height 11 and returns the contracts and a contract call of block
// application (one EvaluateSC).
func viewTip(t *testing.T) (heavy common.Address, call func()) {
	t.Helper()
	sender := evmTestSender(t)
	heavy = evm05Deploy(t, sender, pairingLoopRuntime(pairingInput()), 1)
	cheap := evm05Deploy(t, sender, []byte{0x00}, 2)
	sig, err := common.GetSignatureFromBytes([]byte{0, 1, 2, 3}, common.EmptyAddress())
	if err != nil {
		t.Fatal(err)
	}
	tip := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{PreviousHash: common.EmptyHash(), DelegatedAccount: common.EmptyAddress(),
		OperatorAccount: common.EmptyAddress(), Height: 11, Encryption1: []byte{}, Encryption2: []byte{}, SignatureMessage: []byte{1}, Signature: sig},
		BlockTimeStamp: 1000, PriceOracleData: []byte{}, RandOracleData: []byte{}}, TransactionsHashes: []common.Hash{}}
	if tip.BlockHash, err = tip.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
	if err := tip.StoreBlock(); err != nil {
		t.Fatal(err)
	}
	saved := common.GetHeight()
	common.SetHeight(11)
	t.Cleanup(func() { common.SetHeight(saved) })
	nonce := int64(3)
	call = func() {
		tx := evmDeployTx(sender, []byte{1}, 100_000, nonce)
		tx.TxData.Recipient = cheap
		nonce++
		if _, _, _, _, err := EvaluateSC(tx, tip); err != nil {
			t.Fatal(err)
		}
	}
	return heavy, call
}

// viewLoop keeps n goroutines calling RPCViewAt(heavy) until the returned
// stop is called; stop reports how many views ran and how many were busy.
func viewLoop(heavy common.Address, n int) (stop func() (ran, busy int64)) {
	var halt atomic.Bool
	var wg sync.WaitGroup
	var r, b atomic.Int64
	for g := 0; g < n; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !halt.Load() {
				if _, err := RPCViewAt(heavy, nil, nil); errors.Is(err, ErrRPCViewBusy) {
					b.Add(1)
				} else {
					r.Add(1)
				}
			}
		}()
	}
	return func() (int64, int64) {
		halt.Store(true)
		wg.Wait()
		return r.Load(), b.Load()
	}
}

// TestRPCViewsAtTipDoNotDelayApplication (r4-state): block application
// (BlockMutex held over 50 contract calls) with RPCViewConcurrency views kept
// ready waits for at most about one view.
func TestRPCViewsAtTipDoNotDelayApplication(t *testing.T) {
	heavy, call := viewTip(t)
	start := time.Now()
	if _, err := RPCViewAt(heavy, nil, nil); err != nil && !errors.Is(err, ErrRPCViewBusy) {
		t.Logf("view error (expected out of gas): %v", err)
	}
	one := time.Since(start)
	const n = 50
	apply := func() (wait, total time.Duration) {
		start := time.Now()
		common.BlockMutex.Lock()
		wait = time.Since(start)
		for i := 0; i < n; i++ {
			call()
		}
		common.BlockMutex.Unlock()
		return wait, time.Since(start)
	}
	_, alone := apply()
	stop := viewLoop(heavy, common.RPCViewConcurrency)
	time.Sleep(50 * time.Millisecond)
	var worstWait, worstTotal time.Duration
	for r := 0; r < 5; r++ {
		w, tot := apply()
		worstWait, worstTotal = max(worstWait, w), max(worstTotal, tot)
		time.Sleep(20 * time.Millisecond)
	}
	ran, busy := stop()
	t.Logf("one view %v; %d calls alone %v; with views kept ready: worst wait %v, worst total %v; views ran %d, busy %d",
		one, n, alone, worstWait, worstTotal, ran, busy)
	if limit := alone + 3*one + 50*time.Millisecond; worstTotal > limit {
		t.Fatalf("RPC views delayed block application: worst %v > %v", worstTotal, limit)
	}
}

// TestRPCViewsDelayBlockApplicationOncePerBlock (r3-state, ported to
// RPCViewAt): with a view in flight when the block starts, the block waits
// for that view once, never once per contract call.
func TestRPCViewsDelayBlockApplicationOncePerBlock(t *testing.T) {
	heavy, call := viewTip(t)
	start := time.Now()
	_, _ = RPCViewAt(heavy, nil, nil)
	one := time.Since(start)
	const n = 50
	start = time.Now()
	for i := 0; i < n; i++ {
		call()
	}
	alone := time.Since(start)
	stop := viewLoop(heavy, common.RPCViewConcurrency)
	for RPCViewsInFlight() == 0 {
		time.Sleep(time.Millisecond)
	}
	start = time.Now()
	common.BlockMutex.Lock()
	for i := 0; i < n; i++ {
		call()
	}
	common.BlockMutex.Unlock()
	contended := time.Since(start)
	ran, _ := stop()
	t.Logf("%d calls: alone %v, with views %v (%d views ran, one view %v)", n, alone, contended, ran, one)
	if limit := alone + one + 50*time.Millisecond; contended > limit {
		t.Fatalf("the views delayed the block by more than one view: %v > %v", contended, limit)
	}
}

// TestViewsYieldToWaitingSweep: under a stream of views, a due periodic
// sweep gets BlockMutex within 2 s.
func TestViewsYieldToWaitingSweep(t *testing.T) {
	heavy, _ := viewTip(t)
	transactionsPool.ResetPeriodicSweepForTest()
	t.Cleanup(transactionsPool.ResetPeriodicSweepForTest)
	stop := viewLoop(heavy, 4)
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	ran := false
	tries := 0
	for time.Since(start) < 2*time.Second && !ran {
		_, ran = transactionsPool.PeriodicSweep(time.Now())
		tries++
		if !ran {
			time.Sleep(10 * time.Millisecond)
		}
	}
	views, busy := stop()
	t.Logf("sweep ran %v after %v (%d tries); views ran %d, busy %d", ran, time.Since(start), tries, views, busy)
	if !ran {
		t.Fatal("a stream of RPC views kept the periodic sweep from BlockMutex for 2 s")
	}
}
