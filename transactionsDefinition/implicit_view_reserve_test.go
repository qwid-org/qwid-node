package transactionsDefinition

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func tokenSelectorList() [][]byte {
	return [][]byte{common.SelectorName, common.SelectorSymbol, common.SelectorDecimals,
		common.SelectorBalanceOf, common.SelectorTransfer}
}

// tokenShapedCode is initcode carrying the given selectors between filler.
func tokenShapedCode(selectors [][]byte) []byte {
	code := []byte{0x60, 0x80, 0x60, 0x40}
	for _, s := range selectors {
		code = append(code, 0x63)
		code = append(code, s...)
		code = append(code, 0x14, 0x5b)
	}
	return code
}

func TestTokenShaped(t *testing.T) {
	all := tokenSelectorList()
	if !TokenShaped(tokenShapedCode(all)) {
		t.Fatal("OptData with all five selectors is not token-shaped")
	}
	// Order and position do not matter.
	rev := [][]byte{all[4], all[3], all[2], all[1], all[0]}
	if !TokenShaped(append(make([]byte, 1000), tokenShapedCode(rev)...)) {
		t.Fatal("selectors in another order, after filler, are not token-shaped")
	}
	for i := range all {
		var subset [][]byte
		subset = append(subset, all[:i]...)
		subset = append(subset, all[i+1:]...)
		if TokenShaped(tokenShapedCode(subset)) {
			t.Fatalf("OptData missing selector %x is token-shaped", all[i])
		}
	}
	if TokenShaped(nil) {
		t.Fatal("empty OptData is token-shaped")
	}
}

func TestImplicitViewReserve(t *testing.T) {
	contract, _ := common.BytesToAddress(append(make([]byte, 18), 0xC0, 0xDE))
	code := tokenShapedCode(tokenSelectorList())
	cases := []struct {
		name string
		tx   Transaction
		want int64
	}{
		{"DEX order", Transaction{TxData: TxData{Recipient: common.GetDelegatedAccountAddress(512 + 3), OptData: make([]byte, 16)}}, 100_000},
		{"token-shaped deploy", Transaction{TxData: TxData{Recipient: common.EmptyAddress(), OptData: code}}, 150_000},
		{"token-shaped bytes to a contract", Transaction{TxData: TxData{Recipient: contract, OptData: code}}, 0},
		{"plain deploy", Transaction{TxData: TxData{Recipient: common.EmptyAddress(), OptData: []byte{0x60, 0x00}}}, 0},
		{"plain transfer", Transaction{TxData: TxData{Recipient: contract, Amount: 5}}, 0},
		{"staking", Transaction{TxData: TxData{Recipient: common.GetDelegatedAccountAddress(3), Amount: 5}}, 0},
	}
	for _, c := range cases {
		if got := c.tx.ImplicitViewReserve(); got != c.want {
			t.Errorf("%s: reserve = %d, want %d", c.name, got, c.want)
		}
	}
	if common.DexViewsPerOrder*common.ImplicitViewGas != 100_000 ||
		common.TokenViewsPerDeploy*common.ImplicitViewGas != 150_000 {
		t.Fatal("the reserve constants changed")
	}
}

// The reserve is part of the floor and of the estimate (the headroom
// multiplies the EVM part only). Verify against the floor is pinned with
// signed transactions in blocks (TestGasFloorsWithReserveVerify).
func TestGasFloorsWithReserve(t *testing.T) {
	dex := Transaction{TxData: TxData{Recipient: common.GetDelegatedAccountAddress(512 + 3), OptData: make([]byte, 16)}}
	if dex.MinGasUsage() != 341_600 {
		t.Fatalf("DEX order floor = %d, want 341,600", dex.MinGasUsage())
	}
	if dex.GasUsageEstimate() != 341_600 {
		t.Fatalf("DEX order estimate = %d, want 341,600", dex.GasUsageEstimate())
	}

	code := tokenShapedCode(tokenSelectorList())
	deploy := Transaction{TxData: TxData{Recipient: common.EmptyAddress(), OptData: code}}
	floor := deploy.MinGasUsage()
	// Plus EIP-3860's initcode word gas, 2 per 32-byte word (stage 3E).
	if floor != 30_000+int64(len(code))*100+2*((int64(len(code))+31)/32)+150_000 {
		t.Fatalf("token-shaped deploy floor = %d", floor)
	}
	if want := 150_000 + common.EVMGasEstimateHeadroom*(floor-150_000); deploy.GasUsageEstimate() != want {
		t.Fatalf("token-shaped deploy estimate = %d, want %d", deploy.GasUsageEstimate(), want)
	}
	big := Transaction{TxData: TxData{Recipient: common.EmptyAddress(), OptData: append(make([]byte, 20_000), code...)}}
	if big.GasUsageEstimate() != common.MaxGasUsage {
		t.Fatalf("estimate above the cap = %d, want MaxGasUsage", big.GasUsageEstimate())
	}

	// A plain deploy: no reserve, its floor carries the word gas (3 words).
	plain := Transaction{TxData: TxData{Recipient: common.EmptyAddress(), OptData: make([]byte, 68)}}
	if plain.MinGasUsage() != 30_000+68*100+2*3 || plain.GasUsageEstimate() != 10*(30_000+68*100+2*3) {
		t.Fatalf("plain deploy: floor %d, estimate %d", plain.MinGasUsage(), plain.GasUsageEstimate())
	}
}
