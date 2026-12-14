package qtwidgets

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

func qtIdentityWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	return qtWallet(t, false)
}

func qtWallet(t *testing.T, phrase bool) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("qt-keytx-test-password")
	if phrase {
		p, err := wallet.NewMnemonic24()
		if err != nil {
			t.Fatal(err)
		}
		if err := w.SetMnemonic(p); err != nil {
			t.Fatal(err)
		}
	}
	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57})
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatalf("cannot build wallet: %v", err)
	}
	return &w
}

// fakeNode answers the register-key calls: PUBA with puba, STAT a height,
// ACCT nothing.
func fakeNode(t *testing.T, puba string) func([]byte) []byte {
	return fakeNodeWithAccount(t, puba, nil)
}

func fakeNodeWithAccount(t *testing.T, puba string, acct []byte) func([]byte) []byte {
	t.Helper()
	st := statistics.Stats{Height: 10}
	statBytes, err := common.Marshal(st, common.StatDBPrefix)
	if err != nil {
		t.Fatal(err)
	}
	return func(line []byte) []byte {
		switch {
		case bytes.HasPrefix(line, []byte("PEND")):
			return []byte("[]")
		case bytes.HasPrefix(line, []byte("PUBA")):
			return []byte(puba)
		case bytes.HasPrefix(line, []byte("STAT")):
			return statBytes
		case bytes.HasPrefix(line, []byte("ACCT")) && len(line) == 24:
			if acct != nil {
				return acct
			}
			return account.Account{Address: [common.AddressLength]byte(line[4:])}.ReplyBytes()
		}
		return []byte("Timeout")
	}
}

// Qt staking and escrow/multisig policy transactions attach no key.
func TestQtStakingAndEscrowAttachNoKey(t *testing.T) {
	var a common.Address
	if d := stakingTxData(a, 5, []byte{1}); len(d.Pubkey.GetBytes()) != 0 {
		t.Fatal("a stake carries a key")
	}
	if d := policyTxData(a, 10, 1, [][common.AddressLength]byte{{1}}); len(d.Pubkey.GetBytes()) != 0 {
		t.Fatal("a policy change carries a key")
	}
}

// "Register key" sends a vouched registration of the key the chain lacks,
// signed by the registered one.
func TestQtRegisterKeyIsVouched(t *testing.T) {
	w := qtIdentityWallet(t)
	puba, _ := json.Marshal(map[string]interface{}{
		"hasPrimary": true,
		"addresses":  []map[string]interface{}{{"address": hex.EncodeToString(w.Account1.Address.GetBytes()), "primary": true}},
	})
	act, tx, err := registerKeyTransaction(w, fakeNode(t, string(puba)), false, true)
	if err != nil {
		t.Fatal(err)
	}
	if !act.SignPrimary || !tx.IsVouchedRegistration() || tx.TxData.Recipient != common.KeyRegisterAddress ||
		!bytes.Equal(tx.TxData.Pubkey.GetBytes(), w.Account2.PublicKey.GetBytes()) || tx.Height != 10 {
		t.Fatal("want a vouched registration of the secondary key, signed by the primary")
	}
}

// While the primary is paused an unopened account opens with its second
// key, naming the first as the partner.
func TestQtOpeningWhileThePrimaryIsPaused(t *testing.T) {
	w := qtIdentityWallet(t)
	act, tx, err := registerKeyTransaction(w, fakeNode(t, `{}`), true, false)
	if err != nil {
		t.Fatal(err)
	}
	if act.SignPrimary || !tx.IsCommitmentRegistration() || !bytes.Equal(tx.TxData.Pubkey.GetBytes(), w.Account2.PublicKey.GetBytes()) {
		t.Fatal("want the opening with the secondary key")
	}
	if !bytes.Equal(tx.TxData.OptData[:common.AddressLength], w.Account1.Address.GetBytes()) {
		t.Fatal("the partner must be the primary key")
	}
}

// A node that does not answer PUBA gets nothing built.
func TestQtRegisterKeyNeedsTheNodesAnswer(t *testing.T) {
	w := qtIdentityWallet(t)
	if _, _, err := registerKeyTransaction(w, fakeNode(t, "Timeout"), false, true); err == nil ||
		!strings.Contains(err.Error(), "did not say which keys") {
		t.Fatalf("err %v", err)
	}
}

func TestQtRestoreWarnsOnNonDefaultSchemes(t *testing.T) {
	d1, d2 := oqs.NewConfigEnc1().SigName, oqs.NewConfigEnc2().SigName
	if restoreSchemeWarning(d1, d2) != "" {
		t.Fatal("warning with the default schemes")
	}
	if w := restoreSchemeWarning("Other-Scheme", d2); !strings.Contains(w, "ANOTHER address") {
		t.Fatalf("warning %q", w)
	}
}

// The load-time key check reads PUBA (the identity) and points at "Register
// key" - but says nothing about a committed spare, which stays unpublished on
// purpose.
func TestQtKeyStatusMessage(t *testing.T) {
	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57})
	w := qtIdentityWallet(t)
	p1 := wallet.RegisteredKey{Address: w.Account1.Address.ByteValue, Primary: true}
	p2 := wallet.RegisteredKey{Address: w.Account2.Address.ByteValue, Primary: false}
	both := wallet.RegisteredKeys{HasPrimary: true, HasSecondary: true, AnyPrimary: true, AnySecondary: true, Keys: []wallet.RegisteredKey{p1, p2}}
	if m := keyStatusMessage(w, both, nil); m != "" {
		t.Fatalf("both keys registered: %q", m)
	}
	if m := keyStatusMessage(w, wallet.RegisteredKeys{}, nil); !strings.Contains(m, "not open yet") {
		t.Fatalf("unopened: %q", m)
	}
	opened := wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true, Keys: []wallet.RegisteredKey{p1}, SpareCommit: w.Account2.Address}
	if m := keyStatusMessage(w, opened, nil); m != "" {
		t.Fatalf("a normally opened account (spare committed) was told to register: %q", m)
	}
	noSpare := wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true, Keys: []wallet.RegisteredKey{p1}}
	if m := keyStatusMessage(w, noSpare, nil); !strings.Contains(m, "secondary") || strings.Contains(m, "primary key (") ||
		!strings.Contains(m, "Register key") {
		t.Fatalf("secondary missing, not committed: %q", m)
	}
	pw := qtWallet(t, true)
	pOpened := wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true,
		Keys: []wallet.RegisteredKey{{Address: pw.Account1.Address.ByteValue, Primary: true}}, SpareCommit: pw.Account2.Address}
	if m := keyStatusMessage(pw, pOpened, nil); !strings.Contains(m, "Set recovery commitment") || strings.Contains(m, "Register key") {
		t.Fatalf("a phrase wallet opened without C: %q", m)
	}
}

// An escrow account opens without C; "Set recovery commitment" then builds
// the commitment change with C, paying the hold.
func TestQtPolicyOpeningAndRecoveryCommitment(t *testing.T) {
	w := qtWallet(t, true)
	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57})
	acct := account.Account{Address: w.MainAddress.ByteValue, TransactionDelay: common.MaxTransactionDelay}.ReplyBytes()
	_, tx, err := registerKeyTransaction(w, fakeNodeWithAccount(t, `{}`, acct), false, true)
	if err != nil {
		t.Fatal(err)
	}
	if !tx.IsCommitmentRegistration() || len(tx.TxData.OptData) != common.AddressLength {
		t.Fatal("an escrow account must open with the partner only")
	}
	puba, _ := json.Marshal(map[string]interface{}{
		"hasPrimary":  true,
		"addresses":   []map[string]interface{}{{"address": hex.EncodeToString(w.Account1.Address.GetBytes()), "primary": true}},
		"spareCommit": hex.EncodeToString(w.Account2.Address.GetBytes()),
	})
	act, tx, err := recoveryCommitmentTransaction(w, fakeNodeWithAccount(t, string(puba), acct), false, true)
	if err != nil {
		t.Fatal(err)
	}
	if !act.SignPrimary || len(tx.TxData.OptData) != 2*common.AddressLength ||
		!transactionsDefinition.PaysHoldFee(tx, common.HeldTxFeePerWeek) {
		t.Fatal("want the commitment change carrying C, signed by the primary, paying the hold")
	}
	// Final fix wave C5: while that change is held, a second press is refused.
	pend, _ := json.Marshal([]map[string]string{{"hash": tx.Hash.GetHex(), "sender": w.MainAddress.GetHex(),
		"recipient": common.RecoveryCommitAddress.GetHex(), "pool": "escrow"}})
	base := fakeNodeWithAccount(t, string(puba), acct)
	withPend := func(line []byte) []byte {
		if bytes.HasPrefix(line, []byte("PEND")) {
			return pend
		}
		return base(line)
	}
	if _, _, err := recoveryCommitmentTransaction(w, withPend, false, true); err == nil || !strings.Contains(err.Error(), "already pending") {
		t.Fatalf("a second commitment change while one is held: %v, want refused", err)
	}
}

// The changed-schemes warning is part of the overwrite confirmation, before
// its text about the file.
func TestQtRestoreWarningPrecedesTheConfirmation(t *testing.T) {
	p := overwritePrompt(3, "/x/wallet3.json", "WARNING: schemes")
	if !strings.HasPrefix(p, "WARNING: schemes") || !strings.Contains(p, "overwrite wallet 3") {
		t.Fatalf("prompt %q", p)
	}
	if strings.HasPrefix(overwritePrompt(3, "/x/wallet3.json", ""), "\n") {
		t.Fatal("an empty warning leaves a gap")
	}
	// Final fix wave C5: a copy is kept (StoreJSONReplacing), the prompt says so.
	if strings.Contains(p, "destroyed permanently") || !strings.Contains(p, "copy of the current file is kept") {
		t.Fatalf("the prompt does not say a copy is kept: %q", p)
	}
}
