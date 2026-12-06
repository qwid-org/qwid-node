package qtwidgets

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/wallet"
)

func qtIdentityWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("qt-keytx-test-password")
	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57})
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	return &w
}

// fakeNode answers the register-key calls: PUBA with puba, STAT a height,
// ACCT nothing.
func fakeNode(t *testing.T, puba string) func([]byte) []byte {
	t.Helper()
	st := statistics.Stats{Height: 10}
	statBytes, err := common.Marshal(st, common.StatDBPrefix)
	if err != nil {
		t.Fatal(err)
	}
	return func(line []byte) []byte {
		switch {
		case bytes.HasPrefix(line, []byte("PUBA")):
			return []byte(puba)
		case bytes.HasPrefix(line, []byte("STAT")):
			return statBytes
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

// The load-time key check reads PUBA (the identity), and points at "Register
// key".
func TestQtKeyStatusMessage(t *testing.T) {
	if m := keyStatusMessage(wallet.RegisteredKeys{HasPrimary: true, HasSecondary: true}, nil); m != "" {
		t.Fatalf("both keys registered: %q", m)
	}
	if m := keyStatusMessage(wallet.RegisteredKeys{}, nil); !strings.Contains(m, "not open yet") {
		t.Fatalf("unopened: %q", m)
	}
	if m := keyStatusMessage(wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true}, nil); !strings.Contains(m, "secondary") ||
		strings.Contains(m, "primary key (") || !strings.Contains(m, "Register key") {
		t.Fatalf("secondary missing: %q", m)
	}
}
