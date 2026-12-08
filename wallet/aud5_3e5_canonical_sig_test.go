package wallet

import (
	"testing"

	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// canonicalTestSignature signs msg under scheme and returns the public key
// and a raw signature (no flag) for which keep returns true - liboqs signs at
// random, so a property of the bytes is drawn for, at most 200 times.
func canonicalTestSignature(t *testing.T, scheme string, msg []byte, keep func([]byte) bool) (pub, raw []byte) {
	t.Helper()
	var s oqs.Signature
	if err := s.Init(scheme, nil); err != nil {
		t.Skipf("liboqs %s unavailable: %v", scheme, err)
	}
	defer s.Clean()
	pub, err := s.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		raw, err = s.Sign(msg)
		if err != nil {
			t.Fatal(err)
		}
		if keep(raw) {
			return pub, raw
		}
	}
	t.Fatalf("no %s signature of the wanted form in 200 draws", scheme)
	return nil, nil
}

// TestTrimmedFalconPaddedRefused (stage 3E section 5, CRYPTOIMPL-02): a
// Falcon-padded-512 signature is exactly 666 bytes. liboqs verifies it with its
// trailing zero bytes removed, so one signature had k+1 accepted encodings;
// only the canonical one verifies now, and an appended byte is refused too.
func TestTrimmedFalconPaddedRefused(t *testing.T) {
	const primary, spare = "Falcon-padded-512", "MAYO-2"
	msg := []byte("canonical signatures")
	pub, raw := canonicalTestSignature(t, primary, msg, func(b []byte) bool { return b[len(b)-1] == 0 })
	canonical := append([]byte{0}, raw...)
	if err := SignatureEncodingRefusal(canonical, primary, spare); err != nil {
		t.Fatalf("the canonical form is refused: %v", err)
	}
	if !Verify(msg, canonical, pub, primary, spare, false, false) {
		t.Fatal("the canonical form does not verify")
	}
	trimmed := canonical
	for trimmed[len(trimmed)-1] == 0 {
		trimmed = trimmed[:len(trimmed)-1]
	}
	appended := append(append([]byte(nil), canonical...), 0)
	for name, sig := range map[string][]byte{"trailing zeros removed": trimmed, "one zero byte appended": appended} {
		if err := SignatureEncodingRefusal(sig, primary, spare); err == nil {
			t.Errorf("%s: SignatureEncodingRefusal accepts %d bytes", name, len(sig))
		}
		if Verify(msg, sig, pub, primary, spare, false, false) {
			t.Errorf("%s: Verify accepts %d bytes", name, len(sig))
		}
	}
}

// The flag byte is exactly 0 or 1: a valid secondary signature under any
// other flag is refused, and the refusal names the flag; a scheme outside the
// fixed-length list has no exact length and refuses everything.
func TestSignatureEncodingRefusalFlagAndScheme(t *testing.T) {
	const primary, spare = "Falcon-padded-512", "MAYO-2"
	msg := []byte("flag byte")
	pub, raw := canonicalTestSignature(t, spare, msg, func([]byte) bool { return true })
	sig := append([]byte{1}, raw...)
	if !Verify(msg, sig, pub, primary, spare, false, false) {
		t.Fatal("control: the secondary signature under flag 1 does not verify")
	}
	for f := 2; f <= 255; f++ {
		bad := append([]byte{byte(f)}, raw...)
		if SignatureEncodingRefusal(bad, primary, spare) == nil {
			t.Fatalf("flag %d accepted by SignatureEncodingRefusal", f)
		}
		if Verify(msg, bad, pub, primary, spare, false, false) {
			t.Fatalf("flag %d verifies", f)
		}
	}
	if SignatureEncodingRefusal(nil, primary, spare) == nil {
		t.Fatal("an empty signature is accepted")
	}
	if SignatureEncodingRefusal(sig, primary, "Falcon-512") == nil {
		t.Fatal("a slot scheme outside the fixed-length list is accepted")
	}
}
