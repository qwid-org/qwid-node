package blocks

import (
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	vm "github.com/qwid-org/qwid-node/core/evm"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// R2-KEYSEVM-04: RPC views (RPCViewAt) take BlockMutex with TryLockForView, so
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

// Keep a real view request ready between each pair of contract calls.
func TestRPCViewsAtTipDoNotDelayApplication(t *testing.T) {
	heavy, call := viewTip(t)
	probe := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		for range probe {
			_, err := RPCViewAt(heavy, nil, nil)
			result <- err
		}
	}()
	defer close(probe)
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	for i := range 50 {
		probe <- struct{}{}
		select {
		case err := <-result:
			if !errors.Is(err, ErrRPCViewBusy) {
				t.Fatalf("view before block call %d: got %v, want busy", i, err)
			}
		case <-timeout.C:
			t.Fatal("RPC view did not return while the block held the mutex")
		}
		call()
	}
}

// Hold the state lock so a real view has entered RPCViewAt but cannot yet
// finish. A second view must yield; releasing the first lets the block run.
func TestRPCViewsDelayBlockApplicationOncePerBlock(t *testing.T) {
	heavy, call := viewTip(t)
	viewDone := make(chan error, 1)
	func() {
		StateMutex.Lock()
		defer StateMutex.Unlock()
		go func() {
			_, err := RPCViewAt(heavy, nil, nil)
			viewDone <- err
		}()
		deadline := time.Now().Add(10 * time.Second)
		for RPCViewsInFlight() == 0 {
			select {
			case err := <-viewDone:
				t.Fatalf("view exited before reaching state: %v", err)
			default:
			}
			if time.Now().After(deadline) {
				t.Fatal("view did not reach state")
			}
			runtime.Gosched()
		}
		second := make(chan error, 1)
		go func() {
			_, err := RPCViewAt(heavy, nil, nil)
			second <- err
		}()
		select {
		case err := <-second:
			if !errors.Is(err, ErrRPCViewBusy) {
				t.Fatalf("second view: got %v, want busy", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("second view blocked behind the active view")
		}
	}()
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()
	if err := <-viewDone; !errors.Is(err, vm.ErrOutOfGas) {
		t.Fatalf("active view: got %v, want out of gas", err)
	}
	for range 50 {
		call()
	}
}

func TestViewsYieldToWaitingSweep(t *testing.T) {
	heavy, _ := viewTip(t)
	transactionsPool.ResetPeriodicSweepForTest()
	t.Cleanup(transactionsPool.ResetPeriodicSweepForTest)
	now := time.Now()
	common.BlockMutex.Lock()
	_, ran := transactionsPool.PeriodicSweep(now)
	common.BlockMutex.Unlock()
	if ran || !transactionsPool.SweepWaiting() {
		t.Fatal("busy sweep did not register as waiting")
	}
	if _, err := RPCViewAt(heavy, nil, nil); !errors.Is(err, ErrRPCViewBusy) {
		t.Fatalf("view ahead of waiting sweep: got %v, want busy", err)
	}
	if _, ran := transactionsPool.PeriodicSweep(now); !ran || transactionsPool.SweepWaiting() {
		t.Fatal("waiting sweep did not run and clear its reservation")
	}
	if _, err := RPCViewAt(heavy, nil, nil); !errors.Is(err, vm.ErrOutOfGas) {
		t.Fatalf("view after sweep: got %v, want out of gas", err)
	}
}
