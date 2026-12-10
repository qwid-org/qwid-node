package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/recoveryplan"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// End to end (stage 2B): the reveal recoveryplan builds - as cmd/recoverKey
// and the web UI send it - for a wallet whose address is the identity of its
// two keys passes Verify and applies in a block, in both modes.

// identityAddressWallet is a wallet restored from a fresh phrase: two keys,
// its address IdentityAddress of their ids.
func identityAddressWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(1, common.SigName(), common.SigName2())
	w.HomePath = t.TempDir()
	w.SetPassword("e2e-test-password")
	w.Iv = wallet.GenerateNewIv()
	phrase, err := wallet.NewMnemonic24()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.RestoreSecretKeyFromMnemonic(string(phrase), true); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	if w.MainAddress.ByteValue != common.IdentityAddress(w.IdentityKeys[0], w.IdentityKeys[1]).ByteValue {
		t.Fatal("setup: the wallet's address is not the identity of its two keys")
	}
	return &w
}

// planReveal binds the plan's bind data, matured, and returns the reveal
// transaction signed as cmd/recoverKey signs it.
func planReveal(t *testing.T, w *wallet.Wallet, p recoveryplan.Plan) transactionsDefinition.Transaction {
	defer account.TakeWriterForTest()()

	setRecoveryFixtureHeight(t)
	t.Helper()
	identity, tag, payload, err := transactionsDefinition.ParseRecoveryBind(p.BindData)
	if err != nil || identity.ByteValue != w.MainAddress.ByteValue {
		t.Fatalf("plan bind data: %v", err)
	}
	if p.BindKey != common.RecoveryBindKey(identity, tag, payload) {
		t.Fatal("the plan's bind key is not where its bind is stored")
	}
	h := common.GetHeight() + 1 - common.RecoveryBindDelayBlocks
	if !account.AddRecoveryBind(p.BindKey, account.RecoveryBind{Identity: identity.ByteValue, Payload: payload, Height: h}) {
		t.Fatal("setup: the bind was not stored")
	}
	// As bind apply: a commitment bind starts its epoch (KEYS-12).
	if err := account.NoteRecoveryEpoch(identity.ByteValue, tag, h); err != nil {
		t.Fatal(err)
	}
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: w.MainAddress,
			SendingTime: 1, Nonce: 21},
		TxData:   transactionsDefinition.TxData{Recipient: common.RecoveryRevealAddress, OptData: p.RevealOptData(), Pubkey: p.NewKey},
		Height:   common.GetHeight(),
		GasPrice: common.RecoveryRevealGasPrice,
	}
	tx.GasUsage = tx.GasUsageEstimate()
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	if err := tx.SignTx(w, p.SlotPrimary); err != nil {
		t.Fatal(err)
	}
	return tx
}

// requireRevealApplied: the plan's new key is registered for the identity and
// the plan's next commitment is installed.
func requireRevealApplied(t *testing.T, w *wallet.Wallet, p recoveryplan.Plan, tx transactionsDefinition.Transaction, pausedPrimary bool) {
	t.Helper()
	if !verifyWith(tx, pausedPrimary, false) {
		t.Fatal("the planned reveal does not verify")
	}
	if h, err := transactionsDefinition.RevealBindHeight(tx, pubkeys.NoHeightLimit); err != nil || !transactionsDefinition.RevealLaneEligible(tx) {
		t.Fatalf("the planned reveal is not one the reveal lane takes (bind height %d): %v", h, err)
	}
	applyAt(t, tx, common.GetHeight()+1)
	rec, err := pubkeys.LoadPubKey(p.NewKey.Address.GetBytes())
	if err != nil || rec.MainAddress.ByteValue != w.MainAddress.ByteValue || !mustRead(pubkeys.IsRegisteredUnder(w.MainAddress, p.NewKey.Address)) {
		t.Fatalf("the planned key was not registered for the identity: %v", err)
	}
	acc := account.GetAccount(w.MainAddress.ByteValue, 0)
	if acc.RecoveryCommit != p.Next.ByteValue {
		t.Fatal("the plan's next recovery commitment is not in force")
	}
	if _, ok := account.GetRecoveryBind(p.BindKey); ok {
		t.Fatal("the consumed bind was kept")
	}
	requireKeyListsNameTheirOwner(t)
}

// retiredE2ESchemes stand for two schemes the chain used and replaced - both
// fixed-length, as every scheme the chain can retire is (stage 3E section 5).
var retiredE2ESchemes = []string{"Falcon-padded-1024", "MAYO-1"}

// retiredIdentityWallet is a wallet whose address commits to two keys of
// retiredE2ESchemes and whose current keys, from the same phrase, are of the
// schemes in force: the account an address reveal opens (final review C1).
func retiredIdentityWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(1, retiredE2ESchemes[0], retiredE2ESchemes[1])
	w.HomePath = t.TempDir()
	w.SetPassword("e2e-test-password")
	w.Iv = wallet.GenerateNewIv()
	phrase, err := wallet.NewMnemonic24()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.RestoreSecretKeyFromMnemonic(string(phrase), true); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	a1, err := wallet.GenerateNewAccountFromSeed(w, common.SigName(), true)
	if err != nil {
		t.Fatal(err)
	}
	a2, err := wallet.GenerateNewAccountFromSeed(w, common.SigName2(), false)
	if err != nil {
		t.Fatal(err)
	}
	w.Account1, w.Account2 = a1, a2
	w.SigName, w.SigName2 = common.SigName(), common.SigName2()
	for _, name := range retiredE2ESchemes {
		if err := pubkeys.RecordRetiredScheme(0, name); err != nil {
			t.Fatal(err)
		}
	}
	return &w
}

func TestPlannedAddressOpeningAppliesInABlock(t *testing.T) {
	logger.InitLogger()
	freshKeyRegistry(t)
	w := retiredIdentityWallet(t)
	fund(w.MainAddress)
	p, err := recoveryplan.Make(w, wallet.RegisteredKeys{}, false, retiredE2ESchemes)
	if err != nil || !p.AddressMode {
		t.Fatalf("no address opening planned: %v", err)
	}
	tx := planReveal(t, w, p)
	requireRevealApplied(t, w, p, tx, false)
	acc := account.GetAccount(w.MainAddress.ByteValue, 0)
	if acc.SpareCommit != p.Spare.ByteValue {
		t.Fatal("the opening did not install the plan's spare commitment")
	}
}

// Ordinary recovery: the identity holds its primary key, the primary scheme
// is paused, and the plan registers the spare slot's key through the
// recovery commitment.
func TestPlannedRecoveryAppliesInABlock(t *testing.T) {
	logger.InitLogger()
	freshKeyRegistry(t)
	w := identityAddressWallet(t)
	fund(w.MainAddress)
	primary := w.Account1.PublicKey
	primary.MainAddress = w.MainAddress
	registerKey(t, primary)
	c0, err := w.RecoveryCommitmentAddress(0)
	if err != nil {
		t.Fatal(err)
	}
	acc := account.GetAccount(w.MainAddress.ByteValue, 0)
	acc.RecoveryCommit = c0.ByteValue
	account.SetAccountForTest(acc)

	keys := wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true, RecoveryCommit: c0}
	p, err := recoveryplan.Make(w, keys, true, nil)
	if err != nil || p.AddressMode || p.SlotPrimary {
		t.Fatalf("no recovery of the spare slot planned: %+v %v", p, err)
	}
	tx := planReveal(t, w, p)
	requireRevealApplied(t, w, p, tx, true)
}

// KEYS-12 point 4: a second bind attempt - another next commitment, so
// another payload, after the first landed outside its window - gives a reveal
// that consensus accepts and applies, installing C_2.
func TestPlannedSecondBindAttemptAppliesInABlock(t *testing.T) {
	logger.InitLogger()
	freshKeyRegistry(t)
	w := identityAddressWallet(t)
	fund(w.MainAddress)
	primary := w.Account1.PublicKey
	primary.MainAddress = w.MainAddress
	registerKey(t, primary)
	c0, err := w.RecoveryCommitmentAddress(0)
	if err != nil {
		t.Fatal(err)
	}
	acc := account.GetAccount(w.MainAddress.ByteValue, 0)
	acc.RecoveryCommit = c0.ByteValue
	account.SetAccountForTest(acc)

	p, err := recoveryplan.Make(w, wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true, RecoveryCommit: c0}, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	first := p.BindKey
	if err := p.SetAttempt(w, 2); err != nil {
		t.Fatal(err)
	}
	c2, _ := w.RecoveryCommitmentAddress(2)
	if p.BindKey == first || p.Next != c2 {
		t.Fatal("the second attempt keeps the first one's payload")
	}
	tx := planReveal(t, w, p)
	requireRevealApplied(t, w, p, tx, true)
}

// Stage 2C task 1, I-2: an address committing to a key of a retired primary
// scheme and a key of the secondary scheme still in force opens by the
// address reveal recoveryplan builds - signed with the retired key - and
// consensus accepts and applies it.
func TestPlannedAddressOpeningOfAMixedSchemeAddressApplies(t *testing.T) {
	logger.InitLogger()
	freshKeyRegistry(t)
	w := wallet.EmptyWallet(1, retiredE2ESchemes[0], common.SigName2())
	w.HomePath = t.TempDir()
	w.SetPassword("e2e-test-password")
	w.Iv = wallet.GenerateNewIv()
	phrase, err := wallet.NewMnemonic24()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.RestoreSecretKeyFromMnemonic(string(phrase), true); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	a1, err := wallet.GenerateNewAccountFromSeed(w, common.SigName(), true)
	if err != nil {
		t.Fatal(err)
	}
	w.Account1, w.SigName = a1, common.SigName()
	if err := pubkeys.RecordRetiredScheme(0, retiredE2ESchemes[0]); err != nil {
		t.Fatal(err)
	}
	fund(w.MainAddress)
	p, err := recoveryplan.Make(&w, wallet.RegisteredKeys{}, false, retiredE2ESchemes)
	if err != nil || !p.AddressMode || p.OldScheme != retiredE2ESchemes[0] {
		t.Fatalf("no address opening with the retired key planned: %+v %v", p, err)
	}
	tx := planReveal(t, &w, p)
	requireRevealApplied(t, &w, p, tx, false)
}
