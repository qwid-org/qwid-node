package blocks

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 2D final review I-1: only a deployment of token-shaped OptData gets
// the three registration views (blocks/evaluate.go, the TokenShaped clause
// of the registration condition). A deployment carrying four of the five
// selectors pays no view reserve, so block application must neither run its
// views nor register it, even when its runtime answers valid name(),
// symbol() and decimals(): its evmRoot is the root of the bare deployment.

// evmRootNow is the evmRoot of the current EVM state.
func evmRootNow(t *testing.T) common.Hash {
	t.Helper()
	StateMutex.Lock()
	defer StateMutex.Unlock()
	root, err := State.EVMRoot()
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestNonTokenShapedDeployIsNotRegistered(t *testing.T) {
	sender := evmTestSender(t)
	runtime := ivRuntime(ivTokenCases()) // valid name(), symbol(), decimals(), balanceOf()
	initCode := ivInitCode(runtime, false)
	carried := 0
	for _, s := range [][]byte{common.SelectorName, common.SelectorSymbol, common.SelectorDecimals,
		common.SelectorBalanceOf, common.SelectorTransfer} {
		if bytes.Contains(initCode, s) {
			carried++
		}
	}
	if carried != 4 || bytes.Contains(initCode, common.SelectorTransfer) || transactionsDefinition.TokenShaped(initCode) {
		t.Fatalf("setup: the initcode carries %d of the five selectors (transfer %v), want four without transfer",
			carried, bytes.Contains(initCode, common.SelectorTransfer))
	}

	// Control: the same runtime behind token-shaped OptData registers, so
	// its views answer well-formed values.
	if ok, addr, _ := ivApplyFresh(t, sender, ivInitCode(runtime, true)); !ok || !registered(addr) {
		t.Fatalf("setup: the token-shaped deployment of the same runtime was not registered (block ok %v)", ok)
	}

	// Reference: the bare deployment (EvaluateSC alone runs no view and
	// registers nothing) on a fresh state.
	account.Accounts = account.AccountsType{AllAccounts: map[[common.AddressLength]byte]account.Account{
		sender.ByteValue: {Address: sender.ByteValue, Balance: 1_000_000_000},
	}}
	InitStateDB()
	bl, tx := ivDeployBlock(t, sender, initCode, 5_000_000)
	if _, _, _, _, err := EvaluateSC(tx, bl); err != nil {
		t.Fatalf("setup: the bare deployment failed: %v", err)
	}
	bare := evmRootNow(t)

	ok, addr, _ := ivApplyFresh(t, sender, initCode)
	if !ok {
		t.Fatal("the block is invalid")
	}
	if len(State.GetCode(addr)) == 0 {
		t.Fatal("the contract is not deployed")
	}
	if registered(addr) {
		t.Fatal("a deployment that is not token-shaped was registered as a token")
	}
	StateMutex.Lock()
	tokens, err := State.GetAllRegisteredTokens()
	StateMutex.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 0 {
		t.Fatalf("%d tokens registered, want none", len(tokens))
	}
	if got := evmRootNow(t); got != bare {
		t.Fatalf("the evmRoot %x is not the bare deployment's %x: block application left a token hash", got, bare)
	}
}

// Stage 2D final review m-6 (documented in CLAUDE.md): a contract that
// self-destructs naming ITSELF beneficiary keeps its balance, even when it
// was created in the same transaction (Ethereum's EIP-6780 burns it there):
// opSelfdestruct moves nothing for a self beneficiary and FinaliseTx clears
// only the EVM record. Supply-neutral: the coins stay at the address.
func TestSelfDestructToSelfInCreationKeepsBalance(t *testing.T) {
	sender := evmTestSender(t)
	before := GetSupplyInAccounts()
	tx := evmDeployTx(sender, []byte{0x30, 0xff}, 1_000_000, 1) // ADDRESS SELFDESTRUCT
	tx.TxData.Amount = 1000
	_, _, addr, _, err := EvaluateSC(tx, Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := account.GetBalance(addr.ByteValue); got != 1000 {
		t.Fatalf("the self-destructed contract holds %d, want 1000", got)
	}
	if State.GetNonce(addr) != 0 || len(State.GetCode(addr)) != 0 {
		t.Fatal("the contract created and destroyed in one transaction kept its record")
	}
	if after := GetSupplyInAccounts(); after != before {
		t.Fatalf("supply %d -> %d", before, after)
	}
}
