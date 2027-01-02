package blocks

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	vm "github.com/qwid-org/qwid-node/core/evm"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/core/types"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/lockrank"
	loggerMain "github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"math/big"
)

var State stateDB.StateAccount
var StateMutex = lockrank.NewRWMutex(lockrank.State)
var VM *vm.EVM

type PasiveFunction struct {
	Address common.Address `json:"address"`
	OptData []byte         `json:"optData"`
	Height  int64          `json:"height"`
}

// evmCanTransfer reports whether addr's native balance covers amount (DB-C2).
func evmCanTransfer(db vm.StateDB, addr common.Address, amount *big.Int) bool {
	return db.GetBalance(addr).Cmp(amount) >= 0
}

// evmTransfer moves amount between native balances via the Phase 2 bridge
// (journaled, so a reverted EVM call restores both sides).
func evmTransfer(db vm.StateDB, from, to common.Address, amount *big.Int) {
	db.SubBalance(from, amount)
	db.AddBalance(to, amount)
}

// isContractCallTx reports whether the EVM (via EvaluateSC) owns this tx's value
// transfer, so the native ProcessTransaction path must NOT also move it. It must
// match EXACTLY the condition under which EvaluateSCForBlock routes a tx to
// EvaluateSC: OptData present, non-delegated recipient, and a sender that is
// neither a multisign account nor escrow-delayed (both skip SC execution).
func isContractCallTx(tx transactionsDefinition.Transaction, senderAcc account.Account, height int64) bool {
	if _, ok := tx.CancellationTarget(); ok {
		return false
	}
	if transactionsDefinition.IsPolicyCancel(tx) {
		return false // a protocol marker, not EVM input (stage 2C)
	}
	if len(tx.TxData.OptData) == 0 {
		return false
	}
	if common.IsRecoveryAddress(tx.TxData.Recipient) || tx.IsCommitmentRegistration() {
		return false // recovery data or a recovery commitment, not EVM input
	}
	if _, err := account.IntDelegatedAccountFromAddress(tx.TxData.Recipient); err == nil {
		return false // delegated recipient (staking/reward/DEX) — not an SC call
	}
	if senderAcc.MultiSignNumber > 0 {
		return false // multisign accounts skip SC execution
	}
	if senderAcc.TransactionDelay > 0 { // held in escrow at inclusion (S4-02)
		return false // escrow-delayed — SC not executed
	}
	return true
}

// ErrNativeSupplyChanged marks an execution that created or destroyed native
// coins. The EVM may only move coins between accounts; an execution that does
// otherwise - a VM bug like F1-01 (SELFDESTRUCT to itself) - is reverted and
// fails like any other, instead of breaking the block's supply check. A
// supply break used to invalidate every block carrying the transaction, while
// the transaction stayed in the pool to poison the next one.
var ErrNativeSupplyChanged = errors.New("execution changed the native coin supply")

// finishExecution ends a successful top-level execution: one that moved the
// native supply is reverted and reported as ErrNativeSupplyChanged, anything
// else is finalised. The caller holds StateMutex.
func finishExecution() error {
	if delta := State.NativeBalanceDelta(); delta != 0 {
		State.RevertToSnapshot(0)
		return fmt.Errorf("%w by %d", ErrNativeSupplyChanged, delta)
	}
	State.FinaliseTx()
	return nil
}

// dropBadTransaction removes from the pool a transaction whose execution
// makes its block invalid, so that the next block does not carry it again
// (pool hygiene). CheckBlockTransfers does the same for the transactions it
// rejects; without this, a block failing here or in the supply check left
// the transaction in the pool and every next block repeated the failure until
// the transaction aged out of the height window (about a day). Only failures
// caused by the transaction itself come here - a database error says nothing
// about it.
func dropBadTransaction(t transactionsDefinition.Transaction, bl Block, err error) {
	loggerMain.GetLogger().Printf("transaction %x makes block %d invalid (%v) - removing it from the pool",
		t.Hash.GetBytes()[:8], bl.GetHeader().Height, err)
	transactionsPool.RemoveBlockBreakingTransactionByHash(t.Hash.GetBytes(), bl.GetHeader().Height)
}

// ErrDexTokenCallRefused: the token's transfer did not revert but answered
// something other than success (protocol 3G-3).
var ErrDexTokenCallRefused = errors.New("the token's transfer returned no success")

// dexTransferSucceeded judges what a token's transfer returned.
func dexTransferSucceeded(ret []byte) bool {
	if len(ret) == 0 {
		return true
	}
	if len(ret) < 32 {
		return false
	}
	for _, b := range ret[:32] {
		if b != 0 {
			return true
		}
	}
	return false
}

// isEVMExecutionError reports whether err is an EVM execution failure — a
// contract-caused failure the sender pays for and the block includes — as
// opposed to a node/processing error, which must stay block-fatal. Anything
// not positively matched here is treated as block-fatal (the safe default).
func isEVMExecutionError(err error) bool {
	switch {
	case errors.Is(err, vm.ErrExecutionReverted),
		errors.Is(err, vm.ErrOutOfGas),
		errors.Is(err, vm.ErrCodeStoreOutOfGas),
		errors.Is(err, vm.ErrDepth),
		errors.Is(err, vm.ErrInsufficientBalance),
		errors.Is(err, vm.ErrContractAddressCollision),
		errors.Is(err, vm.ErrMaxCodeSizeExceeded),
		errors.Is(err, vm.ErrMaxInitCodeSizeExceeded),
		errors.Is(err, vm.ErrInvalidJump),
		errors.Is(err, vm.ErrWriteProtection),
		errors.Is(err, vm.ErrReturnDataOutOfBounds),
		errors.Is(err, vm.ErrGasUintOverflow),
		errors.Is(err, vm.ErrInvalidCode),
		errors.Is(err, vm.ErrNonceUintOverflow),
		errors.Is(err, vm.ErrPrecompileFailed),
		errors.Is(err, ErrDexTokenCallRefused),
		errors.Is(err, ErrNativeSupplyChanged):
		return true
	}
	var opErr *vm.ErrInvalidOpCode
	if errors.As(err, &opErr) {
		return true
	}
	var suErr *vm.ErrStackUnderflow
	if errors.As(err, &suErr) {
		return true
	}
	var soErr *vm.ErrStackOverflow
	if errors.As(err, &soErr) {
		return true
	}
	return false
}

// InitStateDB binds State to the EVM store over the node's database and
// reads EM only (design sec. 7): no EM is the empty state before genesis.
// Without a database it stops the node through StateFatal - a node never
// runs its EVM state in memory. Tests opt into a memory backend through
// the test hook (evmStateTesthook.go), and only while no database
// is open.
func InitStateDB() {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	var b stateDB.Backend
	switch {
	case database.MainDB != nil:
		b = stateDB.NewDBBackend(database.MainDB)
	case testEVMBackend != nil:
		b = testEVMBackend()
	default:
		StateFatal("no database for the state")
		return
	}
	if wrapEVMBackendForTest != nil {
		b = wrapEVMBackendForTest(b)
	}
	st, err := stateDB.OpenStateDB(b)
	if err != nil {
		StateFatal(fmt.Sprintf("cannot open the state: %v", err))
		return
	}
	account.BindStore(st.Native())
	if err := GuardLocalFault(account.ReloadMirrors); err != nil {
		StateFatal(fmt.Sprintf("cannot load native state at height %d: %v", st.Height(), err))
		return
	}
	State = st
	persistedBackend.Store(&backendRef{b})
}

// ErrDexLimitExceeded marks a DEX order whose signed price limit the trade
// would break (S7-07). Such an order is skipped, not a block error.
var ErrDexLimitExceeded = errors.New("dex price limit exceeded")

// checkDexLimit applies an order's coin limit to the coins the trade moves
// for the sender (amountCoin > 0 received, < 0 paid).
func checkDexLimit(operation int, amountCoin, coinLimit int64) error {
	if coinLimit <= 0 {
		return nil
	}
	if operation == 3 && -amountCoin > coinLimit {
		return fmt.Errorf("%w: buy costs %d, limit %d", ErrDexLimitExceeded, -amountCoin, coinLimit)
	}
	if operation == 4 && amountCoin < coinLimit {
		return fmt.Errorf("%w: sell pays %d, limit %d", ErrDexLimitExceeded, amountCoin, coinLimit)
	}
	return nil
}

type dexFill struct {
	data                 []byte
	from                 common.Address
	coins, tokens, price int64
	pool                 account.Pool
	shares               int64
}

func GenerateOptDataDEX(tx transactionsDefinition.Transaction, operation int, reserved int64, bl Block) ([]byte, common.Address, int64, int64, int64, error) {
	fill, err := prepareDexOrder(tx, operation, reserved, bl)
	return fill.data, fill.from, fill.coins, fill.tokens, fill.price, err
}

func prepareDexOrder(tx transactionsDefinition.Transaction, op int, reserved int64, bl Block) (f dexFill, err error) {
	qty, limit, _, err := transactionsDefinition.DexShapeRefusal(tx.TxData.OptData, op, tx.TxData.Amount)
	if err != nil {
		return f, err
	}
	token, sender, dex := tx.ContractAddress, tx.TxParam.Sender, common.GetDexAccountAddress()
	ti, registered, err := registeredToken(token)
	if err != nil {
		return f, err
	}
	if !registered {
		return f, fmt.Errorf("no token with a given address")
	}
	if !account.SenderKnown(sender.ByteValue, 0) {
		return f, fmt.Errorf("no account found in dex transfer")
	}
	p := account.GetPool(token.ByteValue)
	balance, err := tokenContractBalance(token, sender, bl)
	if err != nil {
		return f, err
	}
	held, err := tokenContractBalance(token, dex, bl)
	if err != nil {
		return f, err
	}
	coins := account.GetBalance(sender.ByteValue)
	dexCoins := account.GetBalance(dex.ByteValue)
	var ok bool
	switch op {
	case 2:
		if !dexCoversReserved(coins, -tx.TxData.Amount, reserved) {
			return f, fmt.Errorf("not enough coins in account for the offered deposit beside the sender's other transactions")
		}
		z, total, c, k, ok := mintShares(tx.TxData.Amount, qty, p)
		if !ok {
			return f, fmt.Errorf("deposit mints no representable shares")
		}
		f.coins, f.tokens = -c, -k
		f.shares, ok = common.AddInt64Checked(account.GetShares(token.ByteValue, sender.ByteValue), z)
		if !ok {
			return f, fmt.Errorf("provider share total exceeds int64")
		}
		p.TotalShares += total
	case 5:
		z := account.GetShares(token.ByteValue, sender.ByteValue)
		if qty > z {
			return f, fmt.Errorf("provider holds too few shares")
		}
		f.coins, f.tokens, ok = burnShares(qty, p)
		if !ok {
			return f, fmt.Errorf("withdrawal cannot be priced")
		}
		f.shares = z - qty
		p.TotalShares -= qty
	case 3, 4:
		f.coins, f.tokens, _, err = dexOrderAmounts(op, 0, qty, p.CoinPool, p.TokenPool, ti.Decimals)
		if err != nil {
			return f, err
		}
	}
	if err := checkDexLimit(op, f.coins, limit); err != nil {
		return f, err
	}
	if p.CoinPool, ok = common.AddInt64Checked(p.CoinPool, -f.coins); !ok || p.CoinPool < 0 {
		return f, fmt.Errorf("pool coin reserve out of range")
	}
	if p.TokenPool, ok = common.AddInt64Checked(p.TokenPool, -f.tokens); !ok || p.TokenPool < 0 {
		return f, fmt.Errorf("pool token reserve out of range")
	}
	if n, ok := common.AddInt64Checked(dexCoins, -f.coins); !ok || n < 0 {
		return f, fmt.Errorf("not enough coins in dex account or balance overflow")
	}
	if n, ok := common.AddInt64Checked(held, -f.tokens); !ok || n < 0 {
		return f, fmt.Errorf("not enough tokens in dex account or balance overflow")
	}
	if n, ok := common.AddInt64Checked(coins, f.coins); !ok || n < 0 {
		return f, fmt.Errorf("not enough coins in account or balance overflow")
	}
	if !dexCoversReserved(coins, f.coins, reserved) {
		return f, fmt.Errorf("not enough coins in account beside the sender's other transactions of the block")
	}
	if n, ok := common.AddInt64Checked(balance, f.tokens); !ok || n < 0 {
		return f, fmt.Errorf("not enough tokens in account or balance overflow")
	}
	f.pool = p
	f.price = dexSpotPrice(p, ti.Decimals)
	target := sender
	f.from = dex
	move := f.tokens
	if move < 0 {
		target = dex
		f.from = sender
		move = -move
	}
	f.data = append([]byte(nil), common.SelectorTransfer...)
	f.data = append(f.data, common.LeftPadBytes(target.GetBytes(), 32)...)
	f.data = append(f.data, common.LeftPadBytes(common.GetInt64ToBytesSC(move), 32)...)
	return f, nil
}

// registeredToken is the registered-token entry of a contract. An error is
// a read of the local state that failed: it wraps ErrLocalStorage and says
// nothing about the contract.
func registeredToken(contract common.Address) (stateDB.TokenInfo, bool, error) {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	ti, ok, err := State.TokenOf(contract)
	if err != nil {
		return stateDB.TokenInfo{}, false, fmt.Errorf("%w: token lookup of %x: %v", ErrLocalStorage, contract.GetBytes(), err)
	}
	return ti, ok, nil
}

// localFault aborts block application on a failure of this node's storage:
// the panic is recovered by CheckBlockAndTransferFunds and returned as
// ErrLocalStorage, so nothing on the way treats it as the transaction's or
// the block's fault (no skip, no drop, no ban).
func localFault(err error) {
	panic(stateDB.StorageError{Err: err})
}

// DexOrderRefusal refuses a DEX order naming a contract that is not a
// registered token (audit 2026-12-05 EVM-05). Execution skips such an order
// before any call into the contract (GenerateOptDataDEX), so a block carrying
// one stays valid and pays its fee for nothing; pool admission and the
// producer filter keep it out instead. A lookup that failed is returned
// wrapped in ErrLocalStorage: admission refuses without charging the source,
// the producer filter holds the order back.
func DexOrderRefusal(tx transactionsDefinition.Transaction) error {
	if n, err := account.IntDelegatedAccountFromAddress(tx.TxData.Recipient); err != nil || n <= 512 {
		return nil
	}
	_, ok, err := registeredToken(tx.ContractAddress)
	// Pool admission and the producer filter: a read-only use outside block
	// application, which must not grow the read cache (one record per
	// distinct contract named).
	StateMutex.Lock()
	derr := State.DropCleanReads()
	StateMutex.Unlock()
	if err == nil && derr != nil {
		err = fmt.Errorf("%w: %v", ErrLocalStorage, derr)
	}
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("DEX order %x names %x, which is not a registered token",
			tx.Hash.GetBytes()[:8], tx.ContractAddress.GetBytes())
	}
	return nil
}

// blockReservedSpend sums, per sender, what the block's transactions debit
// when its transfers are applied, after every contract and DEX execution: the
// fee of each, and the amount of each that is not a DEX order (an order's
// coins move with the order itself).
func blockReservedSpend(bl Block) map[[common.AddressLength]byte]int64 {
	reserved := map[[common.AddressLength]byte]int64{}
	for _, th := range bl.GetBlockTransactionsHashes() {
		t, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], th.GetBytes())
		if err != nil {
			t, err = transactionsDefinition.LoadFromDBPoolTx(common.TransactionDBPrefix[:], th.GetBytes())
			if err != nil {
				continue
			}
		}
		spend, ferr := t.CalcFee()
		if ferr != nil {
			continue
		}
		if n, derr := account.IntDelegatedAccountFromAddress(t.TxData.Recipient); (derr != nil || n <= 512) && t.TxData.Amount > 0 {
			spend += t.TxData.Amount
		}
		reserved[t.TxParam.Sender.ByteValue] += spend
	}
	return reserved
}

func EvaluateSCForBlock(bl Block) (bool, map[[common.HashLength]byte]string, map[[common.HashLength]byte]common.Address, map[[common.AddressLength]byte][]byte, map[[common.HashLength]byte][]byte) {
	addresses := map[[common.HashLength]byte]common.Address{}
	logs := map[[common.HashLength]byte]string{}
	rets := map[[common.HashLength]byte][]byte{}
	optDatas := map[[common.AddressLength]byte][]byte{}
	// Computed when the first DEX order is met; evmMoved is what contract
	// calls already took from a sender as msg.value, no longer owed.
	var reserved map[[common.AddressLength]byte]int64
	evmMoved := map[[common.AddressLength]byte]int64{}
	for _, th := range bl.GetBlockTransactionsHashes() {
		poolprefix := common.TransactionPoolHashesDBPrefix[:]
		t, err := transactionsDefinition.LoadFromDBPoolTx(poolprefix, th.GetBytes())
		if err != nil {
			poolprefix = common.TransactionDBPrefix[:]
			t, err = transactionsDefinition.LoadFromDBPoolTx(poolprefix, th.GetBytes())
			if err != nil {
				loggerMain.GetLogger().Println(err)
				return false, logs, map[[common.HashLength]byte]common.Address{}, map[[common.AddressLength]byte][]byte{}, map[[common.HashLength]byte][]byte{}
			}
		}

		// A rewind can supply a locally archived body from the previous branch.
		// Clear its outcome before an early exit (e.g. escrow on this branch).
		if status, _ := t.ExecutionResult(); status != "" {
			t.OutputLogs = nil
			if err := t.StoreToDBPoolTx(poolprefix); err != nil {
				loggerMain.GetLogger().Println(err)
				return false, logs, addresses, optDatas, rets
			}
		}

		if !account.SenderKnown(t.TxParam.Sender.ByteValue, 0) {
			loggerMain.GetLogger().Println("no account exist with this address")
			continue
		}
		senderAcc := account.GetAccount(t.TxParam.Sender.ByteValue, bl.GetHeader().Height-1)
		if senderAcc.TransactionDelay > 0 { // held in escrow at inclusion (S4-02)
			//TODO escrow does not execute SC
			continue

		} else if senderAcc.MultiSignNumber > 0 {
			//TODO MultiSignNumber does not execute SC
			continue
		}

		addressRecipient := t.TxData.Recipient
		if common.IsRecoveryAddress(addressRecipient) || t.IsCommitmentRegistration() {
			continue
		}
		n, err := account.IntDelegatedAccountFromAddress(addressRecipient)
		if err == nil && n > 512 { // 514 == operation 2 etc...
			operation := n - 512
			//DEX checking transaction
			if reserved == nil {
				reserved = blockReservedSpend(bl)
			}
			owed := max(reserved[t.TxParam.Sender.ByteValue]-evmMoved[t.TxParam.Sender.ByteValue], 0)
			fill, err := prepareDexOrder(t, operation, owed, bl)
			coinAmount := fill.coins
			loggerMain.GetLogger().Printf("Token Price: %v\n", fill.price)
			if errors.Is(err, ErrLocalStorage) {
				localFault(err) // this node's storage, not the order: no skip
			}
			if err != nil {
				// An order that cannot execute against the current state -
				// unknown token, balances or pool too small, its price limit
				// broken - is skipped: its fee was charged in
				// ProcessTransaction and nothing else has moved yet. Making it
				// a block error let one such order (any user's mistake)
				// invalidate every block that carried it, while it stayed in
				// the pool to poison the next one.
				loggerMain.GetLogger().Println("DEX order skipped:", err)
			}
			var trace string
			var ret []byte
			if err == nil {
				trace, ret, _, _, err = EvaluateSCDex(t.ContractAddress, fill.from, fill.data, t, bl)
				if err != nil {
					loggerMain.GetLogger().Println(err)
					if !isEVMExecutionError(err) {
						dropBadTransaction(t, bl, err)
						return false, logs, map[[common.HashLength]byte]common.Address{}, map[[common.AddressLength]byte][]byte{}, map[[common.HashLength]byte][]byte{}
					}
				}
			}
			t.RecordExecution(trace, withRevertReason(err, ret))
			if storeErr := t.StoreToDBPoolTx(poolprefix); storeErr != nil {
				loggerMain.GetLogger().Println(storeErr)
				return false, logs, map[[common.HashLength]byte]common.Address{}, map[[common.AddressLength]byte][]byte{}, map[[common.HashLength]byte][]byte{}
			}
			if err != nil {
				continue // fee charged; reserves, shares and balances stay put
			}
			aa := [common.AddressLength]byte{}
			da := [common.AddressLength]byte{}
			copy(aa[:], t.TxParam.Sender.GetBytes())
			dex := common.GetDexAccountAddress()
			copy(da[:], dex.GetBytes())
			// transfering coins KURA

			err = AddBalance(aa, coinAmount)
			if err != nil {
				loggerMain.GetLogger().Println(err)
				dropBadTransaction(t, bl, err)
				return false, nil, nil, nil, nil
			}
			err = AddBalance(da, -coinAmount)
			if err != nil {
				loggerMain.GetLogger().Println(err)
				dropBadTransaction(t, bl, err)
				return false, nil, nil, nil, nil
			}

			if operation == 2 || operation == 5 {
				account.SetLiquidity(t.ContractAddress.ByteValue, aa, fill.pool, fill.shares)
			} else {
				account.SetPool(t.ContractAddress.ByteValue, fill.pool)
			}

			continue
		}
		if err == nil {
			continue
		}
		if len(t.TxData.OptData) == 0 {
			continue
		}
		if _, ok := t.CancellationTarget(); ok {
			continue
		}
		if transactionsDefinition.IsPolicyCancel(t) {
			continue
		}

		l, ret, address, _, err := EvaluateSC(t, bl)
		// A successful top-level deployment of token-shaped OptData gets its
		// three registration views; the reserve its floor carries pays for
		// them (stage 2D, EVM-02). A view that fails, exceeds its cap or
		// does not decode leaves the contract deployed and NOT registered -
		// never a block error.
		if t.TxData.Recipient == common.EmptyAddress() && err == nil && transactionsDefinition.TokenShaped(t.TxData.OptData) {
			if name, symbol, decimals, ok := tokenRegistrationViews(address, bl); ok {
				// At the applying block's height on every node, whatever the
				// persist cadence (stage 2D: the token hash commits to it).
				StateMutex.Lock()
				rerr := State.RegisterNewToken(address, string(name), string(symbol), decimals, bl.GetHeader().Height)
				StateMutex.Unlock()
				if rerr != nil {
					localFault(rerr)
				}
			} else {
				loggerMain.GetLogger().Printf("token %s not registered for the DEX: its name(), symbol() or decimals() failed or is malformed",
					address.GetHex())
			}
		}
		if err != nil {
			loggerMain.GetLogger().Println(err)
			if isEVMExecutionError(err) {
				// Phase 3b (CONSENSUS): per-tx contract failure. The EVM's internal
				// snapshot (evm.go Call/create) already reverted this call's value
				// transfer and storage writes. Include the tx (ProcessTransaction
				// charges its size-based fee; value stays with the sender), record
				// it as failed, register NO contract, and do NOT reject the block.
				t.RecordExecution(l, withRevertReason(err, ret))
				if serr := t.StoreToDBPoolTx(poolprefix); serr != nil {
					loggerMain.GetLogger().Println(serr)
					return false, logs, map[[common.HashLength]byte]common.Address{}, map[[common.AddressLength]byte][]byte{}, map[[common.HashLength]byte][]byte{}
				}
				continue
			}
			// Non-execution (node/processing) error: block-fatal, as before,
			// and the transaction leaves the pool so the next block does not
			// carry it again.
			dropBadTransaction(t, bl, err)
			return false, logs, map[[common.HashLength]byte]common.Address{}, map[[common.AddressLength]byte][]byte{}, map[[common.HashLength]byte][]byte{}
		}
		if t.TxData.Amount > 0 {
			evmMoved[t.TxParam.Sender.ByteValue] += t.TxData.Amount
		}
		//TODO we should refund left gas
		//t.GasUsage -= int64(leftOverGas)
		t.ContractAddress = address
		t.RecordExecution(l, nil)
		err = t.StoreToDBPoolTx(poolprefix)
		if err != nil {
			loggerMain.GetLogger().Println(err)
			return false, logs, map[[common.HashLength]byte]common.Address{}, map[[common.AddressLength]byte][]byte{}, map[[common.HashLength]byte][]byte{}
		}
		hh := [common.HashLength]byte{}
		copy(hh[:], t.Hash.GetBytes()[:])
		rets[hh] = ret
		addresses[hh] = address
		logs[hh] = l
		aa := [common.AddressLength]byte{}
		copy(aa[:], address.GetBytes()[:])
		optDatas[aa] = t.TxData.OptData
	}
	return true, logs, addresses, optDatas, rets
}

// evmGasBudget converts a transaction's declared gas into the budget handed to
// the VM. It is the LAST line of defence for QWID-2026-11: admission and block
// verification enforce GasUsage <= MaxGasUsage, but this executor must not
// trust that they did — old pools, sync replays and future rule drift all
// deliver transactions that never passed the current Verify. The clamp keeps
// the historic x10 headroom multiplier while making the product incapable of
// exceeding ten block limits or wrapping (both factors are bounded first).
// randaoFromParent supplies the EVM's PREVRANDAO value from the committed
// parent-block hash. See the comment at its use sites; the nil-guard in
// opRandom remains as defence in depth.
// evmBlockHash is BLOCKHASH's source (through evmBlockHashes) in every EVM context (block execution,
// the DEX token call, RPC views, implicit views). The instruction calls it
// only for the 256 heights below the executing block, and answers zero for
// any other by itself. Inside that range every block is stored, so a hash
// that cannot be read - a failed read, no entry, an entry that is no hash -
// is a local storage fault (audit 2026-12-15, low 1): it used to read as
// zero, and the node then executed the contract on another input than its
// peers. The panic is the state store's own (stateDB.StorageError), which
// every caller already turns into "no verdict": the block is not applied,
// nothing is persisted and nobody is charged; a view answers an error.
func evmBlockHash(height uint64) common.Hash {
	key := append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(int64(height))...)
	hb, found, err := database.MainDB.GetOptional(key)
	switch {
	case err != nil:
		panic(stateDB.StorageError{Err: fmt.Errorf("reading the hash of block %d for BLOCKHASH: %w", height, err)})
	case !found:
		panic(stateDB.StorageError{Err: fmt.Errorf("no block indexed at height %d, which BLOCKHASH reads", height)})
	case len(hb) != common.HashLength:
		panic(stateDB.StorageError{Err: fmt.Errorf("the index entry of block %d has %d bytes, want %d", height, len(hb), common.HashLength)})
	}
	return common.BytesToHash(hb)
}

// evmBlockHashes is the BLOCKHASH source of ONE execution: each height is read
// from the block index once and answered from memory after that. The
// instruction costs 20 gas and a read about a microsecond, so a full block
// repeating it took seconds on every node. The memory ends with the execution
// - never share it: a rewind can put another block at a height. A failed read
// panics and is not remembered.
func evmBlockHashes() vm.GetHashFunc {
	var read map[uint64]common.Hash
	return func(height uint64) common.Hash {
		if h, ok := read[height]; ok {
			return h
		}
		h := evmBlockHash(height)
		if read == nil {
			read = make(map[uint64]common.Hash)
		}
		read[height] = h
		return h
	}
}

func randaoFromParent(bl Block) *common.Hash {
	h := common.BytesToHash(bl.GetHeader().PreviousHash.GetBytes())
	return &h
}

// evmExecutionConfig is the interpreter configuration of every EVM run - block
// execution, DEX token calls and views.
//
// Preimage recording is OFF (audit 2026-11-12 F-EVM-01). With it on, every
// KECCAK256 input was kept in the state's preimage map: never read, never pruned, not
// reverted when the call failed, and written out with every EVM snapshot -
// 69 MB for one transaction costing 0.137 QWD.
func evmExecutionConfig(tracer *vm.GVMLogger) vm.Config {
	jumpTable := vm.GetGenericJumpTable()
	return vm.Config{
		Debug:                   false, // S6-01: per-opcode tracing slowed every execution ~170x
		Tracer:                  tracer,
		NoBaseFee:               true,
		EnablePreimageRecording: false,
		JumpTable:               &jumpTable,
		ExtraEips:               []int{},
	}
}

func evmGasBudget(declared int64) uint64 {
	if declared < 0 {
		return 0
	}
	if declared > common.MaxGasUsage {
		declared = common.MaxGasUsage
	}
	// Exactly the declared gas (S6-03): fee, per-transaction and per-block
	// limits all count the declaration, so the EVM may not burn more.
	return uint64(declared)
}

// deployGasBudget is what a deployment's constructor runs on: the declared
// gas less the implicit-view reserve (stage 2D, EVM-02), saturating at 0, so
// the deployment and its registration views together never exceed the
// declaration.
func deployGasBudget(tx transactionsDefinition.Transaction) uint64 {
	budget := evmGasBudget(tx.GasUsage)
	reserve := uint64(tx.ImplicitViewReserve())
	if reserve >= budget {
		return 0
	}
	return budget - reserve
}

func EvaluateSC(tx transactionsDefinition.Transaction, bl Block) (logs string, ret []byte, address common.Address, leftOverGas uint64, err error) {
	if len(tx.TxData.OptData) == 0 {
		loggerMain.GetLogger().Println("no smart contract in transaction")
		return logs, ret, address, leftOverGas, nil
	}

	origin := tx.TxParam.Sender
	code := tx.TxData.OptData
	// Publish this block's consensus oracle values for the oracle precompiles
	// (0x100 price, 0x101 rand) before any EVM execution (deterministic:
	// the values are sealed in the block being evaluated).
	blockCtx := vm.BlockContext{
		CanTransfer: evmCanTransfer,
		Transfer:    evmTransfer,
		GetHash:     evmBlockHashes(),
		Coinbase:    common.EmptyAddress(),
		GasLimit:    uint64(common.MaxGasUsage),
		BlockNumber: new(big.Int).SetInt64(bl.GetHeader().Height),
		// The COMMITTED block timestamp, never the wall clock. Every validator
		// replays this block at a different moment; TIMESTAMP fed from the
		// local clock gave the same transaction different environmental input
		// on each node, so a contract branching on it could split state
		// silently — the header commits no post-state root, so nothing would
		// ever flag the divergence (QWID-2026-10). Replaying old blocks would
		// also be unable to reconstruct the original state.
		Time:       new(big.Int).SetInt64(bl.GetBlockTimeStamp()),
		Difficulty: new(big.Int).SetInt64(int64(bl.GetHeader().Difficulty)),
		BaseFee:    new(big.Int).SetInt64(int64(0)),
		// Consensus-committed and replay-stable: the parent block hash from
		// the header every validator already agreed on. Deterministic across
		// nodes and across time, which is the property QWID-2026-10 demands of
		// every environmental input; deliberately NOT node-local. It is of
		// course miner-known — PREVRANDAO here is an anti-panic determinism
		// value, not a randomness source; contracts needing randomness must
		// use the RAND oracle.
		Random: randaoFromParent(bl),
	}
	logger := vm.CreateGVMLogger()
	configCtx := evmExecutionConfig(&logger)
	txCtx := vm.TxContext{
		Origin:   tx.TxParam.Sender,
		GasPrice: new(big.Int).SetInt64(0),
	}
	StateMutex.Lock()
	defer StateMutex.Unlock()
	// Inside the lock (S6-02): the precompiles read package-level values, and
	// every EVM run - block execution and RPC views alike - holds StateMutex,
	// so no concurrent run can replace them before this one reads them.
	vm.SetQwidOracles(bl.contractOraclePrice(), bl.BaseBlock.RandOracle)

	VM = vm.NewEVM(blockCtx, txCtx, &State, evmChainConfig(), configCtx)
	defer VM.Cancel()

	VM.Origin = origin
	VM.GasPrice = new(big.Int).SetInt64(0)
	nonce := uint64(tx.TxParam.Nonce)

	// Reset all per-transaction transient execution state (journal, snapshot
	// counter, logs, suicides, EIP-2929 access list) so nothing captured
	// during a previous tx (LOG-opcode events, SELFDESTRUCT marks, warm
	// addresses/slots, or an unbounded journal) leaks into this one.
	State.ResetTransient()

	// EIP-2929: warm the tx sender, recipient, and precompiles at tx start.
	var accessDest *common.Address
	if tx.TxData.Recipient != common.EmptyAddress() {
		r := tx.TxData.Recipient
		accessDest = &r
	}
	rules := VM.ChainConfig().Rules(blockCtx.BlockNumber, blockCtx.Random != nil)
	State.PrepareAccessList(tx.TxParam.Sender, accessDest, vm.ActivePrecompiles(rules), nil)

	if transactionsDefinition.IsContractDeployment(tx) {
		ret, address, leftOverGas, err = VM.Create(vm.AccountRef(origin), code, deployGasBudget(tx), big.NewInt(tx.TxData.Amount), nonce)

		if err != nil {
			loggerMain.GetLogger().Println(err)
			return logger.ToString() + formatEVMLogs(State.GetLogs()), ret, address, leftOverGas, err
		}
	} else {
		address = tx.TxData.Recipient
		ret, leftOverGas, err = VM.Call(vm.AccountRef(origin), address, code, evmGasBudget(tx.GasUsage), big.NewInt(tx.TxData.Amount))
		if err != nil {
			loggerMain.GetLogger().Println(err)
			return logger.ToString() + formatEVMLogs(State.GetLogs()), ret, address, leftOverGas, err
		}
	}
	if err = finishExecution(); err != nil {
		loggerMain.GetLogger().Println(err)
		return logger.ToString(), nil, address, 0, err
	}

	return logger.ToString() + formatEVMLogs(State.GetLogs()), ret, address, leftOverGas, nil
}

// formatEVMLogs renders the LOG-opcode events collected via StateDB.AddLog
// during this execution as a JSON block appended to the tracer output. This
// is additive: it does not replace the existing tracer-based OutputLogs
// content, it feeds the same persistence path (t.OutputLogs) with the
// consensus-relevant contract event logs that were previously discarded
// because AddLog was a no-op.
func formatEVMLogs(evmLogs []*types.Log) string {
	if len(evmLogs) == 0 {
		return ""
	}
	b, err := json.Marshal(evmLogs)
	if err != nil {
		loggerMain.GetLogger().Println(err)
		return ""
	}
	return "\nEVM Logs:\n" + string(b)
}

func EvaluateSCDex(tokenAddress common.Address, sender common.Address, optData []byte, tx transactionsDefinition.Transaction, bl Block) (logs string, ret []byte, address common.Address, leftOverGas uint64, err error) {

	// Publish this block's consensus oracle values for the oracle precompiles
	// (0x100 price, 0x101 rand) before any EVM execution (deterministic:
	// the values are sealed in the block being evaluated).
	blockCtx := vm.BlockContext{
		CanTransfer: evmCanTransfer,
		Transfer:    evmTransfer,
		GetHash:     evmBlockHashes(),
		Coinbase:    common.EmptyAddress(),
		GasLimit:    uint64(common.MaxGasUsage),
		BlockNumber: new(big.Int).SetInt64(bl.GetHeader().Height),
		// The COMMITTED block timestamp, never the wall clock. Every validator
		// replays this block at a different moment; TIMESTAMP fed from the
		// local clock gave the same transaction different environmental input
		// on each node, so a contract branching on it could split state
		// silently — the header commits no post-state root, so nothing would
		// ever flag the divergence (QWID-2026-10). Replaying old blocks would
		// also be unable to reconstruct the original state.
		Time:       new(big.Int).SetInt64(bl.GetBlockTimeStamp()),
		Difficulty: new(big.Int).SetInt64(int64(bl.GetHeader().Difficulty)),
		BaseFee:    new(big.Int).SetInt64(int64(0)),
		// Consensus-committed and replay-stable: the parent block hash from
		// the header every validator already agreed on. Deterministic across
		// nodes and across time, which is the property QWID-2026-10 demands of
		// every environmental input; deliberately NOT node-local. It is of
		// course miner-known — PREVRANDAO here is an anti-panic determinism
		// value, not a randomness source; contracts needing randomness must
		// use the RAND oracle.
		Random: randaoFromParent(bl),
	}
	logger := vm.CreateGVMLogger()
	configCtx := evmExecutionConfig(&logger)
	txCtx := vm.TxContext{
		Origin:   tx.TxParam.Sender,
		GasPrice: new(big.Int).SetInt64(0),
	}
	StateMutex.Lock()
	defer StateMutex.Unlock()
	// Inside the lock (S6-02): the precompiles read package-level values, and
	// every EVM run - block execution and RPC views alike - holds StateMutex,
	// so no concurrent run can replace them before this one reads them.
	vm.SetQwidOracles(bl.contractOraclePrice(), bl.BaseBlock.RandOracle)

	//nonce := new(big.Int).SetInt64(int64(tx.TxParam.Nonce))

	VM = vm.NewEVM(blockCtx, txCtx, &State, evmChainConfig(), configCtx)
	defer VM.Cancel()

	VM.Origin = sender
	VM.GasPrice = new(big.Int).SetInt64(0)

	// Reset all per-transaction transient execution state before invoking the
	// VM so warm access-list entries / suicide marks / journal from a prior
	// EvaluateSC or EvaluateSCDex call don't bleed into this DEX execution.
	State.ResetTransient()
	// EIP-2929: warm the caller, the token and the precompiles, as EvaluateSC
	// does (audit 2026-12-05 EVM-05).
	State.PrepareAccessList(sender, &tokenAddress, vm.ActivePrecompiles(VM.ChainConfig().Rules(blockCtx.BlockNumber, blockCtx.Random != nil)), nil)

	snapshot := State.Snapshot()
	ret, leftOverGas, err = VM.Call(vm.AccountRef(sender), tokenAddress, optData, uint64(common.DexTokenCallGas), new(big.Int).SetInt64(0))
	if err != nil {
		return logger.ToString(), ret, tokenAddress, leftOverGas, err
	}
	// Protocol 3G-3 (review 2026-12-19, M3): "did not revert" is not
	// success. A transfer that answers must answer a 32-byte word that is
	// not zero; an empty return is a token that reports failure by
	// reverting (the template's). Anything else is a failed execution: what
	// the call changed is undone and the order is skipped, its fee paid.
	if !dexTransferSucceeded(ret) {
		State.RevertToSnapshot(snapshot)
		return logger.ToString(), ret, tokenAddress, leftOverGas, ErrDexTokenCallRefused
	}
	if err = finishExecution(); err != nil {
		return logger.ToString(), nil, tokenAddress, 0, err
	}

	return logger.ToString(), ret, tokenAddress, leftOverGas, nil
}

// GetBalance is a token's balanceOf(owner) as the DEX reads it: an implicit
// view (implicitView, capped at common.ImplicitViewGas, reverted) in the block
// being applied - its number and time, the parent's price - with no block
// read from the database (stage 2D, EVM-02; it used to load the tip). A
// failed view is an error and the order is skipped: a revert, out of gas, and
// a return that is not a 32-byte word holding an int64 (common.Int64FromSCWord;
// an EMPTY return included - it used to read as a balance of 0).
func GetBalance(coin common.Address, owner common.Address, bl Block) (int64, error) {
	if owner.ByteValue == common.GetDexAccountAddress().ByteValue {
		return account.GetPool(coin.ByteValue).TokenPool, nil
	}
	return tokenContractBalance(coin, owner, bl)
}

func tokenContractBalance(coin, owner common.Address, bl Block) (int64, error) {
	input := append(append([]byte{}, common.SelectorBalanceOf...), common.LeftPadBytes(owner.GetBytes(), 32)...)
	ret, _, err := implicitView(coin, input, bl)
	if err != nil {
		loggerMain.GetLogger().Println("Some error in SC query Get Balance", err)
		return 0, err
	}
	// The whole 256-bit word: a balance beyond int64 is refused, not
	// wrapped into a negative or truncated number.
	bal, ok := common.Int64FromSCWord(ret)
	if !ok {
		return 0, fmt.Errorf("token %s: balance of %s is not a 32-byte word holding an int64 (%d bytes returned)",
			coin.GetHex(), owner.GetHex(), len(ret))
	}
	return bal, nil
}

// ErrRPCViewBusy refuses an RPC view while common.RPCViewConcurrency others
// run or wait for the state (audit 2026-12-05 WEB-05).
var ErrRPCViewBusy = errors.New(common.RPCViewBusyReply)

// rpcViewSlots holds one token per RPC view running or waiting for StateMutex.
var rpcViewSlots = make(chan struct{}, common.RPCViewConcurrency)

// RPCViewsInFlight is the number of RPC views running or waiting for the state.
func RPCViewsInFlight() int { return len(rpcViewSlots) }

// viewForRPC runs a contract view for a wallet (RPC GTBL, VIEW, through
// RPCViewAt only - R2-KEYSEVM-04), never for block application, which uses implicitView (audit
// 2026-12-05 WEB-05, EVM-01; stage 2D EVM-02). Like it, everything the run
// journals - accounts it touched (a zero-value CALL creates the callee,
// EVM-01), storage, balances, logs, access list - is reverted, and the
// transient state reset, on every exit, panic included. It differs in two
// ways:
//   - the gas is common.RPCViewGasLimit, not common.ImplicitViewGas;
//   - at most common.RPCViewConcurrency run or wait for StateMutex at once; a
//     further one returns ErrRPCViewBusy at once, without taking the mutex.
//
// Like the implicit view it holds StateMutex exclusively, so it never runs
// in the middle of an EVM execution of block application.
func viewForRPC(contractAddr common.Address, OptData []byte, bl Block) (outputs string, logs string, ret []byte, address common.Address, leftOverGas uint64, err error) {
	select {
	case rpcViewSlots <- struct{}{}:
	default:
		return "", "", nil, address, 0, ErrRPCViewBusy
	}
	defer func() { <-rpcViewSlots }()

	origin := common.EmptyAddress()
	// The block context of implicitView: a view answers what the implicit
	// view would, within its gas.
	blockCtx := vm.BlockContext{
		CanTransfer: evmCanTransfer,
		Transfer:    evmTransfer,
		GetHash:     evmBlockHashes(),
		Coinbase:    common.EmptyAddress(),
		GasLimit:    uint64(common.MaxGasUsage),
		BlockNumber: new(big.Int).SetInt64(bl.GetHeader().Height),
		Time:        new(big.Int).SetInt64(bl.GetBlockTimeStamp()),
		Difficulty:  new(big.Int).SetInt64(int64(bl.GetHeader().Difficulty)),
		BaseFee:     new(big.Int).SetInt64(int64(0)),
		Random:      randaoFromParent(bl),
	}
	logger := vm.CreateGVMLogger()
	configCtx := evmExecutionConfig(&logger)
	txCtx := vm.TxContext{
		Origin:   origin,
		GasPrice: new(big.Int).SetInt64(0),
	}
	StateMutex.Lock()
	defer StateMutex.Unlock()
	// A failed state read inside the run is an error reply, never a panic
	// past the dispatcher (stage 2D); deferred after the lock, so it runs
	// before the unlock and after the revert below.
	defer func() {
		if r := recover(); r != nil {
			se, ok := storageErrorOf(r)
			if !ok {
				panic(r)
			}
			ret, outputs, logs, leftOverGas = nil, "", "", 0
			err = fmt.Errorf("%w: %v", ErrLocalStorage, se.Err)
		}
	}()
	// What the view read stays out of the overlay: a view never grows the
	// read cache, and never discards it (a block may be open).
	defer func() {
		if derr := State.DropCleanReads(); derr != nil && err == nil {
			err = fmt.Errorf("%w: %v", ErrLocalStorage, derr)
		}
	}()
	vm.SetQwidOracles(bl.contractOraclePrice(), bl.BaseBlock.RandOracle)
	// Its own EVM: the package-level VM belongs to block application.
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
	State.PrepareAccessList(origin, &contractAddr, vm.ActivePrecompiles(machine.ChainConfig().Rules(blockCtx.BlockNumber, blockCtx.Random != nil)), nil)

	ret, leftOverGas, err = machine.StaticCall(vm.AccountRef(origin), contractAddr, OptData, uint64(common.RPCViewGasLimit))
	if rpcViewAfterRunHook != nil {
		rpcViewAfterRunHook()
	}
	return hex.EncodeToString(ret), string(ret), ret, address, leftOverGas, err
}

// rpcViewAfterRunHook is nil outside tests. A test sets it to look at the
// state the view left before its deferred revert (StateMutex held).
var rpcViewAfterRunHook func()
