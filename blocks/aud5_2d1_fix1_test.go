package blocks

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2D Task 1, fix round 1. Ruling: an EMPTY balanceOf return is a
// failed view, never a balance of 0 (Int64FromSCWord, at least 32 bytes, is
// the single rule).

// stopRuntime returns nothing for balanceOf: STOP.
var stopRuntime = []byte{0x00}

func TestEmptyBalanceReturnIsAnError(t *testing.T) {
	sender := evmTestSender(t)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 11}}}
	for i, c := range []struct {
		name string
		bal  ivCase
	}{
		{"returns nothing", ivRuns(common.SelectorBalanceOf, stopRuntime)},
		{"returns 31 bytes", ivReturns(common.SelectorBalanceOf, ivWord(5)[:31])},
		{"reverts", ivReverts(common.SelectorBalanceOf)},
	} {
		token := ivDeploy(t, sender, ivRuntime(ivTokenCases(c.bal)), int64(i+1))
		if bal, err := GetBalance(token, sender, bl); err == nil {
			t.Errorf("%s: GetBalance = %d with no error, want an error", c.name, bal)
		}
	}
	token := ivDeploy(t, sender, ivRuntime(ivTokenCases(ivReturns(common.SelectorBalanceOf, ivWord(5)))), 9)
	if bal, err := GetBalance(token, sender, bl); err != nil || bal != 5 {
		t.Fatalf("a 32-byte balance word: %d, %v", bal, err)
	}
}

// A real block carrying DEX orders whose token balance view fails - one token
// whose balanceOf reverts, one whose balanceOf returns nothing: the orders are
// skipped, their fees paid, pools and balances unchanged; the block applies,
// and applying it again after a rewind gives the same state root.
func TestDexOrderWithFailedBalanceViewSkippedInRealBlock(t *testing.T) {
	logger.InitLogger()
	op := registeredStageBKey(t) // opens the test database
	x := anotherRegisteredKey(t)
	savedTree := transactionsPool.GlobalMerkleTree
	transactionsPool.InitPermanentTrie()
	t.Cleanup(func() { transactionsPool.GlobalMerkleTree = savedTree })
	InitStateDB()
	freshMainPool(t)
	withFreshHeldPools(t)

	const p = int64(100_000)
	initTestAccounts()
	initTestStaking()
	account.DexAccounts.AllDexAccounts = map[[common.AddressLength]byte]account.DexAccount{}

	// Two registered tokens in the parent's EVM state. Both accept empty
	// calldata (the token call of an order that moves no tokens), so an order
	// whose balance views passed would execute: a withdrawal (operation 5)
	// against an empty pool moves nothing but records the sender among the
	// pool's providers. With a balance of 0 read from an empty return it did.
	deployer := testAddress(0x5D)
	acceptEmpty := ivRuns([]byte{0, 0, 0, 0}, stopRuntime)
	reverting := ivDeploy(t, deployer, ivRuntime(append(ivTokenCases(ivReverts(common.SelectorBalanceOf)), acceptEmpty)), 1)
	empty := ivDeploy(t, deployer, ivRuntime(append(ivTokenCases(ivRuns(common.SelectorBalanceOf, stopRuntime)), acceptEmpty)), 2)
	StateMutex.Lock()
	State.RegisterNewToken(reverting, "R", "R", 8, 0)
	State.RegisterNewToken(empty, "E", "E", 8, 0)
	State.ResetTransient()
	StateMutex.Unlock()
	for _, tok := range []common.Address{reverting, empty} {
		account.SetDexAccountByAddressBytes(tok.GetBytes(), account.DexAccount{
			TokenAddress: tok,
			Balances:     map[[common.AddressLength]byte]account.CoinTokenDetails{},
		})
	}
	dex := common.GetDexAccountAddress()
	setBalance(dex, 2_000_000_000)
	setBalance(x.addr, 1_000_000_000_000)
	if err := account.Stake(op.addr.GetBytes(), common.MinStakingForNode, 40, 1, 1, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(40)
	account.ResetOperatorTriggers()

	staked, rewarded := GetSupplyInStakedAccounts()
	parent := parentAt(t, p-1)
	parent.BaseBlock.Supply = GetSupplyInAccounts() + staked + rewarded
	parent.BaseBlock.BaseHeader.Difficulty = 1
	parent.BaseBlock.BlockTimeStamp = common.GetCurrentTimeStampInSecond() - 600
	parent.BaseBlock.PriceOracleData, parent.BaseBlock.RandOracleData = []byte{}, []byte{}
	var err error
	if parent.BlockHash, err = parent.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
	if err := parent.StoreBlock(); err != nil {
		t.Fatal(err)
	}
	for _, store := range []func(int64) error{account.StoreAccounts, account.StoreStakingAccounts, account.StoreDexAccounts, PersistEVMState} {
		if err := store(p - 1); err != nil {
			t.Fatal(err)
		}
	}

	order := func(token common.Address, nonce int64) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{
			TxParam:         transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: x.addr, SendingTime: 1, Nonce: nonce},
			TxData:          transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(512 + 5), OptData: transactionsDefinition.DexOrderOptData(1, 0)},
			ContractAddress: token,
			Height:          p - 1, GasPrice: 1,
		}
		tx.GasUsage = tx.MinGasUsage()
		x.sign(t, &tx)
		return tx
	}
	o1, o2 := order(reverting, 1), order(empty, 2)
	fees := int64(0)
	for _, o := range []transactionsDefinition.Transaction{o1, o2} {
		f, err := o.CalcFee()
		if err != nil {
			t.Fatal(err)
		}
		fees += f
	}
	before := balanceOf(t, x.addr)
	dexBefore := balanceOf(t, dex)
	// Copied: a DexAccount's Balances map is shared with the live state.
	type pool struct{ coin, token, price, providers int64 }
	poolOf := func(tok common.Address) pool {
		a := account.GetDexAccountByAddressBytes(tok.GetBytes())
		return pool{a.CoinPool, a.TokenPool, a.TokenPrice, int64(len(a.Balances))}
	}
	poolsBefore := map[common.Address]pool{}
	for _, tok := range []common.Address{reverting, empty} {
		poolsBefore[tok] = poolOf(tok)
	}

	sealed := realBlock(t, op, p, parent, nil, seedOf(1), o1, o2)
	if _, err := applyRealBlock(t, sealed, parent); err != nil {
		t.Fatalf("a block with DEX orders whose balance view fails was refused: %v", err)
	}
	if got := balanceOf(t, x.addr); got != before-fees {
		t.Fatalf("the sender holds %d, want %d (fees paid, nothing else)", got, before-fees)
	}
	if got := balanceOf(t, dex); got != dexBefore {
		t.Fatalf("the DEX account moved %d -> %d", dexBefore, got)
	}
	for tok, b := range poolsBefore {
		if a := poolOf(tok); a != b {
			t.Fatalf("token %x pool changed: %+v -> %+v", tok.GetBytes()[:4], b, a)
		}
	}
	root := stateRootNow(t, p)

	rewindTo(t, p-1, p)
	if _, err := applyRealBlock(t, sealed, parent); err != nil {
		t.Fatalf("the block re-applied after a rewind was refused: %v", err)
	}
	if got := stateRootNow(t, p); got != root {
		t.Fatal("the second application gives another state root")
	}
}

// A panic inside implicitView still reverts what the run journalled and
// releases StateMutex.
func TestImplicitViewPanicRevertsAndUnlocks(t *testing.T) {
	sender := evmTestSender(t)
	addr := ivDeploy(t, sender, precompileCallRuntime, 1) // CALLs 0x04, creating its account
	var precompile common.Address
	precompile.ByteValue[common.AddressLength-1] = 0x04
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 11}}}
	before := stateRootNow(t, 10)

	sawChange := false
	implicitViewAfterRunHook = func() {
		// Stage 2D: the CALL creates no state (existence rule) but journals
		// the callee's account creation.
		sawChange = State.Snapshot() > 0
		panic("injected")
	}
	t.Cleanup(func() { implicitViewAfterRunHook = nil })
	p := panicOf(func() { _, _, _ = implicitView(addr, nil, bl) })
	implicitViewAfterRunHook = nil
	if p == nil || !strings.Contains(p.(string), "injected") {
		t.Fatalf("the injected panic did not propagate: %v", p)
	}
	if !sawChange {
		t.Fatal("the view journalled nothing before the panic; the revert check proves nothing")
	}
	if !StateMutex.TryLock() {
		t.Fatal("StateMutex is still held after a panic in implicitView")
	}
	created := State.Exist(precompile)
	journal := State.Snapshot()
	StateMutex.Unlock()
	if created || journal != 0 {
		t.Fatalf("a panicking view left state: account %v, journal %d", created, journal)
	}
	if got := stateRootNow(t, 10); got != before {
		t.Fatal("a panicking view changed the state root")
	}
}
