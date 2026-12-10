package transactionsPool

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// R4-NETWORK-01 (fix plan 06): fallbackTxOverheadBytes bounds every
// transaction's encoding but its signature body and the bytes MinGasUsage
// prices (OptData, the key). The largest such transaction - an approval
// hash, every optional TxData field, 255 multisig signers, a contract
// address, no OptData, no key - decodes and fits; a new field in the
// encoding fails here.
func TestFallbackCeilingCoversMaximalTransaction(t *testing.T) {
	addr := func(b byte) common.Address {
		var a common.Address
		for i := range a.ByteValue {
			a.ByteValue[i] = b
		}
		return a
	}
	signers := make([][common.AddressLength]byte, 255)
	for i := range signers {
		signers[i][0], signers[i][1] = 0x5A, byte(i)
	}
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: addr(1), SendingTime: 1, Nonce: 1,
			MultiSignTx: common.Hash{0xAB}},
		TxData: transactionsDefinition.TxData{Recipient: addr(2), Amount: 1, LockedAmount: 1, ReleasePerBlock: 1,
			DelegatedAccountForLocking: addr(3), EscrowTransactionsDelay: 1, MultiSignNumber: 255, MultiSignAddresses: signers},
		Height: 1, GasPrice: 1, GasUsage: 1,
		ContractAddress: addr(4),
	}
	tx.TxData.Pubkey.MainAddress = addr(5)
	longest := 0
	for _, s := range []int{common.SignatureLength(), common.SignatureLength2()} {
		sig, err := common.GetSignatureFromBytes(make([]byte, 1+s), tx.TxParam.Sender)
		if err != nil {
			t.Fatal(err)
		}
		tx.Signature = sig
		if err := tx.CalcHashAndSet(); err != nil {
			t.Fatal(err)
		}
		b := tx.GetBytes()
		if _, _, err := (&transactionsDefinition.Transaction{}).GetFromBytes(b); err != nil {
			t.Fatalf("the decoder refuses the maximal transaction: %v", err)
		}
		if bound := fallbackTxOverheadBytes + 1 + s; len(b) > bound {
			t.Fatalf("a transaction with a %d-byte signature encodes to %d bytes, above the fallback ceiling %d", s, len(b), bound)
		}
		longest = max(longest, len(b))
		t.Logf("signature %d bytes: maximal transaction %d bytes, ceiling %d", s, len(b), fallbackTxOverheadBytes+1+s)
	}
	// A block of the largest of them fits one payer's budget.
	if block := int(common.MaxTransactionsPerBlock) * longest; FallbackPayerBytes() < block {
		t.Fatalf("FallbackPayerBytes %d is below a block of %d maximal transactions (%d bytes)", FallbackPayerBytes(), common.MaxTransactionsPerBlock, block)
	}
}
