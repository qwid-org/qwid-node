//go:build !windows

package core_test

import (
	"bytes"
	"encoding/hex"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/contracttool"
	"github.com/qwid-org/qwid-node/mobile/core"
	"github.com/qwid-org/qwid-node/params"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// nodeContractTx is a contract transaction as the node's front ends build it
// (cmd/website/handlers/token_handlers.go, cmd/webui/handlers/handlers.go),
// unhashed and unsigned.
func nodeContractTx(t *testing.T, nw *wallet.Wallet, recipient common.Address, data []byte, amount, gas, price, height, at, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	return transactionsDefinition.Transaction{
		TxData: transactionsDefinition.TxData{Recipient: recipient, Amount: amount, OptData: data,
			DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1)},
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: nw.MainAddress, SendingTime: at, Nonce: nonce},
		Height:  height, GasPrice: price, GasUsage: gas,
	}
}

// tokenCode is n bytes holding the node's five token selectors.
func tokenCode(n int) []byte {
	b := bytes.Join([][]byte{common.SelectorName, common.SelectorSymbol, common.SelectorDecimals, common.SelectorBalanceOf, common.SelectorTransfer}, nil)
	return append(b, make([]byte, n-len(b))...)
}

func tokenBin(t *testing.T) []byte {
	t.Helper()
	s, err := os.ReadFile("../../smartContracts/contract.bin")
	if err != nil {
		t.Fatal(err)
	}
	b, err := hex.DecodeString(strings.TrimSpace(string(s)))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestContractConstantsMatchNode(t *testing.T) {
	if core.MaxContractGas != common.MaxGasUsage || core.MaxInitCode != params.MaxInitCodeSize {
		t.Fatal("the most gas or the longest initcode differs from the node's")
	}
}

func TestContractGasMatchesNode(t *testing.T) {
	var contract common.Address
	contract.Init(bytes.Repeat([]byte{0xAB}, 20))
	// The last of the three lacks one selector: no reserve.
	datas := [][]byte{tokenBin(t), tokenCode(20), tokenCode(20)[:19]}
	// Around a word's end, the initcode limit and where 10x the floor passes
	// the most gas a transaction declares.
	for _, n := range []int{1, 31, 32, 33, 13390, 13391, 13392, 13399, 13400, 13401, 49151, 49152, 49153} {
		datas = append(datas, make([]byte, n))
		if n > 20 {
			datas = append(datas, tokenCode(n))
		}
	}
	capped, reserved := 0, 0
	for i, data := range datas {
		for _, deploy := range []bool{true, false} {
			to := contract
			if deploy {
				to = common.EmptyAddress()
			}
			tx := transactionsDefinition.Transaction{TxData: transactionsDefinition.TxData{Recipient: to, OptData: data}}
			if got, want := core.ContractMinGas(deploy, data), tx.MinGasUsage(); got != want {
				t.Errorf("data %d, %d bytes, deploy %v: floor %d, the node's %d", i, len(data), deploy, got, want)
			}
			if got, want := core.ContractGasEstimate(deploy, data), tx.GasUsageEstimate(); got != want {
				t.Errorf("data %d, %d bytes, deploy %v: estimate %d, the node's %d", i, len(data), deploy, got, want)
			}
			if core.ContractGasEstimate(deploy, data) == core.MaxContractGas {
				capped++
			}
			if tx.ImplicitViewReserve() > 0 {
				reserved++
			}
		}
	}
	if capped == 0 || reserved == 0 {
		t.Fatalf("not covered: %d capped, %d with the view reserve", capped, reserved)
	}
}

// The app shows this address, not the server's.
func TestDeployedAddressMatchesNode(t *testing.T) {
	common.SetChainTagForTest(t, testTag)
	w, err := core.OpenWallet(testNet(t, false), []byte(phrases[0]))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var sender common.Address
	a := w.Address()
	sender.Init(a[:])
	for _, nonce := range []int64{0, 1, 0x7f, 0x80, 0xff, 0x100, 0x8000, 1 << 40, math.MaxInt64} {
		for _, amount := range []int64{0, 1, 250000000} {
			tx, err := w.Deploy(tokenBin(t), amount, core.MaxContractGas, 10, 5000, 1797100000, nonce)
			if err != nil {
				t.Fatal(err)
			}
			if want := contracttool.DeployedAddress(sender, tokenBin(t), amount, nonce); tx.Contract != want.ByteValue {
				t.Errorf("nonce %d, amount %d: %x, the node's %x", nonce, amount, tx.Contract, want.ByteValue)
			}
		}
	}
	if tx, err := w.CallContract([20]byte(bytes.Repeat([]byte{7}, 20)), []byte{1}, 0, core.MaxContractGas, 10, 5000, 1797100000, 1); err != nil || tx.Contract != [20]byte{} {
		t.Fatalf("a call names a new contract: %v %v", tx, err)
	}
}

func TestContractTransactionsMatchNode(t *testing.T) {
	common.SetChainTagForTest(t, testTag)
	var contract common.Address
	contract.Init(rnd(t, 20))
	for _, paused := range []bool{false, true} {
		nw := nodeWallet(t, phrases[0])
		w, err := core.OpenWallet(testNet(t, paused), []byte(phrases[0]))
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		pub, pub2 := w.PublicKeys()
		if paused {
			pub = pub2
		}
		for _, deploy := range []bool{true, false} {
			to := contract
			if deploy {
				to = common.EmptyAddress()
			}
			for _, data := range [][]byte{{0}, tokenBin(t), rnd(t, core.MaxInitCode)} {
				for _, amount := range []int64{0, 250000000} {
					for _, gas := range []int64{core.ContractMinGas(deploy, data), core.ContractGasEstimate(deploy, data), 7654321, core.MaxContractGas} {
						const price, height, at, nonce = 10, 5000, 1797100000, 41
						want := nodeContractTx(t, nw, to, data, amount, gas, price, height, at, nonce)
						if err := want.CalcHashAndSet(); err != nil {
							t.Fatal(err)
						}
						if err := want.SignTx(nw, !paused); err != nil {
							t.Fatal(err)
						}
						var got *core.Tx
						if deploy {
							got, err = w.Deploy(data, amount, gas, price, height, at, nonce)
						} else {
							got, err = w.CallContract(addr20(to), data, amount, gas, price, height, at, nonce)
						}
						if err != nil {
							t.Fatalf("deploy %v, %d bytes, gas %d: %v", deploy, len(data), gas, err)
						}
						sameButSignature(t, got, want, pub, paused)
						// The node takes it for the contract transaction it is.
						dec, _, err := (&transactionsDefinition.Transaction{}).GetFromBytes(got.Bytes)
						if err != nil {
							t.Fatal(err)
						}
						if transactionsDefinition.IsContractDeployment(dec) != deploy {
							t.Fatalf("deploy %v: the node sees the other kind", deploy)
						}
						if err := transactionsDefinition.InitCodeSizeRefusal(dec); err != nil {
							t.Fatal(err)
						}
						if dec.GasUsage < dec.MinGasUsage() || dec.GasUsage > common.MaxGasUsage {
							t.Fatalf("gas %d is not in the node's range", dec.GasUsage)
						}
						if !bytes.Equal(dec.TxData.OptData, data) || dec.TxData.Amount != amount || dec.GetLockedAmount() != 0 || dec.HasPolicyFields() {
							t.Fatal("the node reads other data, amount, lock or policy")
						}
					}
				}
			}
		}
	}
}

func TestContractRefusals(t *testing.T) {
	w, err := core.OpenWallet(testNet(t, false), []byte(phrases[0]))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	contract := [20]byte{0xAB, 19: 1}
	data := []byte{1, 2, 3, 4}
	least := core.ContractMinGas(false, data)
	call := func(to [20]byte, data []byte, amount, gas, price int64) error {
		_, err := w.CallContract(to, data, amount, gas, price, 5, 1, 1)
		return err
	}
	deploy := func(data []byte, amount, gas int64) error {
		_, err := w.Deploy(data, amount, gas, 10, 5, 1, 1)
		return err
	}
	if err := call(contract, data, 0, least, 10); err != nil {
		t.Fatal(err)
	}
	for name, to := range map[string]common.Address{
		"zero address": common.EmptyAddress(), "bind": common.RecoveryBindAddress, "reveal": common.RecoveryRevealAddress,
		"commitment": common.RecoveryCommitAddress, "key register": common.KeyRegisterAddress,
		"staking account": common.GetDelegatedAccountAddress(1), "last staking account": common.GetDelegatedAccountAddress(255),
		"reward account": common.GetDelegatedAccountAddress(257), "last reward account": common.GetDelegatedAccountAddress(511),
		"DEX order": common.GetDelegatedAccountAddress(514), "DEX pool": common.GetDexAccountAddress(),
	} {
		if err := call(addr20(to), data, 0, least, 10); codeOf(err) != core.CodeRecipientReserved {
			t.Errorf("a call of the %s: %v", name, err)
		}
	}
	cancel := transactionsDefinition.CancellationOptData(common.Hash{1})
	const most = core.MaxContractGas
	for name, c := range map[string]struct {
		err  error
		code core.Code
	}{
		"own address":              {call(w.Address(), data, 0, least, 10), core.CodeRecipientReserved},
		"no calldata":              {call(contract, nil, 5, most, 10), core.CodeTxField},
		"no initcode":              {deploy(nil, 0, most), core.CodeTxField},
		"cancellation as calldata": {call(contract, cancel, 0, most, 10), core.CodeTxField},
		"cancellation as initcode": {deploy(cancel, 0, most), core.CodeTxField},
		"initcode too long":        {deploy(make([]byte, core.MaxInitCode+1), 0, most), core.CodeTxField},
		"calldata too long":        {call(contract, make([]byte, 136701), 0, most, 10), core.CodeTxField},
		"no gas":                   {call(contract, data, 0, 0, 10), core.CodeTxField},
		"negative gas":             {call(contract, data, 0, -1, 10), core.CodeTxField},
		"gas below the floor":      {call(contract, data, 0, least-1, 10), core.CodeTxField},
		"gas above the maximum":    {call(contract, data, 0, most+1, 10), core.CodeTxField},
		"token without reserve":    {deploy(tokenCode(40), 0, core.ContractMinGas(true, make([]byte, 40))), core.CodeTxField},
		"negative amount":          {call(contract, data, -1, least, 10), core.CodeAmountRange},
		"negative deploy amount":   {deploy(data, -1, most), core.CodeAmountRange},
		"2^62":                     {call(contract, data, 1<<62, least, 10), core.CodeAmountRange},
		"gas price 0":              {call(contract, data, 0, least, 0), core.CodeGasPriceRange},
	} {
		if codeOf(c.err) != c.code {
			t.Errorf("%s: %v, want %s", name, c.err, c.code)
		}
	}
	w.Close()
	if err := call(contract, data, 0, least, 10); codeOf(err) != core.CodeWalletClosed {
		t.Error("a closed wallet:", err)
	}
}
