package blocks

// Lock-in tests for remediations that live in this package, plus a target test
// for the still-open within-block gas-overflow aspect of QWID-2026-38.
// See SECURITY_AUDIT_2026-09-05.md.

import (
	"github.com/qwid-org/qwid-node/account"
	"math"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func gasSpecTx(t *testing.T, recipient common.Address, gasUsage, gasPrice int64, opt []byte) transactionsDefinition.Transaction {
	t.Helper()
	sigBytes := make([]byte, common.SignatureLength()+1)
	sig, _ := common.GetSignatureFromBytes(sigBytes, common.EmptyAddress())
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{
			ChainID: common.GetChainID(), Sender: testAddress(9), SendingTime: 1, Nonce: 1,
		},
		TxData:    transactionsDefinition.TxData{Recipient: recipient, Amount: 1, OptData: opt},
		Height:    5, // non-zero so it is not treated as a genesis tx
		GasPrice:  gasPrice,
		GasUsage:  gasUsage,
		Signature: sig,
	}
	_ = tx.CalcHashAndSet()
	return tx
}

// QWID-2026-11 (lock-in): a plain transaction declaring gas above the protocol
// maximum must be refused at Verify, before it can reach the EVM. The gas
// bound sits ahead of signature verification, so no registered key is needed.
func TestQWID11_VerifyRejectsGasAboveMaximum(t *testing.T) {
	logger.InitLogger()
	over := gasSpecTx(t, testAddress(2), common.MaxGasUsage+1, 1, nil)
	if over.Verify(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2()) {
		t.Fatal("a transaction with GasUsage > MaxGasUsage passed Verify — the block gas limit " +
			"is not an effective admission bound (QWID-2026-11)")
	}
	overPrice := gasSpecTx(t, testAddress(2), 30000, common.MaxGasPrice+1, nil)
	if overPrice.Verify(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2()) {
		t.Fatal("a transaction with GasPrice > MaxGasPrice passed Verify (QWID-2026-11)")
	}
}

// QWID-2026-13 (lock-in): a DEX-routed transaction whose OptData is not exactly
// 8 bytes must produce an error, never the pre-fix GetInt64FromByte panic.
func TestQWID13_ShortDexOptDataIsErrorNotPanic(t *testing.T) {
	logger.InitLogger()
	for _, n := range []int{0, 1, 7, 9, 16} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("GenerateOptDataDEX panicked on %d-byte OptData (%v) — one signed tx to a "+
						"DEX delegated account would halt every validator (QWID-2026-13)", n, r)
				}
			}()
			tx := gasSpecTx(t, testAddress(3), 30000, 1, make([]byte, n))
			if _, _, _, _, _, err := GenerateOptDataDEX(tx, 3, 0, Block{}); err == nil {
				t.Fatalf("GenerateOptDataDEX accepted %d-byte OptData; exactly 8 required", n)
			}
		}()
	}
}

// QWID-2026-35: a block whose transaction-hash list repeats a hash, or exceeds
// the per-block maximum, must be rejected by validation — otherwise a producer
// re-executes a victim's transfer N times on every validator.
func TestQWID35_DuplicateAndOvercountBlockTxHashesRejected(t *testing.T) {
	var h1, h2 common.Hash
	h1[0], h2[0] = 0x01, 0x02

	if err := validateBlockTxHashes([]common.Hash{h1, h2}); err != nil {
		t.Fatalf("a valid distinct-hash list was rejected: %v", err)
	}
	if err := validateBlockTxHashes([]common.Hash{h1, h2, h1}); err == nil {
		t.Fatal("a block repeating a transaction hash was accepted — the producer can re-execute " +
			"a victim's transfer N times (QWID-2026-35)")
	}
	over := make([]common.Hash, int(common.MaxTransactionsPerBlock)+1)
	for i := range over {
		over[i][0] = byte(i)
		over[i][1] = byte(i >> 8)
		over[i][2] = byte(i >> 16)
	}
	if err := validateBlockTxHashes(over); err == nil {
		t.Fatal("a block exceeding MaxTransactionsPerBlock was accepted (QWID-2026-35)")
	}
}

// QWID-2026-38: the block gas cap must not (a) be defeated by an exempt
// transaction declaring huge gas that overflows the cumulative counter, nor
// (b) reject a normal-sized full block. This exercises the per-transaction
// bound the block loop applies to every addend regardless of exemption.
func TestQWID38_BlockGasSumIsOverflowSafe(t *testing.T) {
	for _, gas := range []int64{common.MaxGasUsage + 1, math.MaxInt64} {
		total, err := addBlockGas(30000, gas, 10, common.Hash{})
		if err == nil || total != 30000 {
			t.Fatalf("gas %d changed the total to %d: %v", gas, total, err)
		}
	}
}

// LEDGER-20: the same bound through the block checker. A block carrying one
// transaction that declares more than MaxGasUsage is refused whatever the
// rest of the block; one declaring exactly MaxGasUsage passes. The verifier
// refuses the oversized transaction first (QWID-2026-11) and the block loop's
// addBlockGas bounds it again, so this fails only when both bounds are gone.
func TestOversizedGasTransactionRefusedByBlockCheck(t *testing.T) {
	k := registeredStageBKey(t)
	fund(k.addr)
	withFreshHeldPools(t)
	last := parentAt(t, 99)
	withGas := func(gas, nonce int64) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
			TxData:  transactionsDefinition.TxData{Recipient: testAddress(0x71), Amount: 1},
			Height:  99, GasPrice: 1, GasUsage: gas,
		}
		k.sign(t, &tx)
		return tx
	}
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, withGas(common.MaxGasUsage, 1))...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("a transaction declaring exactly MaxGasUsage was refused: %v", err)
	}
	for i, gas := range []int64{common.MaxGasUsage + 1, math.MaxInt64} {
		blk := childOf(last, pooled(t, withGas(gas, int64(2+i)))...)
		if _, _, err := CheckBlockTransfers(blk, last, nil, true, NoAttestationSettlement(last)); err == nil {
			t.Fatalf("a block carrying a transaction that declares gas %d passed the block check", gas)
		}
	}
}

// An impossible pool cannot mint or burn a provider's shares.
func TestQWID24_DexRebalanceArithmeticIsSafe(t *testing.T) {
	for _, p := range []account.Pool{{CoinPool: 1, TotalShares: 1001}, {TokenPool: 1, TotalShares: 1001}} {
		if _, _, ok := burnShares(1, p); ok {
			t.Fatal("burn on an empty pool side")
		}
		if _, _, _, _, ok := mintShares(math.MaxInt64, 1, p); ok {
			t.Fatal("mint on an empty pool side")
		}
	}
}
