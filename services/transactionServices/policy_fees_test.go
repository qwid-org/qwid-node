package transactionServices

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/testkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// GHSA-9mf4-xj55-c58m: an escrow account's transfer declaring gas nothing uses
// is not pooled; one at the highest gas price is.
func TestPolicyAccountFeeRefusedAtAdmission(t *testing.T) {
	sender := admitAddr(0x61)
	withAdmissionState(t, map[common.Address]int64{sender: 10_000_000 * 100_000_000})
	order := func(nonce, gas int64) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: nonce},
			TxData:  transactionsDefinition.TxData{Recipient: admitAddr(0x62), Amount: 1},
			Height:  common.GetHeight(), GasPrice: common.MaxGasPrice, GasUsage: gas,
		}
		_ = tx.CalcHashAndSet()
		return tx
	}
	if got := admitVerified(order(1, common.MaxGasUsage)); got != admitted {
		t.Fatalf("an ordinary account was answered %v", got)
	}
	acc := account.GetAccount(sender.ByteValue, 0)
	acc.TransactionDelay = 720
	account.SetAccountForTest(acc)
	if got := admitVerified(order(2, common.MaxGasUsage)); got != refusedPolicyFee {
		t.Fatalf("an escrow account's 13,700 QWD fee was answered %v", got)
	}
	if got := admitVerified(order(3, 30_000)); got != admitted {
		t.Fatalf("an escrow account's transfer at the highest price was answered %v", got)
	}
}

// GHSA-c2h2-72j8-w5rx: an escrow account's contract call is not pooled, and
// the answer says why; the same call from an ordinary account is.
func TestPolicyAccountContractCallRefusedAtAdmission(t *testing.T) {
	sender, contract := admitAddr(0x63), admitAddr(0x64)
	withAdmissionState(t, nil)
	blocks.InitStateDB()
	account.SetAccountForTest(account.Account{Address: sender.ByteValue, Balance: 1_000 * 100_000_000})
	blocks.State.SetCode(contract, []byte{0x00})
	call := func(nonce int64) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: nonce},
			TxData:  transactionsDefinition.TxData{Recipient: contract, Amount: 1, OptData: []byte{1, 2, 3, 4}},
			Height:  common.GetHeight(), GasPrice: 10, GasUsage: 90_000,
		}
		_ = tx.CalcHashAndSet()
		return tx
	}
	if got := admitVerified(call(1)); got != admitted {
		t.Fatalf("an ordinary account's call was answered %v", got)
	}
	acc := account.GetAccount(sender.ByteValue, 0)
	acc.TransactionDelay = 720
	account.SetAccountForTest(acc)
	x := call(2)
	if err := transactionsDefinition.ApplyHoldFee(&x, common.HoldFee(720)); err != nil {
		t.Fatal(err)
	}
	_ = x.CalcHashAndSet()
	got := admitVerified(x)
	if got != refusedPolicyCall || !strings.Contains(got.String(), "cannot call a contract") {
		t.Fatalf("an escrow account's call was answered %v", got)
	}
}

// GHSA-cx8j-22c5-582f: a registration replacing a key of an escrow account is
// not pooled, and the answer says what to do instead; the same from an ordinary
// account is.
func TestPolicyKeyReplacementRefusedAtAdmission(t *testing.T) {
	sender := admitAddr(0x65)
	withAdmissionState(t, map[common.Address]int64{sender: 1_000 * 100_000_000})
	newKey := func(fill byte) common.PubKey {
		b := make([]byte, common.PubKeyLength2())
		for i := range b {
			b[i] = fill
		}
		var pk common.PubKey
		if err := testkeys.Init(&pk, b, sender); err != nil {
			t.Fatal(err)
		}
		return pk
	}
	held := newKey(1)
	if err := blocks.StorePubKey(held); err != nil {
		t.Fatal(err)
	}
	if err := blocks.StorePubKeyInPatriciaTrie(held, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	replace := func(nonce int64) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: nonce},
			TxData:  transactionsDefinition.TxData{Pubkey: newKey(byte(nonce))},
			Height:  common.GetHeight(), GasPrice: 1,
		}
		tx.TxData.Recipient, tx.TxData.OptData = transactionsDefinition.VouchedRegistration(tx.TxData.Pubkey, make([]byte, 100))
		tx.GasUsage = tx.GasUsageEstimate()
		_ = tx.CalcHashAndSet()
		return tx
	}
	if got := admitVerified(replace(2)); got != admitted {
		t.Fatalf("an ordinary account was answered %v", got)
	}
	acc := account.GetAccount(sender.ByteValue, 0)
	acc.TransactionDelay = 720
	account.SetAccountForTest(acc)
	got := admitVerified(replace(3))
	if got != refusedPolicyKey || !strings.Contains(got.String(), "recovery phrase") {
		t.Fatalf("an escrow account was answered %v", got)
	}
}

// Delegated account 512 is no DEX operation: nothing would move, so nothing
// sent to it is pooled.
func TestAccount512RefusedAtAdmission(t *testing.T) {
	sender := admitAddr(0x65)
	withAdmissionState(t, map[common.Address]int64{sender: 1_000 * 100_000_000})
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: 1},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(512), Amount: 1},
		Height:  common.GetHeight(), GasPrice: 10, GasUsage: 30_000,
	}
	_ = tx.CalcHashAndSet()
	if got := admitVerified(tx); got != refusedUnusedAccount {
		t.Fatalf("answered %v", got)
	}
}
