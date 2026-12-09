package transactionsDefinition

import (
	"github.com/qwid-org/qwid-node/wallet"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/params"
)

// Stage 3E task 8 (EIP-3860 at the transaction level): a deployment's
// initcode (OptData) is at most params.MaxInitCodeSize bytes, and its floor
// carries params.InitCodeWordGas per 32-byte word.

func deployOf(n int) Transaction {
	return Transaction{TxData: TxData{Recipient: common.EmptyAddress(), OptData: make([]byte, n)}}
}

func TestIsContractDeployment(t *testing.T) {
	contract, _ := common.BytesToAddress(append(make([]byte, 18), 0xC0, 0xDE))
	for _, c := range []struct {
		name string
		tx   Transaction
		want bool
	}{
		{"deployment", deployOf(1), true},
		{"empty recipient, no code", deployOf(0), false},
		{"contract call", Transaction{TxData: TxData{Recipient: contract, OptData: []byte{1}}}, false},
	} {
		if got := IsContractDeployment(c.tx); got != c.want {
			t.Errorf("%s: IsContractDeployment = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestInitCodeSizeRefusal(t *testing.T) {
	if err := InitCodeSizeRefusal(deployOf(params.MaxInitCodeSize)); err != nil {
		t.Fatalf("a deployment of exactly %d bytes is refused: %v", params.MaxInitCodeSize, err)
	}
	if err := InitCodeSizeRefusal(deployOf(params.MaxInitCodeSize + 1)); err == nil {
		t.Fatalf("a deployment of %d bytes is not refused", params.MaxInitCodeSize+1)
	}
	// Only a deployment's OptData is initcode: a contract call's input is not.
	contract, _ := common.BytesToAddress(append(make([]byte, 18), 0xC0, 0xDE))
	call := Transaction{TxData: TxData{Recipient: contract, OptData: make([]byte, params.MaxInitCodeSize+1)}}
	if err := InitCodeSizeRefusal(call); err != nil {
		t.Fatalf("a contract call with long input is refused as initcode: %v", err)
	}
}

func TestDeploymentFloorCarriesInitCodeWordGas(t *testing.T) {
	for _, c := range []struct{ n, words int64 }{{1, 1}, {32, 1}, {33, 2}, {params.MaxInitCodeSize, 1536}} {
		d := deployOf(int(c.n))
		if want := 30_000 + c.n*100 + 2*c.words; d.MinGasUsage() != want {
			t.Errorf("deployment of %d bytes: floor %d, want %d", c.n, d.MinGasUsage(), want)
		}
		// Wallets declare the estimate: it covers the floor.
		if d.GasUsageEstimate() < d.MinGasUsage() {
			t.Errorf("deployment of %d bytes: estimate %d below the floor %d", c.n, d.GasUsageEstimate(), d.MinGasUsage())
		}
	}
	// Not a deployment: no word gas.
	contract, _ := common.BytesToAddress(append(make([]byte, 18), 0xC0, 0xDE))
	call := Transaction{TxData: TxData{Recipient: contract, OptData: make([]byte, 33)}}
	if call.MinGasUsage() != 30_000+33*100 {
		t.Fatalf("contract call floor = %d", call.MinGasUsage())
	}

	// A token-shaped deployment: floor = size gas + word gas + reserve, and
	// the estimate multiplies only the part without the reserve.
	code := tokenShapedCode(tokenSelectorList())
	tok := Transaction{TxData: TxData{Recipient: common.EmptyAddress(), OptData: code}}
	words := (int64(len(code)) + 31) / 32
	reserve := tok.ImplicitViewReserve()
	if reserve != 150_000 {
		t.Fatalf("token-shaped reserve %d", reserve)
	}
	if want := 30_000 + int64(len(code))*100 + 2*words + reserve; tok.MinGasUsage() != want {
		t.Fatalf("token-shaped floor %d, want %d", tok.MinGasUsage(), want)
	}
	est := tok.GasUsageEstimate()
	if want := reserve + common.EVMGasEstimateHeadroom*(tok.MinGasUsage()-reserve); est != want {
		t.Fatalf("token-shaped estimate %d, want %d", est, want)
	}
	// The constructor runs on the declaration less the reserve: at the
	// estimate that is at least the floor's EVM part (word gas included).
	if est-reserve < tok.MinGasUsage()-reserve {
		t.Fatal("the constructor budget at the estimate is below the floor's EVM part")
	}
}

func TestWalletMirrorsInitCodeLimit(t *testing.T) {
	call := deployOf(params.MaxInitCodeSize + 1)
	call.TxData.Recipient.ByteValue[19] = 3
	for _, tx := range []Transaction{deployOf(params.MaxInitCodeSize), deployOf(params.MaxInitCodeSize + 1), call} {
		refusal := wallet.SendRefusal(wallet.RegisteredKeys{AnyPrimary: true, AnySecondary: true}, false, false, false, nil, false, tx.WalletShape())
		want := InitCodeSizeRefusal(tx)
		if want == nil && refusal != "" || want != nil && refusal != want.Error() {
			t.Fatalf("wallet %q, node %v", refusal, want)
		}
	}
}
