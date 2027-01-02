package blocks

import (
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	vm "github.com/qwid-org/qwid-node/core/evm"
	"github.com/qwid-org/qwid-node/rpc/contractreply"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

const (
	// simulationPoll is how often a running simulation looks for a waiting
	// block.
	simulationPoll = 5 * time.Millisecond
)

// simulationTimeLimit bounds how long one simulation holds common.BlockMutex:
// well under the 5 s a producer looks back for its winning second.
// A test on a slow machine raises it.
var simulationTimeLimit = 2 * time.Second

// simulationRetryWithin is how long after its start a simulation may begin
// another run to look for a smaller gas figure: each run of a slow contract
// holds the mutex as long again, for anybody who asks. Tests change it.
var simulationRetryWithin = 100 * time.Millisecond

var errSimulationTooLong = fmt.Errorf("%s: more than %v", contractreply.TooSlow, simulationTimeLimit)

// SimulateTransaction runs the contract call or deployment tx - unsigned; its
// sender, recipient, amount, nonce and OptData count - as the next block would,
// undoes all of it, and answers the gas to declare (RPC SIMU).
//
// The context is that of a block right after the tip: its number, PREVRANDAO
// (the tip's hash) and price (the tip's) are exactly what that block will
// have. Its time and random oracle value do not exist yet: a contract sees the
// clock and the TIP's random value. Reply.Height is the tip, whose state it ran
// on.
//
// Holding common.BlockMutex makes it the only simulation and keeps every RPC
// view out, so it needs no slot of its own and takes none of theirs. It gives
// way to a block: one that waits stops the run at its next jump, and code
// without jumps at its end (ErrRPCViewBusy).
func SimulateTransaction(tx transactionsDefinition.Transaction) (r contractreply.Reply, err error) {
	if transactionsPool.SweepWaiting() || !common.BlockMutex.TryLockForView() {
		return r, ErrRPCViewBusy
	}
	defer common.BlockMutex.Unlock()
	defer recoverLocalFault(&err)
	h := common.GetHeight()
	tip, err := LoadBlock(h)
	if err != nil {
		return r, err
	}
	if reason := noContractRun(tx, h); reason != "" {
		return contractreply.Reply{Status: contractreply.Failed, Height: h, Data: []byte(reason)}, nil
	}
	ret, gas, err := simulate(tx, blockAfter(tip))
	return contractRun(ret, gas, h, err)
}

// noContractRun says why a block would run no contract for tx; empty when it
// would (EvaluateSCForBlock's own rules).
func noContractRun(tx transactionsDefinition.Transaction, height int64) string {
	sender := account.GetAccount(tx.TxParam.Sender.ByteValue, height)
	switch {
	case !account.SenderKnown(tx.TxParam.Sender.ByteValue, 0):
		return "the sender has no account on the chain yet: a block runs no contract for it"
	case isContractCallTx(tx, sender, height):
		return ""
	case len(tx.TxData.OptData) == 0:
		return "a transaction without data runs no contract"
	case sender.MultiSignNumber > 0:
		return "the sender is a multi-signature account: a block runs no contract for it"
	case sender.TransactionDelay > 0:
		return "the sender is an escrow account: a block runs no contract for it"
	}
	return "a transaction to this recipient runs no contract"
}

// blockAfter is the context of a block on top of tip, as far as it is known.
func blockAfter(tip Block) Block {
	var bl Block
	bl.BaseBlock.BaseHeader.Height = tip.GetHeader().Height + 1
	bl.BaseBlock.BaseHeader.PreviousHash = tip.BlockHash
	bl.BaseBlock.BaseHeader.Difficulty = tip.GetHeader().Difficulty
	bl.BaseBlock.BlockTimeStamp = max(common.GetCurrentTimeStampInSecond(), tip.GetBlockTimeStamp()+1)
	bl.BaseBlock.RandOracle = tip.BaseBlock.RandOracle
	return bl.withContractPrice(tip)
}

// simulate finds the gas tx has to declare. What a run used is not what it
// needs: a nested call gets at most 63/64 of what is left. So the first run
// has the most gas a transaction may declare, and a smaller figure is quoted
// only after a run with exactly that declaration succeeded AND used the same
// gas - a contract that catches a nested call running out of gas succeeds too,
// but not in the same way. At most three runs, and none more once they took long;
// without a smaller proven figure the quote is the maximum, which the first run
// proved.
func simulate(tx transactionsDefinition.Transaction, bl Block) (ret []byte, gas int64, err error) {
	start := time.Now()
	deadline := start.Add(simulationTimeLimit)
	tx.GasUsage = common.MaxGasUsage
	ret, used, err := simulateOnce(tx, bl, deadline)
	if err != nil {
		return ret, 0, err
	}
	for _, percent := range []int64{125, 200} {
		if time.Since(start) > simulationRetryWithin {
			break
		}
		tx.GasUsage = max(tx.MinGasUsage(), tx.ImplicitViewReserve()+int64(used)*percent/100)
		if tx.GasUsage >= common.MaxGasUsage {
			break
		}
		_, again, err := simulateOnce(tx, bl, deadline)
		if err == nil && again == used {
			return ret, tx.GasUsage, nil
		}
		if errors.Is(err, errSimulationTooLong) {
			break // the first run stands, and proved the maximum
		}
		if err != nil && !isEVMExecutionError(err) {
			return nil, 0, err
		}
	}
	return ret, common.MaxGasUsage, nil
}

// simulateOnce mirrors EvaluateSC's run of tx on an EVM of its own (the
// package-level VM belongs to block application) and undoes it on every exit.
// It ends where EvaluateSC calls finishExecution: that writes the store beyond
// the journal's reach. StateMutex is held for this one run.
func simulateOnce(tx transactionsDefinition.Transaction, bl Block, deadline time.Time) (ret []byte, used uint64, err error) {
	origin := tx.TxParam.Sender
	blockCtx := vm.BlockContext{
		CanTransfer: evmCanTransfer,
		Transfer:    evmTransfer,
		GetHash:     evmBlockHashes(),
		Coinbase:    common.EmptyAddress(),
		GasLimit:    uint64(common.MaxGasUsage),
		BlockNumber: big.NewInt(bl.GetHeader().Height),
		Time:        big.NewInt(bl.GetBlockTimeStamp()),
		Difficulty:  big.NewInt(int64(bl.GetHeader().Difficulty)),
		BaseFee:     big.NewInt(0),
		Random:      randaoFromParent(bl),
	}
	logger := vm.CreateGVMLogger()

	StateMutex.Lock()
	defer StateMutex.Unlock()
	defer recoverLocalFault(&err)
	// Nothing the run read, or wrote and undid, stays in the overlay. EVMRoot
	// costs no hash for a value written back; it clears the marks that would
	// keep such entries.
	defer func() {
		_, rerr := State.EVMRoot()
		if derr := errors.Join(rerr, State.DropCleanReads()); derr != nil {
			ret, used, err = nil, 0, fmt.Errorf("%w: %w", ErrLocalStorage, derr)
		}
	}()
	vm.SetQwidOracles(bl.contractOraclePrice(), bl.BaseBlock.RandOracle)
	State.BeginView() // balances change in a copy, never in the accounts
	defer State.EndView()
	State.ResetTransient()
	defer func() {
		State.RevertToSnapshot(0)
		State.ResetTransient()
	}()

	machine := vm.NewEVM(blockCtx, vm.TxContext{Origin: origin, GasPrice: big.NewInt(0)}, &State, evmChainConfig(), evmExecutionConfig(&logger))
	done := make(chan struct{})
	defer close(done)
	go func() {
		poll := time.NewTicker(simulationPoll)
		defer poll.Stop()
		for {
			select {
			case <-done:
				return
			case <-poll.C:
				if common.BlockMutex.Waiting() || transactionsPool.SweepWaiting() || time.Now().After(deadline) {
					machine.Cancel()
					return
				}
			}
		}
	}()

	deploys := transactionsDefinition.IsContractDeployment(tx)
	var dest *common.Address
	if !deploys {
		dest = &tx.TxData.Recipient
	}
	State.PrepareAccessList(origin, dest, vm.ActivePrecompiles(machine.ChainConfig().Rules(blockCtx.BlockNumber, true)), nil)

	amount := big.NewInt(tx.TxData.Amount)
	var budget, left uint64
	if deploys {
		budget = deployGasBudget(tx)
		ret, _, left, err = machine.Create(vm.AccountRef(origin), tx.TxData.OptData, budget, amount, uint64(tx.TxParam.Nonce))
	} else {
		budget = evmGasBudget(tx.GasUsage)
		ret, left, err = machine.Call(vm.AccountRef(origin), *dest, tx.TxData.OptData, budget, amount)
	}
	if simulateAfterRunHook != nil {
		simulateAfterRunHook(tx, left)
	}
	if machine.Cancelled() { // a cancelled run ends without an error
		if time.Now().After(deadline) {
			return nil, 0, errSimulationTooLong
		}
		return nil, 0, ErrRPCViewBusy
	}
	return ret, budget - left, err
}

// simulateAfterRunHook is nil outside tests: it sees the state a run left,
// before it is undone (StateMutex held).
var simulateAfterRunHook func(tx transactionsDefinition.Transaction, leftOverGas uint64)
