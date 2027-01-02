package blocks

import (
	"bytes"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	vm "github.com/qwid-org/qwid-node/core/evm"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/crypto"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/rpc/contractreply"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

const simSource = `// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;
contract Bomb {
    uint256 a = 7;
    constructor(address payable to) payable { selfdestruct(to); }
}
contract Sim {
    uint256[40] s;
    constructor() payable { s[39] = 1; }
    receive() external payable {}
    function fill() public payable { for (uint256 i = 0; i < 20; i++) s[i] = i + 1; }
    function deep(uint256 n) external { if (n == 0) fill(); else this.deep(n - 1); }
    function swallow() external { s[30]++; try this.fill() {} catch { s[31] = 1; } }
    function pay(address payable to) external payable { s[32]++; (bool ok, ) = to.call{value: msg.value}(""); require(ok); }
    function bomb() external payable { new Bomb{value: msg.value}(payable(address(this))); }
    function no() external payable { s[0] = 9; payable(address(1)).transfer(1); revert("no"); }
    function rich() external { s[34]++; if (gasleft() < 5000000) s[35]++; }
    function burn() external { while (true) s[0]++; }
    function spin() external pure { while (true) {} }
    function hashes(uint256 n) external { uint256 h; for (uint256 i = 0; i < 60; i++) h += uint256(blockhash(n)) >> 8; s[36] = h; }
    function ctx() external returns (uint256, uint256, uint256, uint256) {
        (, bytes memory p) = address(0x100).call(""); (, bytes memory r) = address(0x101).call("");
        return (block.number, block.prevrandao, uint256(bytes32(p)), uint256(bytes32(r)));
    }
    function env() external { (, bytes memory p) = address(0x100).call(""); s[33] = uint256(keccak256(p)) ^ block.prevrandao ^ block.number; }
}`

type simChain struct {
	*switchChain
	code []byte
	at   common.Address
}

// newSimChain is a stored, persisted tip with Sim deployed and holding coins.
func newSimChain(t *testing.T) simChain {
	t.Helper()
	within := simulationRetryWithin
	t.Cleanup(func() { simulationRetryWithin = within })
	simulationRetryWithin = time.Hour // a slow machine quotes as a fast one does
	file := filepath.Join(t.TempDir(), "sim.sol")
	if err := os.WriteFile(file, []byte(simSource), 0o600); err != nil {
		t.Fatal(err)
	}
	c := simChain{switchChain: newSwitchChain(t), code: solcBin(t, file, "Sim")}
	release := account.TakeWriterForTest()
	tx := evmDeployTx(c.x.addr, c.code, common.MaxGasUsage, 1)
	tx.TxData.Amount = 1000
	var err error
	if _, _, c.at, _, err = EvaluateSC(tx, Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: c.p - 3}}}); err != nil {
		t.Fatal(err)
	}
	release()
	c.sealParent(t)
	saved := common.GetHeight()
	common.SetHeight(c.p - 2)
	t.Cleanup(func() { common.SetHeight(saved) })
	return c
}

func (c simChain) call(sig string, amount int64, args ...*big.Int) transactionsDefinition.Transaction {
	data := append([]byte{}, crypto.Keccak256([]byte(sig))[:4]...)
	for _, a := range args {
		data = append(data, a.FillBytes(make([]byte, 32))...)
	}
	tx := evmDeployTx(c.x.addr, data, 0, 2)
	tx.TxData.Recipient, tx.TxData.Amount = c.at, amount
	return tx
}

func addrWord(b byte) *big.Int {
	a := testAddress(b)
	return new(big.Int).SetBytes(a.GetBytes())
}

func (c simChain) deploy(amount int64) transactionsDefinition.Transaction {
	tx := evmDeployTx(c.x.addr, c.code, 0, 2)
	tx.TxData.Amount = amount
	return tx
}

// held is everything a simulation must leave as it was.
type held struct {
	evm, native common.Hash
	stats       stateDB.StoreStats
	sender, at  int64
}

func (c simChain) held(t *testing.T) held {
	t.Helper()
	StateMutex.Lock()
	defer StateMutex.Unlock()
	evm, err := State.EVMRoot()
	if err != nil {
		t.Fatal(err)
	}
	native, err := State.NativeRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := State.DropCleanReads(); err != nil {
		t.Fatal(err)
	}
	h := held{evm: evm, native: native, stats: State.Stats(),
		sender: account.GetBalance(c.x.addr.ByteValue), at: account.GetBalance(c.at.ByteValue)}
	h.stats.NativeCached = 0 // a bounded read cache
	return h
}

// Whatever a simulation does and however it ends, nothing of it stays: on a
// persisted state and on one with writes waiting for their persist point.
func TestSimulationLeavesNothing(t *testing.T) {
	defer func(d time.Duration) { simulationTimeLimit = d }(simulationTimeLimit)
	simulationTimeLimit = time.Minute // under the race detector a full-gas run can take seconds
	c := newSimChain(t)
	fresh := addrWord(0x5E)
	broke := c.call("fill()", 0)
	broke.TxData.Amount = account.GetBalance(c.x.addr.ByteValue) + 1
	cases := []struct {
		name   string
		tx     transactionsDefinition.Transaction
		status byte
		text   string
	}{
		{"value call", c.call("pay(address)", 77, fresh), contractreply.OK, ""},
		{"deployment", c.deploy(5), contractreply.OK, ""},
		{"create and selfdestruct", c.call("bomb()", 9), contractreply.OK, ""},
		{"revert", c.call("no()", 3), contractreply.Reverted, ""},
		{"out of gas", c.call("burn()", 0), contractreply.Failed, "out of gas"},
		{"insufficient balance", broke, contractreply.Failed, "insufficient balance for transfer"},
	}
	for _, dirty := range []bool{false, true} {
		if dirty {
			release := account.TakeWriterForTest()
			tx := c.call("fill()", 11)
			tx.GasUsage = common.MaxGasUsage
			if _, _, _, _, err := EvaluateSC(tx, Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: c.p - 1}}}); err != nil {
				t.Fatal(err)
			}
			release()
		}
		before := c.held(t)
		if dirty == (before.stats.Slots == 0) {
			t.Fatalf("dirty %v: %+v", dirty, before.stats)
		}
		for _, x := range cases {
			changed := false
			simulateAfterRunHook = func(transactionsDefinition.Transaction, uint64) { changed = changed || State.Snapshot() > 0 }
			r, err := SimulateTransaction(x.tx)
			simulateAfterRunHook = nil
			if err != nil || r.Status != x.status || r.Height != c.p-2 || x.text != "" && string(r.Data) != x.text {
				t.Fatalf("%s: %+v %v", x.name, r, err)
			}
			if (r.Gas > 0) != (x.status == contractreply.OK) {
				t.Errorf("%s: gas %d at status %d", x.name, r.Gas, r.Status)
			}
			if x.status == contractreply.OK && !changed {
				t.Errorf("%s changed nothing while it ran: the test proves nothing", x.name)
			}
			// Raw first: held() itself would flush what a simulation left.
			StateMutex.Lock()
			raw, journal := State.Stats(), State.Snapshot()
			StateMutex.Unlock()
			raw.NativeCached = 0
			if raw != before.stats || journal != 0 {
				t.Errorf("%s (dirty %v) left %+v and a journal of %d, was %+v", x.name, dirty, raw, journal, before.stats)
			}
			if after := c.held(t); after != before {
				t.Errorf("%s (dirty %v): %+v, was %+v", x.name, dirty, after, before)
			}
			if account.AccountStored(testAddress(0x5E).ByteValue) {
				t.Errorf("%s: the paid address has an account", x.name)
			}
		}
	}
}

// The quoted gas is what block execution succeeds on, with exactly the gas
// left that the proving run had - where the size-based estimate fails.
func TestSimulatedGasSucceedsInABlock(t *testing.T) {
	c := newSimChain(t)
	tip, err := LoadBlock(c.p - 2)
	if err != nil {
		t.Fatal(err)
	}
	next := blockAfter(tip)
	estimate := c.call("fill()", 0)
	estimate.GasUsage = estimate.GasUsageEstimate()
	release := account.TakeWriterForTest() // a block's role; a simulation runs without it
	_, _, _, _, err = EvaluateSC(estimate, next)
	release()
	if !errors.Is(err, vm.ErrOutOfGas) {
		t.Fatalf("20 slots on the size-based %d gas: %v, want out of gas", estimate.GasUsage, err)
	}
	fresh := addrWord(0x5F)
	for name, tx := range map[string]transactionsDefinition.Transaction{
		"20 slots":      c.call("fill()", 0),
		"nested":        c.call("deep(uint256)", 0, big.NewInt(3)),
		"deeply nested": c.call("deep(uint256)", 0, big.NewInt(40)),
		"caught call":   c.call("swallow()", 0),
		"value":         c.call("pay(address)", 5, fresh),
		"deployment":    c.deploy(1),
		"bomb":          c.call("bomb()", 1),
	} {
		runs, left := 0, uint64(0)
		var last int64
		simulateAfterRunHook = func(tx transactionsDefinition.Transaction, l uint64) { runs, left, last = runs+1, l, tx.GasUsage }
		r, err := SimulateTransaction(tx)
		simulateAfterRunHook = nil
		if err != nil || r.Status != contractreply.OK {
			t.Fatalf("%s: %+v %v", name, r, err)
		}
		tx.GasUsage = r.Gas
		if r.Gas < tx.MinGasUsage() || r.Gas > common.MaxGasUsage || r.Gas != last || runs > 3 {
			t.Fatalf("%s: quoted %d, last run declared %d, %d runs", name, r.Gas, last, runs)
		}
		release := account.TakeWriterForTest()
		_, ret, _, realLeft, err := EvaluateSC(tx, next)
		if err != nil || realLeft != left || string(ret) != string(r.Data) {
			t.Errorf("%s on the quoted %d gas: left %d (simulated %d), %v", name, r.Gas, realLeft, left, err)
		}
		t.Logf("%s: quoted %d in %d runs, %d left (size-based estimate %d)", name, r.Gas, runs, realLeft, tx.GasUsageEstimate())
		// Undone, so that every case runs on the state it was simulated on.
		StateMutex.Lock()
		State.RevertToSnapshot(0)
		State.ResetTransient()
		StateMutex.Unlock()
		release()
	}
}

// A contract sees the next block: its number, the tip's hash as PREVRANDAO, the
// tip's price and random value.
func TestSimulationRunsInTheNextBlock(t *testing.T) {
	c := newSimChain(t)
	var tip Block
	tip.BaseBlock.BaseHeader.Height = 4321
	tip.BaseBlock.BaseHeader.PreviousHash[0] = 0x55
	tip.BlockHash[0], tip.BlockHash[31] = 0xAA, 0x07
	tip.BaseBlock.PriceOracle, tip.BaseBlock.RandOracle = 1234567, 7654321
	ret, _, err := simulate(c.call("ctx()", 0), blockAfter(tip))
	if err != nil || len(ret) != 4*32 {
		t.Fatalf("%x, %v", ret, err)
	}
	for i, want := range []*big.Int{big.NewInt(4322), new(big.Int).SetBytes(tip.BlockHash.GetBytes()), big.NewInt(1234567), big.NewInt(7654321)} {
		if got := new(big.Int).SetBytes(ret[32*i : 32*i+32]); got.Cmp(want) != 0 {
			t.Errorf("value %d is %x, want %x", i, got, want)
		}
	}
}

// A slow first run is the only one: anybody may ask for it.
func TestSlowSimulationRunsOnce(t *testing.T) {
	c := newSimChain(t)
	simulationRetryWithin = 0
	runs := 0
	simulateAfterRunHook = func(transactionsDefinition.Transaction, uint64) { runs++ }
	defer func() { simulateAfterRunHook = nil }()
	r, err := SimulateTransaction(c.call("fill()", 0))
	if err != nil || r.Status != contractreply.OK || r.Gas != common.MaxGasUsage || runs != 1 {
		t.Errorf("%+v %v after %d runs, want the maximum after one", r, err, runs)
	}
}

// Without a smaller figure that ran the same way, or without time to look for
// one, the quote is the maximum, which the first run proved.
// BLOCKHASH reads the block index once a height and run, as in a block: a
// contract repeating it must not hold the node's locks with database reads.
func TestSimulationReadsABlockHashOncePerRun(t *testing.T) {
	c := newSimChain(t)
	h := common.GetHeight() - 1
	key := append(append([]byte{}, common.BlockByHeightDBPrefix[:]...), common.GetByteInt64(h)...)
	reads := 0
	restore := database.FailReadsWhereForTest(func(k []byte) bool {
		if bytes.Equal(k, key) {
			reads++
		}
		return false
	})
	defer restore()
	r, err := SimulateTransaction(c.call("hashes(uint256)", 0, big.NewInt(h)))
	if err != nil || r.Status != contractreply.OK {
		t.Fatalf("%+v, %v", r, err)
	}
	if reads < 1 || reads > 3 {
		t.Errorf("60 BLOCKHASH of one height read the index %d times in at most three runs", reads)
	}
}

func TestSimulatedGasFallsBackToTheMaximum(t *testing.T) {
	c := newSimChain(t)
	defer func() { simulateAfterRunHook = nil }()
	for name, x := range map[string]struct {
		tx   transactionsDefinition.Transaction
		late bool
		runs int
	}{
		"path depends on gas": {c.call("rich()", 0), false, 3},
		"out of time":         {c.call("fill()", 0), true, 2},
	} {
		runs := 0
		simulateAfterRunHook = func(transactionsDefinition.Transaction, uint64) {
			if runs++; x.late && runs == 1 {
				time.Sleep(simulationTimeLimit * 3 / 4) // ends in time
			} else if x.late {
				time.Sleep(simulationTimeLimit / 2) // the limit passes in this one
			}
		}
		r, err := SimulateTransaction(x.tx)
		if err != nil || r.Status != contractreply.OK || r.Gas != common.MaxGasUsage || runs != x.runs {
			t.Errorf("%s: %+v %v after %d runs", name, r, err, runs)
		}
	}
}

// A simulation over writes no root has hashed yet leaves them as they are.
func TestSimulationOverUnhashedWrites(t *testing.T) {
	c := newSimChain(t)
	root := func(simulate bool) common.Hash {
		t.Helper()
		release := account.TakeWriterForTest()
		tx := c.call("fill()", 0)
		tx.GasUsage = common.MaxGasUsage
		_, _, _, _, err := EvaluateSC(tx, Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: c.p - 1}}})
		release()
		if err != nil {
			t.Fatal(err)
		}
		if simulate {
			for _, tx := range []transactionsDefinition.Transaction{c.call("no()", 0), c.call("bomb()", 1), c.call("swallow()", 0)} {
				if _, err := SimulateTransaction(tx); err != nil {
					t.Fatal(err)
				}
			}
		}
		StateMutex.Lock()
		defer StateMutex.Unlock()
		h, err := State.EVMRoot()
		if err != nil {
			t.Fatal(err)
		}
		if err := State.Discard(); err != nil {
			t.Fatal(err)
		}
		return h
	}
	if with, without := root(true), root(false); with != without {
		t.Fatalf("root %x with simulations, %x without", with.GetBytes(), without.GetBytes())
	}
}

// A token-shaped deployment's quote carries the reserve of its three views.
func TestSimulatedTokenDeploymentKeepsTheViewReserve(t *testing.T) {
	c := newSimChain(t)
	tx := evmDeployTx(c.x.addr, ivInitCode([]byte{0x00}, true), 0, 3)
	r, err := SimulateTransaction(tx)
	tx.GasUsage = r.Gas
	if err != nil || r.Status != contractreply.OK || tx.ImplicitViewReserve() == 0 || r.Gas < tx.MinGasUsage() {
		t.Fatalf("%+v %v, floor %d", r, err, tx.MinGasUsage())
	}
}

// Simulations before a block change nothing of what the block does.
func TestBlockAfterSimulationsHasTheSameRoot(t *testing.T) {
	c := newSimChain(t)
	txs := []transactionsDefinition.Transaction{
		c.signed(t, c.at, crypto.Keccak256([]byte("env()"))[:4], 1_000_000, 10),
		c.signed(t, c.at, crypto.Keccak256([]byte("fill()"))[:4], 1_000_000, 11),
	}
	bl := realBlock(t, c.opA, c.p-1, c.parent, nil, []byte("seed"), txs...)
	root := func() common.Hash {
		t.Helper()
		pooled(t, txs...)
		if _, err := applyRealBlock(t, bl, c.parent); err != nil {
			t.Fatal(err)
		}
		// Both contract calls ran: slots 0 (fill) and 33 (env) are set.
		StateMutex.Lock()
		for _, slot := range []byte{0, 33} {
			if State.GetState(c.at, common.Hash{31: slot}) == (common.Hash{}) {
				t.Errorf("the block left slot %d empty", slot)
			}
		}
		StateMutex.Unlock()
		r, err := ComputeStateRoot()
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	parent, err := ComputeStateRoot()
	if err != nil {
		t.Fatal(err)
	}
	want := root()
	if want == parent {
		t.Fatal("the block changed nothing")
	}
	rewindTo(t, c.p-2, c.p-1)
	for i, tx := range []transactionsDefinition.Transaction{c.call("env()", 0), c.call("fill()", 7), c.call("bomb()", 3), c.deploy(4), c.call("no()", 1), c.call("burn()", 0)} {
		want := []byte{contractreply.OK, contractreply.OK, contractreply.OK, contractreply.OK, contractreply.Reverted, contractreply.Failed}[i]
		if r, err := SimulateTransaction(tx); err != nil || r.Status != want {
			t.Fatalf("simulation %d: %+v %v", i, r, err)
		}
	}
	if got := root(); got != want {
		t.Fatalf("root %x after simulations, %x without", got.GetBytes(), want.GetBytes())
	}
}

// Transactions a block runs no contract for get no quote.
func TestSimulationOfWhatRunsNoContract(t *testing.T) {
	c := newSimChain(t)
	refused := func(tx transactionsDefinition.Transaction, text string) {
		t.Helper()
		r, err := SimulateTransaction(tx)
		if err != nil || r.Status != contractreply.Failed || r.Gas != 0 || !strings.Contains(string(r.Data), text) {
			t.Errorf("%+v %v, want %q", r, err, text)
		}
	}
	tx := c.call("fill()", 0)
	tx.TxData.OptData = nil
	refused(tx, "without data")
	tx = c.call("fill()", 0)
	tx.TxData.Recipient = common.GetDelegatedAccountAddress(3)
	refused(tx, "this recipient")
	tx = c.call("fill()", 0)
	tx.TxParam.Sender = testAddress(0x99)
	refused(tx, "no account")
	acc := account.GetAccount(c.x.addr.ByteValue, 0)
	acc.TransactionDelay = 10
	account.SetAccountForTest(acc)
	refused(c.call("fill()", 0), "escrow")
	acc.TransactionDelay, acc.MultiSignNumber = 0, 1
	account.SetAccountForTest(acc)
	refused(c.call("fill()", 0), "multi-signature")
}

// A simulation gives way to a block, ends at its time limit, and a panic or a
// storage fault inside it leaves the state and the locks free.
func TestSimulationGivesWayAndCleansUp(t *testing.T) {
	c := newSimChain(t)
	before := c.held(t)
	common.BlockMutex.Lock()
	_, err := SimulateTransaction(c.call("fill()", 0))
	common.BlockMutex.Unlock()
	if !errors.Is(err, ErrRPCViewBusy) {
		t.Fatalf("during a block: %v", err)
	}

	// StateMutex holds the simulation until a block waits.
	held, free := make(chan struct{}), make(chan struct{})
	go func() { StateMutex.Lock(); close(held); <-free; StateMutex.Unlock() }()
	<-held
	result := make(chan error)
	go func() { _, err := SimulateTransaction(c.call("spin()", 0)); result <- err }()
	for common.BlockMutex.TryLock() { // until the simulation has it
		common.BlockMutex.Unlock()
		time.Sleep(time.Millisecond)
	}
	locked := make(chan struct{})
	go func() { common.BlockMutex.Lock(); common.BlockMutex.Unlock(); close(locked) }()
	for !common.BlockMutex.Waiting() {
		time.Sleep(time.Millisecond)
	}
	close(free)
	if err := <-result; !errors.Is(err, ErrRPCViewBusy) {
		t.Fatalf("while a block waits: %v", err)
	}
	<-locked

	tip, err := LoadBlock(c.p - 2)
	if err != nil {
		t.Fatal(err)
	}
	spin := c.call("spin()", 0)
	spin.GasUsage = common.MaxGasUsage
	if _, _, err := simulateOnce(spin, blockAfter(tip), time.Now()); !errors.Is(err, errSimulationTooLong) {
		t.Fatalf("past the time limit: %v", err)
	}

	defer func() { simulateAfterRunHook = nil }()
	simulateAfterRunHook = func(transactionsDefinition.Transaction, uint64) {
		panic(stateDB.StorageError{Err: errors.New("disk")})
	}
	if _, err := SimulateTransaction(c.call("fill()", 5)); !errors.Is(err, ErrLocalStorage) {
		t.Fatalf("a storage fault: %v", err)
	}
	simulateAfterRunHook = func(transactionsDefinition.Transaction, uint64) { panic("bug") }
	func() {
		defer func() {
			if recover() != "bug" {
				t.Error("the panic was swallowed")
			}
		}()
		SimulateTransaction(c.call("fill()", 5))
	}()
	simulateAfterRunHook = nil
	if after := c.held(t); after != before {
		t.Fatalf("%+v, was %+v", after, before)
	}
	if r, err := SimulateTransaction(c.call("fill()", 0)); err != nil || r.Status != contractreply.OK {
		t.Fatalf("afterwards: %+v %v", r, err)
	}
}

// A run can return megabytes for a few gas; the reply never carries them.
func TestContractReplyIsBounded(t *testing.T) {
	c := newSimChain(t)
	returns := func(op byte, n int) transactionsDefinition.Transaction { // PUSH3 n PUSH1 0 op
		return evmDeployTx(c.x.addr, []byte{0x62, byte(n >> 16), byte(n >> 8), byte(n), 0x60, 0, op}, 0, 2)
	}
	const revert = 0xfd
	r, err := SimulateTransaction(returns(revert, contractreply.MaxReturnData))
	if err != nil || r.Status != contractreply.Reverted || len(r.Data) != contractreply.MaxReturnData {
		t.Fatalf("at the bound: status %d, %d bytes, %v", r.Status, len(r.Data), err)
	}
	for _, n := range []int{contractreply.MaxReturnData + 1, 2_640_000} {
		r, err := SimulateTransaction(returns(revert, n))
		if err != nil || r.Status != contractreply.Failed || r.Gas != 0 || !strings.Contains(string(r.Data), "more than the 65536") {
			t.Fatalf("%d bytes: status %d, gas %d, %.90q, %v", n, r.Status, r.Gas, r.Data, err)
		}
	}
	for _, err := range []error{nil, vm.ErrExecutionReverted} {
		if r, _ := contractRun(make([]byte, contractreply.MaxReturnData+1), 5, 1, err); r.Status != contractreply.Failed || len(r.Data) > 200 {
			t.Fatalf("%v: status %d with %d bytes", err, r.Status, len(r.Data))
		}
	}
}

// Judging a candidate's DEX orders waits for no simulation and no RPC view.
func TestDexOrderRefusalTakesNoStateMutex(t *testing.T) {
	c := newSimChain(t)
	done := make(chan error, 1)
	StateMutex.Lock()
	go func() { done <- DexOrderRefusal(dexBuyOrder(c.x.addr, c.at)) }()
	select {
	case err := <-done:
		StateMutex.Unlock()
		if err == nil || errors.Is(err, ErrLocalStorage) {
			t.Fatalf("an unregistered token: %v", err)
		}
	case <-time.After(5 * time.Second):
		StateMutex.Unlock()
		t.Fatal("it waits for StateMutex")
	}
}
