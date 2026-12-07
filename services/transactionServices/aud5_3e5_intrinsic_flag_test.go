package transactionServices

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Stage 3E section 5 (CRYPTOIMPL-02): a signature's flag byte other than 0 or
// 1, or a body not of the scheme's exact length, is wrong in the
// transaction's own bytes - an intrinsic failure, charged to its source like
// an empty signature. A valid transaction whose key this node does not know
// stays "our state".
func TestBadFlagIsIntrinsic(t *testing.T) {
	settledHeight(t)
	sender := m1NewKey(t)
	m1Fund(t, []common.Address{sender.addr})
	sender.register(t)

	var honest = sender.signed(t, m1Transfer(sender.addr, 5_000_000, 1))
	for i := int64(2); honest.Signature.GetBytes()[len(honest.Signature.GetBytes())-1] != 0; i++ {
		if i > 200 {
			t.Fatal("no signature ending in a zero byte in 200 draws")
		}
		honest = sender.signed(t, m1Transfer(sender.addr, 5_000_000, i))
	}
	if intrinsicVerifyFailure(honest) {
		t.Fatal("control: an honest transaction is judged an intrinsic failure")
	}
	sig := honest.Signature.GetBytes()
	for f := 2; f <= 255; f++ {
		bad := honest
		b := append([]byte(nil), sig...)
		b[0] = byte(f)
		bad.Signature = common.Signature{ByteValue: b, Address: sender.addr}
		if !intrinsicVerifyFailure(bad) {
			t.Fatalf("a signature under flag %d is not an intrinsic failure", f)
		}
	}
	trimmed := honest
	trimmed.Signature = common.Signature{ByteValue: append([]byte{0}, bytes.TrimRight(sig[1:], "\x00")...), Address: sender.addr}
	if !intrinsicVerifyFailure(trimmed) {
		t.Fatal("a signature with its trailing zeros removed is not an intrinsic failure")
	}

	stranger := m1NewKey(t)
	m1Fund(t, []common.Address{stranger.addr})
	unknown := stranger.signed(t, m1Transfer(stranger.addr, 5_000_000, 1))
	if intrinsicVerifyFailure(unknown) {
		t.Fatal("a valid transaction from a key this node does not know is judged intrinsic")
	}
}
