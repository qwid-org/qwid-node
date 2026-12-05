package transactionsDefinition

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Audit 2026-12-05 NETWORK-02: ClearUnsignedFields empties only what the
// transaction hash does not cover. A DEX order's ContractAddress is the token
// it trades and is signed (S3-02); it stays.
func TestClearUnsignedFieldsKeepsSignedContractAddress(t *testing.T) {
	var token, other common.Address
	token.ByteValue[0] = 0x7A
	other.ByteValue[common.AddressLength-1] = 0x7B // not a delegated account
	build := func(recipient common.Address) Transaction {
		tx := Transaction{
			TxParam:         TxParam{ChainID: common.GetChainID(), SendingTime: 1, Nonce: 3},
			TxData:          TxData{Recipient: recipient, Amount: 5},
			GasPrice:        1,
			GasUsage:        1000,
			ContractAddress: token,
		}
		if err := tx.CalcHashAndSet(); err != nil {
			t.Fatal(err)
		}
		tx.OutputLogs = bytes.Repeat([]byte{'x'}, 1024)
		return tx
	}

	dex := build(common.GetDelegatedAccountAddress(513))
	hash := dex.Hash
	dex.ClearUnsignedFields()
	if len(dex.OutputLogs) != 0 {
		t.Fatal("a DEX order kept its OutputLogs")
	}
	if dex.ContractAddress.ByteValue != token.ByteValue {
		t.Fatal("a DEX order lost its signed ContractAddress")
	}
	if dex.Hash != hash || !dex.HashMatchesBody() {
		t.Fatal("a DEX order no longer matches its hash after the clear")
	}

	plain := build(other)
	hash = plain.Hash
	plain.ClearUnsignedFields()
	if len(plain.OutputLogs) != 0 || plain.ContractAddress.ByteValue != ([common.AddressLength]byte{}) {
		t.Fatal("a non-DEX transaction kept an unsigned field")
	}
	if plain.Hash != hash || !plain.HashMatchesBody() {
		t.Fatal("a non-DEX transaction changed its hash after the clear")
	}
}
