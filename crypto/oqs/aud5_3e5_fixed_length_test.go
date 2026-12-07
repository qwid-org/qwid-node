package oqs

import (
	"fmt"
	"sort"
	"testing"
)

// TestFixedLengthListMatchesLiboqs pins the compiled list of fixed-length
// signature schemes (stage 3E section 5) against this liboqs build: every
// listed scheme is supported and signs at exactly length_signature bytes, the
// variable-length Falcon schemes are absent, the list is sorted and has the 54
// schemes of the design.
func TestFixedLengthListMatchesLiboqs(t *testing.T) {
	if got := len(FixedLengthSignatureSchemes); got != 54 {
		t.Fatalf("the list has %d schemes, want 54", got)
	}
	if !sort.StringsAreSorted(FixedLengthSignatureSchemes) {
		t.Fatal("the list is not sorted")
	}
	for _, variable := range []string{"Falcon-512", "Falcon-1024"} {
		if IsFixedLengthSignatureScheme(variable) {
			t.Fatalf("%s is variable-length and must not be in the list", variable)
		}
		if _, err := SignatureLengthOf(variable); err == nil {
			t.Fatalf("SignatureLengthOf(%s) must be an error", variable)
		}
	}
	for _, name := range FixedLengthSignatureSchemes {
		if !IsSigSupported(name) || !IsSigEnabled(name) {
			t.Fatalf("%s is not supported and enabled by this liboqs build", name)
		}
		if !IsFixedLengthSignatureScheme(name) {
			t.Fatalf("IsFixedLengthSignatureScheme(%s) = false", name)
		}
		want, err := SignatureLengthOf(name)
		if err != nil {
			t.Fatalf("SignatureLengthOf(%s): %v", name, err)
		}
		var s Signature
		if err := s.Init(name, nil); err != nil {
			t.Fatalf("init %s: %v", name, err)
		}
		if want != s.Details().MaxLengthSignature {
			s.Clean()
			t.Fatalf("%s: SignatureLengthOf %d, length_signature %d", name, want, s.Details().MaxLengthSignature)
		}
		if _, err := s.GenerateKeyPair(); err != nil {
			s.Clean()
			t.Fatalf("keygen %s: %v", name, err)
		}
		for i := 0; i < 20; i++ {
			sig, err := s.Sign([]byte(fmt.Sprintf("message %d of %s", i, name)))
			if err != nil {
				s.Clean()
				t.Fatalf("sign %s: %v", name, err)
			}
			if len(sig) != want {
				s.Clean()
				t.Fatalf("%s: signature %d is %d bytes, want exactly %d", name, i, len(sig), want)
			}
		}
		s.Clean()
	}
}
