package blocks

import (
	"math/big"

	"github.com/qwid-org/qwid-node/common"
	vm "github.com/qwid-org/qwid-node/core/evm"
)

// implicitView runs a contract view that block execution makes on its own -
// a token-shaped deployment's name(), symbol(), decimals(), a DEX order's
// balanceOf() (stage 2D, EVM-02). Consensus:
//   - a static call with exactly common.ImplicitViewGas, which the
//     transaction's declared floor reserves (Transaction.ImplicitViewReserve);
//     gasUsed is what it burned (all of it on out of gas);
//   - everything it journals - an account a CALL created, storage, balances,
//     logs, the access list - is reverted, and the transient state reset, on
//     every exit, panic included (C7);
//   - it runs in bl, the block being applied: bl's number, time and
//     PREVRANDAO, and the price bl's contracts read (the parent's,
//     Block.withContractPrice). No block is read from the database.
//
// An error (revert, out of gas, a write in the static call) is the caller's
// skip: a token not registered, a DEX order skipped.
func implicitView(contract common.Address, input []byte, bl Block) (ret []byte, gasUsed uint64, err error) {
	origin := common.EmptyAddress()
	blockCtx := vm.BlockContext{
		CanTransfer: evmCanTransfer,
		Transfer:    evmTransfer,
		GetHash: func(height uint64) common.Hash {
			hashBytes, _ := LoadHashOfBlock(int64(height))
			return common.BytesToHash(hashBytes)
		},
		Coinbase:    common.EmptyAddress(),
		GasLimit:    uint64(common.MaxGasUsage),
		BlockNumber: new(big.Int).SetInt64(bl.GetHeader().Height),
		// The committed block timestamp, never the wall clock (QWID-2026-10).
		Time:       new(big.Int).SetInt64(bl.GetBlockTimeStamp()),
		Difficulty: new(big.Int).SetInt64(int64(bl.GetHeader().Difficulty)),
		BaseFee:    new(big.Int).SetInt64(int64(0)),
		Random:     randaoFromParent(bl),
	}
	logger := vm.CreateGVMLogger()
	configCtx := evmExecutionConfig(&logger)
	txCtx := vm.TxContext{
		Origin:   origin,
		GasPrice: new(big.Int).SetInt64(0),
	}
	StateMutex.Lock()
	defer StateMutex.Unlock()
	// Inside the lock (S6-02): the precompiles read package-level values.
	vm.SetQwidOracles(bl.contractOraclePrice(), bl.BaseBlock.RandOracle)
	// Its own EVM: the package-level VM belongs to the transaction runs.
	machine := vm.NewEVM(blockCtx, txCtx, &State, evmChainConfig(), configCtx)
	defer machine.Cancel()
	machine.Origin = origin
	machine.GasPrice = new(big.Int).SetInt64(0)

	State.BeginView()
	defer State.EndView()
	State.ResetTransient()
	snapshot := State.Snapshot()
	// Registered after the lock, so it runs before the unlock.
	defer func() {
		State.RevertToSnapshot(snapshot)
		State.ResetTransient()
	}()
	// EIP-2929: warm the caller, the contract and the precompiles, as
	// EvaluateSC does (audit 2026-12-05 EVM-05).
	State.PrepareAccessList(origin, &contract, vm.ActivePrecompiles(machine.ChainConfig().Rules(blockCtx.BlockNumber, blockCtx.Random != nil)), nil)

	gas := uint64(common.ImplicitViewGas)
	ret, left, err := machine.StaticCall(vm.AccountRef(origin), contract, input, gas)
	if implicitViewAfterRunHook != nil {
		implicitViewAfterRunHook()
	}
	return ret, gas - left, err
}

// implicitViewAfterRunHook is nil outside tests. A test sets it to inject a
// panic after the view ran and before its deferred revert, to check that
// the revert and the unlock still happen.
var implicitViewAfterRunHook func()

// tokenRegistrationViews runs a freshly deployed token-shaped contract's
// three registration views in bl. ok only when name() and symbol() pass the
// ABI string rule (common.TokenTextFromABI) and decimals() returns a word in
// 0..MaxTokenDecimals (trailing bytes ignored); any view error is not ok.
// The three views always run: their gas is reserved either way.
func tokenRegistrationViews(contract common.Address, bl Block) (name, symbol []byte, decimals uint8, ok bool) {
	nameRet, _, nameErr := implicitView(contract, common.SelectorName, bl)
	symbolRet, _, symbolErr := implicitView(contract, common.SelectorSymbol, bl)
	decimalsRet, _, decimalsErr := implicitView(contract, common.SelectorDecimals, bl)
	if nameErr != nil || symbolErr != nil || decimalsErr != nil {
		return nil, nil, 0, false
	}
	name, nameOK := common.TokenTextFromABI(nameRet)
	symbol, symbolOK := common.TokenTextFromABI(symbolRet)
	decimals, decimalsOK := tokenDecimalsFromWord(decimalsRet)
	if !nameOK || !symbolOK || !decimalsOK {
		return nil, nil, 0, false
	}
	return name, symbol, decimals, true
}
