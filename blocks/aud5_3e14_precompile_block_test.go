package blocks

import (
	"bytes"
	"testing"

	gethcrypto "github.com/ethereum/go-ethereum/crypto"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 3E task 14 (design section 14): ECRECOVER (0x01) fails for every
// input. A failing precompile is an EVM execution failure: a transaction
// reaching it - through an inner call or as its recipient - is included,
// pays its fee and never fails the block; the producer, the block check and
// application agree.

// validEcrecoverInput is an Ethereum ecrecover input (hash, v, r, s) whose
// signature is valid under secp256k1.
func validEcrecoverInput(t *testing.T) []byte {
	t.Helper()
	key, err := gethcrypto.ToECDSA(common.LeftPadBytes([]byte{0x14}, 32))
	if err != nil {
		t.Fatal(err)
	}
	hash := gethcrypto.Keccak256([]byte("QWID stage 3E task 14"))
	sig, err := gethcrypto.Sign(hash, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gethcrypto.Ecrecover(hash, sig); err != nil {
		t.Fatalf("the signature does not recover: %v", err)
	}
	in := append([]byte{}, hash...)
	in = append(in, common.LeftPadBytes([]byte{sig[64] + 27}, 32)...)
	return append(in, sig[:64]...)
}

// ecrecoverFlagRuntime STATICCALLs 0x01 with its calldata and 10,000 gas and
// returns the success flag and RETURNDATASIZE (two words).
var ecrecoverFlagRuntime = []byte{
	0x36, 0x60, 0x00, 0x60, 0x00, 0x37, // CALLDATACOPY(0, 0, CALLDATASIZE)
	0x60, 0x20, 0x60, 0x80, 0x36, 0x60, 0x00, 0x60, 0x01, 0x61, 0x27, 0x10, 0xfa, // STATICCALL(10000, 1, 0, CALLDATASIZE, 128, 32)
	0x60, 0x00, 0x52, // mem[0] = flag
	0x3d, 0x60, 0x20, 0x52, // mem[32] = RETURNDATASIZE
	0x60, 0x40, 0x60, 0x00, 0xf3, // RETURN(0, 64)
}

func TestEcrecoverInBlock(t *testing.T) {
	defer account.TakeWriterForTest()()

	k := registeredStageBKey(t)
	InitStateDB()
	fund(k.addr)
	in := validEcrecoverInput(t)

	deployBlock := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}
	_, _, caller, _, err := EvaluateSC(evmDeployTx(k.addr, deployRuntime(ecrecoverFlagRuntime), 1_000_000, 1), deployBlock)
	if err != nil {
		t.Fatalf("deploying the calling contract: %v", err)
	}
	signed := func(to common.Address, nonce int64) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
			TxData:  transactionsDefinition.TxData{Recipient: to, OptData: in},
			Height:  common.GetHeight(), GasPrice: 1,
		}
		tx.GasUsage = tx.GasUsageEstimate()
		k.sign(t, &tx)
		return tx
	}
	inner := signed(caller, 2)
	top := signed(common.BytesToVMAddress([]byte{1}), 3)
	for _, tx := range []transactionsDefinition.Transaction{inner, top} {
		if !verifyNow(tx) {
			t.Fatalf("transaction to %x does not verify (pool admission)", tx.TxData.Recipient.GetBytes())
		}
	}
	freshMainPool(t, inner, top)
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{inner, top}, common.GetHeight()+1); len(kept) != 2 {
		t.Fatalf("the producer filter kept %d of the 2 transactions", len(kept))
	}

	last := parentAt(t, common.GetHeight())
	bl := childOf(last, pooled(t, inner, top)...)
	_, checkFee, err := CheckBlockTransfers(bl, last, nil, true, NoAttestationSettlement(last))
	if err != nil {
		t.Fatalf("the block check refused the block: %v", err)
	}
	_, applyFee, err := CheckBlockTransfers(bl, last, nil, false, NoAttestationSettlement(last))
	if err != nil {
		t.Fatalf("the application pass refused the block: %v", err)
	}
	if checkFee != applyFee || applyFee <= 0 {
		t.Fatalf("fees: check %d, application %d", checkFee, applyFee)
	}
	// Application charges each transaction through ProcessTransaction.
	before := account.GetBalance(k.addr.ByteValue)
	var fees int64
	for _, tx := range []transactionsDefinition.Transaction{inner, top} {
		fee, err := tx.CalcFee()
		if err != nil {
			t.Fatal(err)
		}
		fees += fee
		if err := ProcessTransaction(tx, bl.GetHeader().Height, bl.GetBlockTimeStamp()); err != nil {
			t.Fatalf("applying the transaction to %x: %v", tx.TxData.Recipient.GetBytes(), err)
		}
	}
	if fees != applyFee {
		t.Fatalf("the transactions' fees are %d, the block's %d", fees, applyFee)
	}
	if paid := before - account.GetBalance(k.addr.ByteValue); paid != applyFee {
		t.Fatalf("the sender paid %d, the block's fees are %d", paid, applyFee)
	}

	ok, _, _, _, rets := EvaluateSCForBlock(bl)
	if !ok {
		t.Fatal("a block whose transactions reach ecrecover failed")
	}
	ret, found := rets[[common.HashLength]byte(inner.Hash)]
	if !found {
		t.Fatal("the contract that checks ecrecover's flag failed as a transaction")
	}
	if !bytes.Equal(ret, make([]byte, 64)) {
		t.Fatalf("the contract saw (flag, RETURNDATASIZE) = %x, want both 0", ret)
	}
	if _, found := rets[[common.HashLength]byte(top.Hash)]; found {
		t.Fatal("a top-level transaction to ecrecover succeeded")
	}
	if after := account.GetBalance(k.addr.ByteValue); after != before-applyFee {
		t.Fatalf("execution moved %d base units of the sender", before-applyFee-after)
	}
}
