package blocks

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	vm "github.com/qwid-org/qwid-node/core/evm"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 2D, Task 1 (EVM-02, EVM-06): the views block execution makes on its
// own run under common.ImplicitViewGas, are reverted, see the applied block,
// and a token registers only when name() and symbol() pass the ABI string
// rule and decimals() is a word in 0..18.

// ---------------------------------------------------------------- fixtures

// ivCase is what one selector of a fixture contract does.
type ivCase struct {
	sel  []byte
	kind int    // ivReturn, ivRevert, ivLoop, ivCode
	data []byte // ivReturn: the return data; ivCode: the code after JUMPDEST
}

const (
	ivReturn = iota
	ivRevert
	ivLoop
	ivCode
)

func ivReturns(sel, data []byte) ivCase { return ivCase{sel: sel, kind: ivReturn, data: data} }
func ivReverts(sel []byte) ivCase       { return ivCase{sel: sel, kind: ivRevert} }
func ivLoops(sel []byte) ivCase         { return ivCase{sel: sel, kind: ivLoop} }
func ivRuns(sel, code []byte) ivCase    { return ivCase{sel: sel, kind: ivCode, data: code} }

func push2(v int) []byte { return []byte{0x61, byte(v >> 8), byte(v)} }

// ivRuntime assembles a dispatcher on the first four calldata bytes; an
// unknown selector reverts.
func ivRuntime(cases []ivCase) []byte {
	const header, dispatch, fallback = 6, 11, 4
	bodySize := func(c ivCase) int {
		switch c.kind {
		case ivReturn:
			return 16
		case ivRevert:
			return 5
		case ivLoop:
			return 5
		default:
			return 1 + len(c.data)
		}
	}
	bodyAt := make([]int, len(cases))
	pos := header + dispatch*len(cases) + fallback
	for i, c := range cases {
		bodyAt[i] = pos
		pos += bodySize(c)
	}
	dataAt := make([]int, len(cases))
	for i, c := range cases {
		if c.kind == ivReturn {
			dataAt[i] = pos
			pos += len(c.data)
		}
	}
	code := []byte{0x60, 0x00, 0x35, 0x60, 0xe0, 0x1c} // PUSH1 0 CALLDATALOAD PUSH1 0xe0 SHR
	for i, c := range cases {
		code = append(code, 0x80, 0x63) // DUP1 PUSH4
		code = append(code, c.sel...)
		code = append(code, 0x14)                // EQ
		code = append(code, push2(bodyAt[i])...) // PUSH2 body
		code = append(code, 0x57)                // JUMPI
	}
	code = append(code, 0x60, 0x00, 0x80, 0xfd) // PUSH1 0 DUP1 REVERT
	for i, c := range cases {
		code = append(code, 0x5b) // JUMPDEST
		switch c.kind {
		case ivReturn:
			code = append(code, push2(len(c.data))...)
			code = append(code, push2(dataAt[i])...)
			code = append(code, 0x60, 0x00, 0x39) // PUSH1 0 CODECOPY
			code = append(code, push2(len(c.data))...)
			code = append(code, 0x60, 0x00, 0xf3) // PUSH1 0 RETURN
		case ivRevert:
			code = append(code, 0x60, 0x00, 0x80, 0xfd)
		case ivLoop:
			code = append(code, push2(bodyAt[i])...)
			code = append(code, 0x56) // JUMP
		default:
			code = append(code, c.data...)
		}
	}
	for _, c := range cases {
		if c.kind == ivReturn {
			code = append(code, c.data...)
		}
	}
	return code
}

// ivInitCode deploys runtime; with tokenShaped the initcode also carries the
// five token selectors after the runtime (never executed, never copied).
func ivInitCode(runtime []byte, tokenShaped bool) []byte {
	const prefix = 15
	code := push2(len(runtime))
	code = append(code, push2(prefix)...)
	code = append(code, 0x60, 0x00, 0x39) // PUSH1 0 CODECOPY
	code = append(code, push2(len(runtime))...)
	code = append(code, 0x60, 0x00, 0xf3) // PUSH1 0 RETURN
	code = append(code, runtime...)
	if tokenShaped {
		for _, s := range [][]byte{common.SelectorName, common.SelectorSymbol, common.SelectorDecimals,
			common.SelectorBalanceOf, common.SelectorTransfer} {
			code = append(code, s...)
		}
	}
	return code
}

// ivABIString is the ABI encoding of a string: offset word, length word,
// text padded to a word, then trailing bytes.
func ivABIString(offset, length uint64, text []byte, trailing int) []byte {
	out := make([]byte, 64)
	binary.BigEndian.PutUint64(out[24:32], offset)
	binary.BigEndian.PutUint64(out[56:64], length)
	out = append(out, text...)
	if r := len(text) % 32; r != 0 {
		out = append(out, make([]byte, 32-r)...)
	}
	return append(out, make([]byte, trailing)...)
}

func ivWord(v uint64) []byte {
	w := make([]byte, 32)
	binary.BigEndian.PutUint64(w[24:], v)
	return w
}

func ivText(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('A' + i%26)
	}
	return b
}

var (
	ivName     = ivABIString(0x20, 4, []byte("Name"), 0)
	ivSymbol   = ivABIString(0x20, 3, []byte("SYM"), 0)
	ivDecimals = ivWord(8)
)

// returnWordOf is code that returns one opcode's result as a word.
func returnWordOf(op byte) []byte {
	return []byte{op, 0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xf3}
}

// callPriceOracle CALLs the 0x100 precompile and returns its word.
var callPriceOracle = []byte{
	0x60, 0x20, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, // retSize retOff argsSize argsOff value
	0x61, 0x01, 0x00, 0x5a, 0xf1, 0x50, // PUSH2 0x100 GAS CALL POP
	0x60, 0x20, 0x60, 0x00, 0xf3, // RETURN mem[0:32]
}

// ivTokenCases is a well-formed token with some selectors replaced.
func ivTokenCases(override ...ivCase) []ivCase {
	cases := map[string]ivCase{
		string(common.SelectorName):      ivReturns(common.SelectorName, ivName),
		string(common.SelectorSymbol):    ivReturns(common.SelectorSymbol, ivSymbol),
		string(common.SelectorDecimals):  ivReturns(common.SelectorDecimals, ivDecimals),
		string(common.SelectorBalanceOf): ivReturns(common.SelectorBalanceOf, ivWord(1)),
	}
	for _, o := range override {
		cases[string(o.sel)] = o
	}
	out := []ivCase{}
	for _, s := range [][]byte{common.SelectorName, common.SelectorSymbol, common.SelectorDecimals, common.SelectorBalanceOf} {
		out = append(out, cases[string(s)])
	}
	return out
}

// ivDeployBlock is a block deploying initcode from sender (pooled, unsigned:
// application does not verify).
func ivDeployBlock(t *testing.T, sender common.Address, initCode []byte, declared int64) (Block, transactionsDefinition.Transaction) {
	t.Helper()
	tx := evmDeployTx(sender, initCode, declared, 1)
	ivPool(t, &tx)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 11}, BlockTimeStamp: 1_700_000_000},
		TransactionsHashes: []common.Hash{tx.Hash}}
	return bl, tx
}

func ivPool(t *testing.T, tx *transactionsDefinition.Transaction) {
	t.Helper()
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	sig, err := common.GetSignatureFromBytes(make([]byte, common.SignatureLength()), tx.TxParam.Sender)
	if err != nil {
		t.Fatal(err)
	}
	tx.Signature = sig
	if err := tx.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
}

// ivApplyFresh applies a deploy block to a fresh EVM state and the same
// native accounts: what one node does. It returns the block verdict, the
// deployed address and the state root after it.
func ivApplyFresh(t *testing.T, sender common.Address, initCode []byte) (bool, common.Address, common.Hash) {
	t.Helper()
	account.Accounts = account.AccountsType{AllAccounts: map[[common.AddressLength]byte]account.Account{
		sender.ByteValue: {Address: sender.ByteValue, Balance: 1_000_000_000},
	}}
	InitStateDB()
	bl, _ := ivDeployBlock(t, sender, initCode, 5_000_000)
	ok, _, addrs, _, _ := EvaluateSCForBlock(bl)
	var addr common.Address
	for _, a := range addrs {
		addr = a
	}
	root, err := ComputeStateRoot(10)
	if err != nil {
		t.Fatal(err)
	}
	return ok, addr, root
}

// ivDeploy deploys runtime (any length) outside a block, as no token.
func ivDeploy(t *testing.T, sender common.Address, runtime []byte, nonce int64) common.Address {
	t.Helper()
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}
	_, _, addr, _, err := EvaluateSC(evmDeployTx(sender, ivInitCode(runtime, false), 1_000_000, nonce), bl)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	return addr
}

// tokenOf is the registration of addr; a failed read fails the calling test
// through a panic.
func tokenOf(addr common.Address) (stateDB.TokenInfo, bool) {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	ti, ok, err := State.TokenOf(addr)
	if err != nil {
		panic(err)
	}
	return ti, ok
}

func registered(addr common.Address) bool {
	_, ok := tokenOf(addr)
	return ok
}

// ---------------------------------------------------------------- tests

func TestImplicitViewCap(t *testing.T) {
	sender := evmTestSender(t)
	initCode := ivInitCode(ivRuntime(ivTokenCases(ivLoops(common.SelectorName))), true)
	ok, addr, _ := ivApplyFresh(t, sender, initCode)
	if !ok {
		t.Fatal("a block deploying a token whose name() loops forever is invalid")
	}
	if len(State.GetCode(addr)) == 0 {
		t.Fatal("the contract is not deployed")
	}
	if registered(addr) {
		t.Fatal("a token whose name() exceeds the view cap was registered")
	}
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 11}}}
	_, used, err := implicitView(addr, common.SelectorName, bl)
	if !errors.Is(err, vm.ErrOutOfGas) {
		t.Fatalf("a looping view returned %v, want out of gas", err)
	}
	if used != uint64(common.ImplicitViewGas) {
		t.Fatalf("a looping view used %d gas, want exactly %d", used, common.ImplicitViewGas)
	}
}

func TestTokenRegistrationABIClauses(t *testing.T) {
	type tc struct {
		name     string
		override ivCase
	}
	short := func(b []byte) []byte { return b[:len(b)-1] }
	textCases := func(sel []byte, label string) []tc {
		return []tc{
			{label + ": offset 0x21", ivReturns(sel, ivABIString(0x21, 4, []byte("Abcd"), 0))},
			{label + ": non-zero byte in the offset word", ivReturns(sel, func() []byte {
				b := ivABIString(0x20, 4, []byte("Abcd"), 0)
				b[3] = 1
				return b
			}())},
			{label + ": set bit in the length's top 24 bytes", ivReturns(sel, func() []byte {
				b := ivABIString(0x20, 4, []byte("Abcd"), 0)
				b[32] = 0x80
				return b
			}())},
			{label + ": L = 0", ivReturns(sel, ivABIString(0x20, 0, nil, 32))},
			{label + ": L = 65", ivReturns(sel, ivABIString(0x20, 65, ivText(65), 0))},
			{label + ": one byte short", ivReturns(sel, ivABIString(0x20, 5, ivText(5), 0)[:64+5-1])},
			{label + ": 63 bytes", ivReturns(sel, ivABIString(0x20, 1, ivText(1), 0)[:63])},
			{label + ": reverts", ivReverts(sel)},
		}
	}
	cases := append(textCases(common.SelectorName, "name"), textCases(common.SelectorSymbol, "symbol")...)
	cases = append(cases,
		tc{"decimals: reverts", ivReverts(common.SelectorDecimals)},
		tc{"decimals: 19", ivReturns(common.SelectorDecimals, ivWord(19))},
		tc{"decimals: 31 bytes", ivReturns(common.SelectorDecimals, short(ivWord(8)))},
		tc{"decimals: non-zero byte in the top 24", ivReturns(common.SelectorDecimals, func() []byte {
			w := ivWord(8)
			w[0] = 1
			return w
		}())},
	)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sender := evmTestSender(t)
			initCode := ivInitCode(ivRuntime(ivTokenCases(c.override)), true)
			ok, addr, root := ivApplyFresh(t, sender, initCode)
			if !ok {
				t.Fatal("the block is invalid; a failed token view is a skip")
			}
			if len(State.GetCode(addr)) == 0 {
				t.Fatal("the contract is not deployed")
			}
			if registered(addr) {
				t.Fatal("registered")
			}
			ok2, addr2, root2 := ivApplyFresh(t, sender, initCode)
			if !ok2 || addr2 != addr || root2 != root {
				t.Fatalf("two applications differ: %v %x %x / %v %x %x", ok, addr, root, ok2, addr2, root2)
			}
		})
	}

	t.Run("decimals 18 with trailing bytes, L = 64 with trailing bytes: registered", func(t *testing.T) {
		sender := evmTestSender(t)
		name := ivText(64)
		initCode := ivInitCode(ivRuntime(ivTokenCases(
			ivReturns(common.SelectorName, ivABIString(0x20, 64, name, 100)),
			ivReturns(common.SelectorDecimals, append(ivWord(18), 1, 2, 3)),
		)), true)
		ok, addr, root := ivApplyFresh(t, sender, initCode)
		if !ok || !registered(addr) {
			t.Fatalf("a well-formed token was not registered (block ok %v)", ok)
		}
		ti, _ := tokenOf(addr)
		if !bytes.Equal([]byte(ti.Name), name) || ti.Symbols != "SYM" || ti.Decimals != 18 {
			t.Fatalf("registered as %q %q %d", ti.Name, ti.Symbols, ti.Decimals)
		}
		_, _, root2 := ivApplyFresh(t, sender, initCode)
		if root2 != root {
			t.Fatal("two applications differ")
		}
	})
}

// O4: a token whose decimals() fails used to register with 0 decimals.
func TestFailedDecimalsNoLongerRegistersWithZero(t *testing.T) {
	sender := evmTestSender(t)
	initCode := ivInitCode(ivRuntime(ivTokenCases(ivReverts(common.SelectorDecimals))), true)
	ok, addr, _ := ivApplyFresh(t, sender, initCode)
	if !ok {
		t.Fatal("the block is invalid")
	}
	if registered(addr) {
		t.Fatal("a token whose decimals() reverts was registered")
	}
}

// C7, recon H3: a balance view that CALLs a precompile (creating its account)
// leaves nothing behind - a skipped order leaves the state root unchanged.
func TestImplicitViewLeavesNoState(t *testing.T) {
	sender := evmTestSender(t)
	account.DexAccounts.AllDexAccounts = map[[common.AddressLength]byte]account.DexAccount{}
	token := ivDeploy(t, sender, ivRuntime(ivTokenCases(ivRuns(common.SelectorBalanceOf, callPriceOracle))), 1)
	StateMutex.Lock()
	State.RegisterNewToken(token, "T", "T", 8, 0)
	State.ResetTransient()
	StateMutex.Unlock()

	storeTipBlock(t, 10) // so that the old tip-reading balance view ran too
	before, err := ComputeStateRoot(10)
	if err != nil {
		t.Fatal(err)
	}
	order := dexBuyOrder(sender, token) // empty pool: skipped after the first balance view
	ivPool(t, &order)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 11}}, TransactionsHashes: []common.Hash{order.Hash}}
	if ok, _, _, _, _ := EvaluateSCForBlock(bl); !ok {
		t.Fatal("the block is invalid; the order is skipped")
	}
	after, err := ComputeStateRoot(10)
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatal("a skipped DEX order's balance view changed the state root")
	}

	// The view itself, directly.
	if _, _, err := implicitView(token, append(append([]byte{}, common.SelectorBalanceOf...), addressArg(sender)...), bl); err != nil {
		t.Fatal(err)
	}
	if again, _ := ComputeStateRoot(10); again != before {
		t.Fatal("an implicit view changed the state root")
	}
}

// The deploy runs on the declared gas less the view reserve.
func TestDeployRunsOnDeclaredMinusReserve(t *testing.T) {
	sender := evmTestSender(t)
	runtime := ivRuntime(ivTokenCases())
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 11}}}

	// G: what the constructor needs, measured on the same code without the
	// token trailer (no reserve; the trailer is never executed).
	const budget = 5_000_000
	_, _, _, left, err := EvaluateSC(evmDeployTx(sender, ivInitCode(runtime, false), budget, 1), bl)
	if err != nil {
		t.Fatal(err)
	}
	g := int64(budget) - int64(left)

	initCode := ivInitCode(runtime, true)
	reserve := common.TokenViewsPerDeploy * common.ImplicitViewGas
	if tx := evmDeployTx(sender, initCode, 0, 2); tx.ImplicitViewReserve() != reserve {
		t.Fatalf("reserve = %d", tx.ImplicitViewReserve())
	}
	// EvaluateSC charges no intrinsic gas inside the EVM (the floor is the
	// fee's): intrinsic = 0 here.
	if _, _, _, _, err := EvaluateSC(evmDeployTx(sender, initCode, g+reserve, 2), bl); err != nil {
		t.Fatalf("declaring G + reserve failed: %v", err)
	}
	if _, _, _, _, err := EvaluateSC(evmDeployTx(sender, initCode, g+reserve-1, 3), bl); !errors.Is(err, vm.ErrOutOfGas) &&
		!errors.Is(err, vm.ErrCodeStoreOutOfGas) {
		t.Fatalf("declaring G + reserve - 1 gave %v, want out of gas", err)
	}
	// Below the reserve, the budget saturates at 0.
	if _, _, _, _, err := EvaluateSC(evmDeployTx(sender, initCode, reserve-1, 4), bl); err == nil {
		t.Fatal("a deploy declaring less than its reserve ran")
	}
}

// The balance views run in the block being applied: its number and time, the
// parent's price; no block is read from the database (the tip is absent).
func TestBalanceViewSeesAppliedBlock(t *testing.T) {
	sender := evmTestSender(t)
	saved := common.GetHeight()
	common.SetHeight(10) // no block 10 stored
	t.Cleanup(func() { common.SetHeight(saved) })

	parent := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}, PriceOracle: 777}}
	child := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 11}, BlockTimeStamp: 1_700_000_123, PriceOracle: 999}}
	bl := child.withContractPrice(parent)

	for i, c := range []struct {
		name string
		code []byte
		want int64
	}{
		{"NUMBER", returnWordOf(0x43), 11},
		{"TIMESTAMP", returnWordOf(0x42), 1_700_000_123},
		{"price", callPriceOracle, 777},
	} {
		token := ivDeploy(t, sender, ivRuntime(ivTokenCases(ivRuns(common.SelectorBalanceOf, c.code))), int64(i+1))
		got, err := GetBalance(token, sender, bl)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got != c.want {
			t.Fatalf("%s: the balance view saw %d, want %d", c.name, got, c.want)
		}
	}
}

// The DEX order passes its block to the balance views: a sell of exactly the
// block number of tokens is covered by a balanceOf returning NUMBER.
func TestDexOrderBalanceViewUsesItsBlock(t *testing.T) {
	sender := evmTestSender(t)
	saved := common.GetHeight()
	common.SetHeight(10) // no block 10 stored
	t.Cleanup(func() { common.SetHeight(saved) })
	token := ivDeploy(t, sender, ivRuntime(ivTokenCases(ivRuns(common.SelectorBalanceOf, returnWordOf(0x43)))), 1)
	StateMutex.Lock()
	State.RegisterNewToken(token, "T", "T", 0, 0)
	StateMutex.Unlock()
	account.DexAccounts.AllDexAccounts = map[[common.AddressLength]byte]account.DexAccount{
		token.ByteValue: {CoinPool: 1_000_000_000, TokenPool: 1_000_000_000, TokenAddress: token},
	}
	dex := common.GetDexAccountAddress()
	account.SetBalance(dex.ByteValue, 1_000_000_000)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 11}}}

	sell := func(amount int64) transactionsDefinition.Transaction {
		tx := dexBuyOrder(sender, token)
		tx.TxData.Recipient = common.GetDelegatedAccountAddress(512 + 4)
		tx.TxData.OptData = common.GetByteInt64(amount)
		return tx
	}
	if _, _, _, _, _, err := GenerateOptDataDEX(sell(11), 4, 0, bl); err != nil {
		t.Fatalf("a sell of 11 tokens with a balance of 11 (the block number) failed: %v", err)
	}
	_, _, _, _, _, err := GenerateOptDataDEX(sell(12), 4, 0, bl)
	if err == nil || !strings.Contains(err.Error(), "not enough tokens in account") {
		t.Fatalf("a sell of 12 tokens with a balance of 11: %v", err)
	}
}

// The template token's views (smartContracts/contract.sol) through
// implicitView: each must fit the cap; one above half of it is reported.
func TestTemplateViewCosts(t *testing.T) {
	sender := evmTestSender(t)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 11}}}
	tx := evmDeployTx(sender, loadContractBin(t), 5_000_000, 1)
	_, _, token, _, err := EvaluateSC(tx, bl)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	mint := append(append(common.Hex2Bytes("6b386df6"), addressArg(sender)...), int64Arg(1_000)...)
	call := transactionsDefinition.Transaction{
		TxParam:  transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, Nonce: 2},
		TxData:   transactionsDefinition.TxData{Recipient: token, OptData: mint},
		GasPrice: 1, GasUsage: 1_000_000, Height: 10,
	}
	if _, _, _, _, err := EvaluateSC(call, bl); err != nil {
		t.Fatalf("mint: %v", err)
	}
	views := []struct {
		name  string
		input []byte
	}{
		{"name", common.SelectorName},
		{"symbol", common.SelectorSymbol},
		{"decimals", common.SelectorDecimals},
		{"balanceOf", append(append([]byte{}, common.SelectorBalanceOf...), addressArg(sender)...)},
		{"balances", append(common.Hex2Bytes("27e235e3"), addressArg(sender)...)},
		{"minter", common.Hex2Bytes("07546172")},
	}
	for _, v := range views {
		ret, used, err := implicitView(token, v.input, bl)
		if err != nil {
			t.Fatalf("%s: %v", v.name, err)
		}
		t.Logf("template view %s: %d gas", v.name, used)
		if used > uint64(common.ImplicitViewGas) {
			t.Errorf("%s used %d gas, above ImplicitViewGas %d", v.name, used, common.ImplicitViewGas)
		}
		if used > uint64(common.ImplicitViewGas)/2 {
			t.Logf("REPORT: template view %s costs %d gas, above half of ImplicitViewGas", v.name, used)
		}
		if v.name == "name" {
			if text, ok := common.TokenTextFromABI(ret); !ok || string(text) != "WONABRU TOKEN" {
				t.Errorf("template name() decodes to %q, %v", text, ok)
			}
		}
		if v.name == "symbol" {
			if text, ok := common.TokenTextFromABI(ret); !ok || string(text) != "WNB" {
				t.Errorf("template symbol() decodes to %q, %v", text, ok)
			}
		}
	}
}

// The template registers through block application with its real name.
func TestTemplateTokenRegisters(t *testing.T) {
	sender := evmTestSender(t)
	ok, addr, _ := ivApplyFresh(t, sender, loadContractBin(t))
	if !ok || !registered(addr) {
		t.Fatalf("the template token is not registered (block ok %v)", ok)
	}
	ti, _ := tokenOf(addr)
	if ti.Name != "WONABRU TOKEN" || ti.Symbols != "WNB" || ti.Decimals != 2 {
		t.Fatalf("registered as %q %q %d", ti.Name, ti.Symbols, ti.Decimals)
	}
}

// Verify refuses a declaration under the new floor: a DEX order declaring the
// old 241,600 and a token-shaped deploy declaring its old floor. Both verify
// at the new floor, so the refusal is the reserve's.
func TestGasFloorsWithReserveVerify(t *testing.T) {
	k := registeredStageBKey(t)
	fund(k.addr)
	dex := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: 1},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(512 + 3), OptData: append(common.GetByteInt64(1000), make([]byte, 8)...)},
		Height:  common.GetHeight(), GasPrice: 1,
	}
	dex.ContractAddress.ByteValue[19] = 0xA1
	deploy := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: 2},
		TxData:  transactionsDefinition.TxData{Recipient: common.EmptyAddress(), OptData: ivInitCode(ivRuntime(ivTokenCases()), true)},
		Height:  common.GetHeight(), GasPrice: 1,
	}
	oldDeployFloor := deploy.MinGasUsage() - common.TokenViewsPerDeploy*common.ImplicitViewGas
	for _, c := range []struct {
		name     string
		tx       transactionsDefinition.Transaction
		oldFloor int64
	}{
		{"DEX order", dex, 241_600},
		{"token-shaped deploy", deploy, oldDeployFloor},
	} {
		at := c.tx
		at.GasUsage = at.MinGasUsage()
		k.sign(t, &at)
		if !verifyNow(at) {
			t.Fatalf("%s at the new floor does not verify", c.name)
		}
		old := c.tx
		old.GasUsage = c.oldFloor
		k.sign(t, &old)
		if verifyNow(old) {
			t.Fatalf("%s declaring its old floor %d verifies", c.name, c.oldFloor)
		}
	}
}
