package blocks

import (
	"math/big"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/oracles"
)

// Audit 2026-11-13 (F-CONS-02, proposal 1): contracts in a block read the
// price the PARENT established. The producer of a block decides whether the
// price updates in it (it may embed too little stake to establish one) and
// orders its transactions; reading the block's own price let it trade on a
// contract at a price it had just frozen.
func TestContractsReadTheParentsPrice(t *testing.T) {
	k := registeredStageBKey(t)
	InitStateDB()
	fund(k.addr)
	// STATICCALL(gas, 0x100, 0, 0, 0, 32); SSTORE(0, MLOAD(0))
	recorder := []byte{0x60, 0x20, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x61, 0x01, 0x00, 0x5a, 0xfa, 0x50,
		0x60, 0x00, 0x51, 0x60, 0x00, 0x55, 0x00}
	_, _, addr, _, err := EvaluateSC(evmDeployTx(k.addr, deployRuntime(recorder), 200000, 1),
		Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}})
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	call := evmDeployTx(k.addr, []byte{1}, 200000, 2)
	call.TxData.Recipient = addr
	call.Height = 99
	k.sign(t, &call)
	parent := parentAt(t, 99)
	parent.BaseBlock.PriceOracle = 111
	blk := childOf(parent, pooled(t, call)...)
	blk.BaseBlock.PriceOracle = 222
	if !evaluateBlockContracts(&blk, parent) {
		t.Fatal("block execution failed")
	}
	StateMutex.RLock()
	got := new(big.Int).SetBytes(State.GetState(addr, common.Hash{}).GetBytes()).Int64()
	StateMutex.RUnlock()
	if got != 111 {
		t.Fatalf("a contract in the block read price %d; the parent established 111", got)
	}
}

func evaluateBlockContracts(bl *Block, parent Block) bool { return EvaluateSmartContracts(bl, parent) }

// Blocks from oracles.NoPriceFrom on carry no price; a contract reads its
// parent's, so it reads 0 one block later (smartContracts/oracleToken.sol,
// audit 2026-12-28 AUD-04).
func TestContractsReadNoPriceFromTheBlockAfterTheLastPricedOne(t *testing.T) {
	const old = int64(10_000_000)
	from := oracles.NoPriceFrom()
	for _, c := range []struct{ height, block, contract int64 }{
		{from - 1, old, old}, {from, 0, old}, {from + 1, 0, 0},
	} {
		price := func(h int64) int64 {
			p, err := oracles.BlockPrice(h, 1, nil, old)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
		k := registeredStageBKey(t)
		InitStateDB()
		fund(k.addr)
		// STATICCALL(gas, 0x100, 0, 0, 0, 32); SSTORE(0, MLOAD(0) + 1)
		recorder := []byte{0x60, 0x20, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x61, 0x01, 0x00, 0x5a, 0xfa, 0x50,
			0x60, 0x00, 0x51, 0x60, 0x01, 0x01, 0x60, 0x00, 0x55, 0x00}
		_, _, addr, _, err := EvaluateSC(evmDeployTx(k.addr, deployRuntime(recorder), 200000, 1),
			Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}})
		if err != nil {
			t.Fatalf("deploy: %v", err)
		}
		call := evmDeployTx(k.addr, []byte{1}, 200000, 2)
		call.TxData.Recipient = addr
		call.Height = c.height - 1
		k.sign(t, &call)
		parent := parentAt(t, c.height-1)
		parent.BaseBlock.PriceOracle = price(c.height - 1)
		blk := childOf(parent, pooled(t, call)...)
		blk.BaseBlock.PriceOracle = price(c.height)
		if !evaluateBlockContracts(&blk, parent) {
			t.Fatal("block execution failed")
		}
		StateMutex.RLock()
		got := new(big.Int).SetBytes(State.GetState(addr, common.Hash{}).GetBytes()).Int64() - 1
		StateMutex.RUnlock()
		if blk.BaseBlock.PriceOracle != c.block || got != c.contract {
			t.Fatalf("block %d carries %d and its contract read %d, want %d and %d", c.height, blk.BaseBlock.PriceOracle, got, c.block, c.contract)
		}
	}
}
