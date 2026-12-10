package transactionServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// R3-NETWORK-04 (fix plan 03): a signature whose body has the exact length of
// another protocol scheme may be honest under a scheme replacement this node
// has not applied (or has applied and the relay not): not intrinsic. A
// length no protocol scheme has, or the right length that verifies under no
// key, stays intrinsic.
func TestSchemeLengthChargedOnlyForNoSchemesLength(t *testing.T) {
	settledHeight(t)
	savedSync := common.IsSyncing.Load()
	common.IsSyncing.Store(false)
	t.Cleanup(func() { common.IsSyncing.Store(savedSync) })
	if h := common.GetHeight(); common.GetSyncTarget() > h || common.VerifiedAhead() > h {
		t.Fatalf("setup: the node looks behind (target %d, verified ahead %d, height %d)", common.GetSyncTarget(), common.VerifiedAhead(), h)
	}
	sender := m1NewKey(t)
	m1Fund(t, []common.Address{sender.addr})
	sender.register(t)
	honest := sender.signed(t, m1Transfer(sender.addr, 5_000_000, 1))
	if honest.Height > common.GetHeight() {
		t.Fatalf("setup: transaction height %d above ours %d", honest.Height, common.GetHeight())
	}
	if intrinsicVerifyFailure(honest) {
		t.Fatal("control: an honest transaction is judged an intrinsic failure")
	}

	ownLen, err := oqs.SignatureLengthOf(common.SigName())
	if err != nil {
		t.Fatal(err)
	}
	otherLen := 0
	for _, s := range oqs.ProtocolSchemes() {
		if l, err := oqs.SignatureLengthOf(s); err == nil && l != ownLen && s != common.SigName2() {
			otherLen = l
			break
		}
	}
	if otherLen == 0 {
		t.Fatal("no protocol scheme of another signature length")
	}
	noneLen := ownLen + 1
	for protocolSignatureLength(noneLen) {
		noneLen++
	}
	body := func(n int) common.Signature {
		b := make([]byte, 1+n)
		for i := range b[1:] {
			b[1+i] = byte(i*7 + 3)
		}
		return common.Signature{ByteValue: b, Address: sender.addr}
	}
	for _, c := range []struct {
		name string
		n    int
		want bool
	}{
		{"another protocol scheme's length", otherLen, false},
		{"a length no protocol scheme has", noneLen, true},
		{"the scheme's own length, garbage", ownLen, true},
	} {
		tx := honest
		tx.Signature = body(c.n)
		if got := intrinsicVerifyFailure(tx); got != c.want {
			t.Errorf("%s (%d-byte body): intrinsic %v, want %v", c.name, c.n, got, c.want)
		}
	}
}

// TestProtocolSignatureLengthsIdentifyScheme: two protocol schemes with one
// signature length have one public-key length, so a right-length signature
// failing every key of the sender is never an honest signature of another
// scheme (the charge kept above).
func TestProtocolSignatureLengthsIdentifyScheme(t *testing.T) {
	bySig := map[int]string{}
	for _, s := range oqs.ProtocolSchemes() {
		sl, err := oqs.SignatureLengthOf(s)
		if err != nil {
			continue
		}
		pl, err := oqs.PubKeyLength(s)
		if err != nil {
			t.Fatal(err)
		}
		if o, ok := bySig[sl]; ok {
			ol, _ := oqs.PubKeyLength(o)
			if ol != pl {
				t.Errorf("%s and %s share the %d-byte signature but not the public-key length (%d, %d)", o, s, sl, ol, pl)
			}
			continue
		}
		bySig[sl] = s
	}
}
