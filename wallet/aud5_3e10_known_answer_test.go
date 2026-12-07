package wallet

import (
	"bytes"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// Stage 3E section 6, fix round 1: after a known-answer failure a wallet
// signs no chain message (whatever call site asks, refreshed schemes or not),
// while the node-local RPC request signature still goes out so read-only
// views keep working; a scheme that failed verifies nothing (no verdict),
// from the memo, without verifying its vector again.
func TestKnownAnswerFailureStopsChainSigningAndVerifying(t *testing.T) {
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

	restore := oqs.FailKnownAnswerForTest(common.SigName())
	t.Cleanup(restore)
	verified := oqs.KnownAnswerVerificationsForTest()
	if Verify(msg, sig.GetBytes(), w.Account1.PublicKey.GetBytes(), common.SigName(), common.SigName2(), false, false) {
		t.Fatal("a scheme that failed its known answer verified a signature")
	}
	want := "this liboqs does not implement " + common.SigName() + " as the pinned release does - install liboqs 0.13.0 and restart"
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
	// Asked again: refused from the memo, never verified again.
	if Verify(msg, sig.GetBytes(), w.Account1.PublicKey.GetBytes(), common.SigName(), common.SigName2(), false, false) {
		t.Fatal("a later verification passed")
	}
	if got := oqs.KnownAnswerVerificationsForTest() - verified; got != 1 {
		t.Fatalf("the failing vector was verified %d times, want once", got)
	}
	if !strings.Contains(want, "install liboqs 0.13.0") {
		t.Fatal("the refusal does not name the step")
	}
}
