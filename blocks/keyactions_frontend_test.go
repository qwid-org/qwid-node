package blocks

import (
	"github.com/qwid-org/qwid-node/internal/testkeys"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// Task 8 fix round 1: what the front ends build through keyactions passes the
// node's own checks - an opening of a policy account carries the partner
// only, the commitment change that sets C afterwards verifies, and "Register
// key" of the committed spare is the never-voidable pure shape.

func frontEndWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("front-end-verify-password")
	p, err := wallet.NewMnemonic24()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SetMnemonic(p); err != nil {
		t.Fatal(err)
	}
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatalf("cannot build wallet: %v", err)
	}
	return &w
}

// frontEndTx builds a, signs it as the front ends do and returns it.
func frontEndTx(t *testing.T, w *wallet.Wallet, a keyactions.Action, keys wallet.RegisteredKeys, acct []byte) transactionsDefinition.Transaction {
	t.Helper()
	tx, err := keyactions.Build(w, a, keys, common.GetHeight(), acct)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.SignTx(w, a.SignPrimary); err != nil {
		t.Fatal(err)
	}
	return tx
}

// registerWalletKey registers w's key of a slot under its identity.
func registerWalletKey(t *testing.T, w *wallet.Wallet, primary bool, height int64) {
	t.Helper()
	acc := w.Account2
	if primary {
		acc = w.Account1
	}
	var pk common.PubKey
	if err := testkeys.Init(&pk, acc.PublicKey.GetBytes(), w.MainAddress); err != nil {
		t.Fatal(err)
	}
	pk.Primary, pk.Address, pk.MainAddress = primary, acc.Address, w.MainAddress
	if err := registerPubKey(pk, height, pubkeys.NotVoidable, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
}

func policyAccount(w *wallet.Wallet) account.Account {
	acc := account.GetAccount(w.MainAddress.ByteValue, 0)
	acc.TransactionDelay = 10
	account.SetAccountForTest(acc)
	return acc
}

// An escrow account of a phrase wallet opens with the partner only, and the
// node takes it; with C it would be refused.
func TestFrontEndOpeningOfAPolicyAccountVerifies(t *testing.T) {
	logger.InitLogger()
	freshKeyRegistry(t)
	w := frontEndWallet(t)
	fund(w.MainAddress)
	acc := policyAccount(w)

	policy, err := keyactions.PolicyAccount(acc.ReplyBytes(), w.MainAddress)
	if err != nil {
		t.Fatal(err)
	}
	a, err := keyactions.AccountOpening(w, wallet.RegisteredKeys{}, policy, common.IsPaused(), common.IsPaused2())
	if err != nil {
		t.Fatal(err)
	}
	tx := frontEndTx(t, w, a, wallet.RegisteredKeys{}, acc.ReplyBytes())
	if len(tx.TxData.OptData) != common.AddressLength {
		t.Fatalf("the opening of a policy account carries %d bytes, want the partner only", len(tx.TxData.OptData))
	}
	if !verifyNow(tx) {
		t.Fatal("the node refused the front end's opening of a policy account")
	}
	// The node's rule this follows: the same opening with C is refused.
	withC, err := keyactions.AccountOpening(w, wallet.RegisteredKeys{}, false, common.IsPaused(), common.IsPaused2())
	if err != nil {
		t.Fatal(err)
	}
	if verifyNow(frontEndTx(t, w, withC, wallet.RegisteredKeys{}, acc.ReplyBytes())) {
		t.Fatal("setup: an opening of a policy account carrying C was accepted")
	}
}

// An account opened with the partner only: "Set recovery commitment" builds
// the commitment change with C, and it verifies.
func TestFrontEndRecoveryCommitmentOfAPartnerOnlyOpeningVerifies(t *testing.T) {
	logger.InitLogger()
	freshKeyRegistry(t)
	w := frontEndWallet(t)
	fund(w.MainAddress)
	acc := policyAccount(w)
	acc.SpareCommit = w.Account2.Address.ByteValue
	account.SetAccountForTest(acc)
	registerWalletKey(t, w, true, 5)

	keys := wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true, SpareCommit: w.Account2.Address,
		Keys: []wallet.RegisteredKey{{Address: w.Account1.Address.ByteValue, Primary: true}}}
	a, err := keyactions.SetRecoveryCommitment(w, keys, common.IsPaused(), common.IsPaused2())
	if err != nil {
		t.Fatal(err)
	}
	tx := frontEndTx(t, w, a, keys, acc.ReplyBytes())
	if !tx.IsCommitmentRegistration() || len(tx.TxData.OptData) != 2*common.AddressLength {
		t.Fatal("not a commitment change carrying C")
	}
	if !verifyNow(tx) {
		t.Fatal("the node refused the front end's recovery commitment")
	}
}

// "Register key" of the committed spare in force sends its own pure
// registration even while the primary voucher is live: the node verifies it
// and records it NOT voidable.
func TestFrontEndCommittedSpareRegistrationIsNotVoidable(t *testing.T) {
	logger.InitLogger()
	freshKeyRegistry(t)
	w := frontEndWallet(t)
	fund(w.MainAddress)
	acc := account.GetAccount(w.MainAddress.ByteValue, 0)
	acc.SpareCommit = w.Account2.Address.ByteValue
	account.SetAccountForTest(acc)
	registerWalletKey(t, w, true, 5)

	keys := wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true, SpareCommit: w.Account2.Address,
		Keys: []wallet.RegisteredKey{{Address: w.Account1.Address.ByteValue, Primary: true}}}
	a, err := keyactions.RegisterKey(w, keys, false, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if a.Kind != keyactions.CommittedSpare {
		t.Fatalf("kind %s, want the committed spare's own registration", a.Kind)
	}
	tx := frontEndTx(t, w, a, keys, acc.ReplyBytes())
	if !verifyNow(tx) {
		t.Fatal("the node refused the committed spare's registration")
	}
	primary, spare := liveCfg(t)
	if got := keyRegistrationSlots(tx, tx.TxData.Pubkey, 100, blockWithEnc(99, primary, spare)); got != pubkeys.NotVoidable {
		t.Fatalf("the committed spare's registration is voidable by slot %d", got)
	}
}

// The front ends refuse to sign a multisig approval exactly when the block
// check refuses it for its staking target or lock.
func TestFrontEndApprovalRefusalMatchesPoolRule(t *testing.T) {
	ordinary := common.Address{}
	ordinary.Init(append([]byte{9}, make([]byte, common.AddressLength-1)...))
	for _, c := range []struct {
		recipient common.Address
		locked    int64
	}{
		{common.GetDelegatedAccountAddress(1), 0}, {common.GetDelegatedAccountAddress(255), 0},
		{common.GetDelegatedAccountAddress(256), 0}, {common.GetDelegatedAccountAddress(511), 0},
		{common.GetDelegatedAccountAddress(512), 0}, {common.GetDelegatedAccountAddress(7), 5},
		{ordinary, 0}, {ordinary, 5},
	} {
		tx := transactionsDefinition.Transaction{}
		tx.TxData.Recipient, tx.TxData.LockedAmount = c.recipient, c.locked
		tx.TxParam.MultiSignTx = common.Hash{1}
		pool, front := ApprovalShapeRefusal(tx) != nil, keyactions.ApprovalRefusal(c.recipient, c.locked) != nil
		if pool != front {
			t.Errorf("recipient %x lock %d: pool refuses %v, front ends %v", c.recipient.GetBytes(), c.locked, pool, front)
		}
	}
}
