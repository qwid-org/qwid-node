package transactionsDefinition

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

func TestRequiredHoldFee(t *testing.T) {
	tx := Transaction{TxData: TxData{Recipient: common.EmptyAddress(), Amount: 5}}
	if RequiredHoldFee(tx, account.Account{}) != 0 {
		t.Fatal("an ordinary account's transfer owes a hold fee")
	}
	escrow := account.Account{TransactionDelay: common.MaxTransactionDelay / 2}
	if got := RequiredHoldFee(tx, escrow); got != common.HoldFee(common.MaxTransactionDelay/2) {
		t.Fatalf("escrow transfer owes %d", got)
	}
	ms := account.Account{MultiSignNumber: 2, MultiSignAddresses: make([][common.AddressLength]byte, 3)}
	if got := RequiredHoldFee(tx, ms); got != 4*common.HoldFee(common.MaxTransactionInMultiSigPool) {
		t.Fatalf("multisig transaction owes %d, want its slot and one per signer for the window", got)
	}
	approval := tx
	approval.TxParam.MultiSignTx = common.Hash{1}
	approval.TxData.Amount = 0
	if RequiredHoldFee(approval, account.Account{}) != 0 {
		t.Fatal("an approval owes a hold fee - its transaction paid for it")
	}
	staking := Transaction{TxData: TxData{Recipient: common.GetDelegatedAccountAddress(1), Amount: 5}}
	if RequiredHoldFee(staking, escrow) != 0 {
		t.Fatal("a staking transaction of an escrow account is not held")
	}
}

func TestApplyHoldFeeCoversTheMinimumPlusTheHold(t *testing.T) {
	for _, hold := range []int64{0, 10_000_000, common.HoldFee(common.MaxTransactionDelay), 50 * common.HeldTxFeePerWeek} {
		tx := Transaction{TxData: TxData{Recipient: common.EmptyAddress(), Amount: 5}, GasPrice: 3}
		tx.GasUsage = tx.GasUsageEstimate()
		if err := ApplyHoldFee(&tx, hold); err != nil {
			t.Fatalf("hold %d: %v", hold, err)
		}
		fee, _ := tx.CalcFee()
		if fee < tx.MinGasUsage()+hold || tx.GasPrice > common.MaxGasPrice || tx.GasUsage > common.MaxGasUsage {
			t.Fatalf("hold %d: fee %d price %d gas %d", hold, fee, tx.GasPrice, tx.GasUsage)
		}
		if hold == 0 && tx.GasPrice != 3 {
			t.Fatal("no hold changed the price")
		}
	}
}

// What wallets call with the node's ACCT answer for the sender.
func TestApplyHoldFeeFromAccountReply(t *testing.T) {
	var sender common.Address
	sender.ByteValue[0] = 0x21
	acc := account.Account{Address: sender.ByteValue, TransactionDelay: common.MaxTransactionDelay}
	tx := Transaction{TxParam: TxParam{Sender: sender}, TxData: TxData{Recipient: common.EmptyAddress(), Amount: 5}, GasPrice: 1}
	tx.GasUsage = tx.GasUsageEstimate()
	if err := ApplyHoldFeeFromAccount(&tx, acc.ReplyBytes()); err != nil {
		t.Fatal(err)
	}
	if !PaysHoldFee(tx, common.HeldTxFeePerWeek) {
		t.Fatal("the wallet's transaction from a week-delay escrow account does not pay for the week")
	}
	plain := Transaction{TxParam: TxParam{Sender: sender}, TxData: TxData{Recipient: common.EmptyAddress(), Amount: 5}, GasPrice: 1}
	plain.GasUsage = plain.GasUsageEstimate()
	other := account.Account{Address: sender.ByteValue}
	if err := ApplyHoldFeeFromAccount(&plain, other.ReplyBytes()); err != nil || plain.GasPrice != 1 {
		t.Fatal("an ordinary account's transaction was charged a hold fee")
	}
}

// Stage 2B: a wallet charges no hold fee for an opening (a commitment
// registration from an account without commitments) or a vouched
// registration, from an escrow or multisig account - the node holds neither.
// A commitment change from such an account still pays.
func TestWalletHoldFeeForOpeningsAndVouchedRegistrations(t *testing.T) {
	var sender common.Address
	sender.ByteValue[0] = 0x22
	var pk common.PubKey
	pk.ByteValue = make([]byte, 40)
	opening := Transaction{TxParam: TxParam{Sender: sender}, TxData: TxData{Pubkey: pk}, GasPrice: 1}
	opening.TxData.Recipient, opening.TxData.OptData = CommitmentRegistration(common.RecoveryBindAddress, nil)
	vouched := Transaction{TxParam: TxParam{Sender: sender}, TxData: TxData{Pubkey: pk}, GasPrice: 1}
	vouched.TxData.Recipient, vouched.TxData.OptData = VouchedRegistration(pk, []byte{1, 2, 3})
	for _, acc := range []account.Account{
		{Address: sender.ByteValue, TransactionDelay: common.MaxTransactionDelay},
		{Address: sender.ByteValue, MultiSignNumber: 1, MultiSignAddresses: make([][common.AddressLength]byte, 2)},
	} {
		for name, tx := range map[string]Transaction{"opening": opening, "vouched registration": vouched} {
			tx.GasUsage = tx.GasUsageEstimate()
			if err := ApplyHoldFeeFromAccount(&tx, acc.ReplyBytes()); err != nil {
				t.Fatal(err)
			}
			if tx.GasPrice != 1 {
				t.Fatalf("a wallet charged a hold fee for a %s (gas price %d)", name, tx.GasPrice)
			}
		}
		withCommitments := acc
		withCommitments.SpareCommit[0] = 1
		change := opening
		change.GasUsage = change.GasUsageEstimate()
		if err := ApplyHoldFeeFromAccount(&change, withCommitments.ReplyBytes()); err != nil {
			t.Fatal(err)
		}
		if change.GasPrice == 1 {
			t.Fatal("a commitment change from a policy account paid no hold fee")
		}
	}
}

// Stage 2B, Task 8: a commitment change from an escrow or multisig account
// whose identity has a key but no commitment (a genesis operator's) pays its
// hold: the PUBA answer, not the account record, tells it from an opening.
func TestWalletHoldFeeForACommitmentChangeOfAKeyHolder(t *testing.T) {
	var sender common.Address
	sender.ByteValue[0] = 0x23
	var pk common.PubKey
	pk.ByteValue = make([]byte, 40)
	acc := account.Account{Address: sender.ByteValue, TransactionDelay: common.MaxTransactionDelay}
	var kid [common.AddressLength]byte
	kid[0] = 9
	for name, c := range map[string]struct {
		keys     wallet.RegisteredKeys
		wantHold bool
	}{
		"opening (nothing registered)": {wallet.RegisteredKeys{}, false},
		"commitment change of a key holder": {wallet.RegisteredKeys{AnyPrimary: true, HasPrimary: true,
			Keys: []wallet.RegisteredKey{{Address: kid, Primary: true}}}, true},
	} {
		tx := Transaction{TxParam: TxParam{Sender: sender}, TxData: TxData{Pubkey: pk}, GasPrice: 1}
		tx.TxData.Recipient, tx.TxData.OptData = CommitmentRegistration(common.RecoveryBindAddress, nil)
		tx.GasUsage = tx.GasUsageEstimate()
		if err := ApplyHoldFeeFromAccountAndKeys(&tx, acc.ReplyBytes(), c.keys); err != nil {
			t.Fatal(err)
		}
		if got := PaysHoldFee(tx, common.HeldTxFeePerWeek); got != c.wantHold {
			t.Errorf("%s: pays the week's hold = %v, want %v", name, got, c.wantHold)
		}
	}
}

func TestApprovalFromDefaultAccountIsHeldAsMultisig(t *testing.T) {
	tx := Transaction{TxParam: TxParam{MultiSignTx: common.Hash{1}}, TxData: TxData{Recipient: common.EmptyAddress()}}
	if got := HeldPoolOf(tx, account.Account{}); got != HeldMultiSig {
		t.Fatalf("approval from default account routed to pool %d", got)
	}
}

func TestHoldFeeFromNewReplyRejectsMalformedAccount(t *testing.T) {
	tx := Transaction{}
	if err := ApplyHoldFeeFromAccount(&tx, []byte("Timeout")); err == nil {
		t.Fatal("wallet accepted malformed account reply")
	}
	if err := ApplyHoldFeeFromAccountAndKeys(&tx, nil, wallet.RegisteredKeys{}); err == nil {
		t.Fatal("registration accepted malformed account reply")
	}
}
