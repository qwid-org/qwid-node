package wallet

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// Stage 3E section 6, fix rounds 1-2: after a known-answer failure of a
// scheme in force a wallet signs no chain message (whatever call site asks),
// while the node-local RPC request signature still goes out so read-only
// views keep working; wallet.Verify never consults the memo (R12).
func TestKnownAnswerFailureStopsChainSigningNotVerifying(t *testing.T) {
	w := EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("kat-wallet-password")
	acc, err := GenerateNewAccount(w, common.SigName())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account1 = acc
	acc2, err := GenerateNewAccount(w, common.SigName2())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account2 = acc2

	msg := []byte("a chain message")
	sig, err := w.Sign(msg, true)
	if err != nil {
		t.Fatal(err)
	}
	if !Verify(msg, sig.GetBytes(), w.Account1.PublicKey.GetBytes(), common.SigName(), common.SigName2(), false, false) {
		t.Fatal("setup: a good signature does not verify")
	}

	// Ruling R12 (test a): wallet.Verify does not consult the memo. A valid
	// signature verifies whatever a vector says, and nothing stops or
	// refuses: only a scheme the process runs or installs is checked.
	restore := oqs.FailKnownAnswerForTest(common.SigName())
	t.Cleanup(restore)
	var stops int
	t.Cleanup(oqs.SetKnownAnswerFailureHookForTest(func(error) { stops++ }))
	if !Verify(msg, sig.GetBytes(), w.Account1.PublicKey.GetBytes(), common.SigName(), common.SigName2(), false, false) {
		t.Fatal("wallet.Verify consulted the known-answer memo")
	}
	if stops != 0 || oqs.KnownAnswerRefusal() != nil {
		t.Fatalf("wallet.Verify stopped (%d) or set the refusal (%v)", stops, oqs.KnownAnswerRefusal())
	}

	// The scheme failing IN FORCE (the front end's refresh, the node's
	// install) is what refuses chain signing.
	want := "this liboqs does not implement " + common.SigName() + " as the pinned release does - install liboqs 0.13.0 and restart"
	if err := oqs.EnsureSchemesInForce(common.SigName()); err == nil || err.Error() != want {
		t.Fatalf("in force: %v", err)
	}
	if r := oqs.KnownAnswerRefusal(); r == nil || r.Error() != want {
		t.Fatalf("refusal %v", r)
	}
	for _, primary := range []bool{true, false} {
		if _, err := w.Sign(msg, primary); err == nil || err.Error() != want {
			t.Fatalf("chain signing (primary %v) after the failure: %v", primary, err)
		}
	}
	// The RPC request to this host's node is still signed.
	unsigned := append(common.BytesToLenAndBytes([]byte("ACCT")), common.NewRPCGuard()...)
	signed := SignRPCRequest(&w, []byte("ACCT"))
	if len(signed) <= len(unsigned) || bytes.Equal(signed, []byte("ACCT")) {
		t.Fatalf("the RPC request went out unsigned (%d bytes)", len(signed))
	}
	if !strings.Contains(want, "install liboqs 0.13.0") {
		t.Fatal("the refusal does not name the step")
	}
}

// Fix round 2 (I3): a wallet is never loaded under empty scheme names - the
// scheme-change branch would take "" for a new scheme (and stop the website
// with a misleading message, or rewrite the file); StoredSchemesOfWallet
// gives the schemes a file was stored under, without its password.
func TestWalletLoadRefusesEmptySchemeNames(t *testing.T) {
	w := EmptyWallet(7, common.SigName(), common.SigName2())
	w.SetPassword("kat-wallet-password")
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(w.HomePath, "wallet7.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, names := range [][2]string{{"", ""}, {"", common.SigName2()}, {common.SigName(), ""}} {
		if _, err := LoadJSON(7, "kat-wallet-password", names[0], names[1]); err == nil || !errors.Is(err, ErrSchemesUnknown) {
			t.Fatalf("load under %q: %v", names, err)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("a refused load rewrote the wallet file")
	}
	s1, s2, err := StoredSchemesOfWallet(7)
	if err != nil || s1 != common.SigName() || s2 != common.SigName2() {
		t.Fatalf("stored schemes %q %q %v", s1, s2, err)
	}
}
