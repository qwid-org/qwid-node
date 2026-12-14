package transactionServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/pubkeys"
)

// Protocol 3G-1 (final review I4): a scheme may be replaced by one of the
// same signature length, so a right-length signature that fails the sender's
// key of the scheme NOW in force may be an honest signature under the scheme
// the chain replaced since the transaction was stamped. Such a transaction is
// no intrinsic failure: its relay may be a node that has not applied the
// replacement. One stamped at or after the last scheme change still is.
func TestRightLengthSignatureFromBeforeASchemeChangeIsNotCharged(t *testing.T) {
	settledHeight(t)
	savedSync := common.IsSyncing.Load()
	common.IsSyncing.Store(false)
	t.Cleanup(func() { common.IsSyncing.Store(savedSync) })
	sender := m1NewKey(t)
	m1Fund(t, []common.Address{sender.addr})
	sender.register(t)
	ownLen, err := oqs.SignatureLengthOf(common.SigName())
	if err != nil {
		t.Fatal(err)
	}
	h := common.GetHeight()
	stale := sender.signed(t, m1Transfer(sender.addr, 5_000_000, 1))
	body := make([]byte, 1+ownLen)
	for i := range body[1:] {
		body[1+i] = byte(i*5 + 1)
	}
	stale.Signature = common.Signature{ByteValue: body, Address: sender.addr}
	stale.Height = h
	if !intrinsicVerifyFailure(stale) {
		t.Fatal("control: a right-length signature failing the sender's key, with no scheme change since, is not intrinsic")
	}
	if err := pubkeys.RecordSchemeChange(h+1, pubkeys.SchemeChangeReplacePrimary); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pubkeys.DropSchemeChangesAbove(h) })
	common.SetHeight(h + 1)
	t.Cleanup(func() { common.SetHeight(h) })
	if intrinsicVerifyFailure(stale) {
		t.Fatal("a transaction stamped before the last scheme change is charged as an intrinsic failure")
	}
	fresh := stale
	fresh.Height = h + 1
	if !intrinsicVerifyFailure(fresh) {
		t.Fatal("a transaction stamped at the scheme change's height is no longer intrinsic")
	}
}
