package transactionsDefinition

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

func keyRegistrationWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("key-registration-password")
	acc, err := wallet.GenerateNewAccount(w, common.SigName())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account1 = acc
	acc2, err := wallet.GenerateNewAccount(w, common.SigName2())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account2 = acc2
	w.SetIdentityFromAccounts()
	return &w
}

// KEYS-09: the front ends' "Include Public Key" sends the key only in a
// registration - a pure registration signed in the other slot becomes a
// vouched one with the key's proof of possession; a key on anything else is
// refused before it reaches the node.
func TestPrepareKeyRegistration(t *testing.T) {
	common.SetChainTagForTest(t, [32]byte{0x4B, 0x09})
	w := keyRegistrationWallet(t)
	spare := w.Account2.PublicKey
	spare.MainAddress = w.MainAddress
	mk := func(recipient common.Address, amount int64) Transaction {
		return Transaction{
			TxParam: TxParam{ChainID: common.GetChainID(), Sender: w.MainAddress, SendingTime: 1, Nonce: 1},
			TxData:  TxData{Recipient: recipient, Amount: amount, Pubkey: spare},
		}
	}

	vouched := mk(w.MainAddress, 0)
	if err := PrepareKeyRegistration(&vouched, w, true); err != nil {
		t.Fatal(err)
	}
	if !vouched.IsVouchedRegistration() {
		t.Fatal("a pure registration signed by the other slot did not become a vouched one")
	}
	if err := vouched.KeyPossessionRefusal(common.SigName(), common.SigName2()); err != nil {
		t.Fatalf("the proof of possession the wallet made does not hold: %v", err)
	}

	self := mk(w.MainAddress, 0)
	if err := PrepareKeyRegistration(&self, w, false); err != nil || !self.isPureRegistration() {
		t.Fatalf("a self-signed pure registration (the committed spare) was changed: %v", err)
	}

	transfer := mk(w.Account1.Address, 5)
	if err := PrepareKeyRegistration(&transfer, w, true); !errors.Is(err, ErrKeyOutsideRegistration) {
		t.Fatalf("a key riding on a transfer was not refused: %v", err)
	}
}
