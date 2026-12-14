package oqs

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// fixedLengthSchemeCount is the size of the compiled list: the 54
// fixed-length schemes of liboqs 0.13.0, all of whose names fit a block
// header's 32-byte scheme-name field (it was 33 while the field was 20).
const fixedLengthSchemeCount = 54

// TestSchemeRecordIs45Bytes: a scheme record is a 32-byte name, three int32
// lengths and the pause byte; a 32-byte name round-trips, a longer one is
// refused.
func TestSchemeRecordIs45Bytes(t *testing.T) {
	if SchemeNameFieldBytes() != 32 || EncryptionConfigBytes() != 45 {
		t.Fatalf("name field %d, record %d; want 32 and 45", SchemeNameFieldBytes(), EncryptionConfigBytes())
	}
	name := strings.Repeat("n", 32)
	b, err := GenerateBytesFromParams(name, 7, 8, 9, true)
	if err != nil || len(b) != 45 {
		t.Fatalf("a 32-byte name: %d bytes, %v", len(b), err)
	}
	got, pub, priv, sig, paused, err := GenerateParamsEncryptionSchemesFromBytes(b)
	if err != nil || got != name || pub != 7 || priv != 8 || sig != 9 || !paused {
		t.Fatalf("decoded %q %d %d %d %v (%v)", got, pub, priv, sig, paused, err)
	}
	if _, err := GenerateBytesFromParams(name+"n", 7, 8, 9, false); err == nil {
		t.Fatal("a 33-byte name was encoded")
	}
}

// TestProtocolRosterHasSphincs128s: the roster is the 21 short-named schemes
// and the two SPHINCS+ 128s variants - the only SPHINCS+ signatures the nonce
// signature budget lets a slot hold. Every other long-named scheme is listed
// as fixed-length and stays outside the roster, as the OV variants do.
func TestProtocolRosterHasSphincs128s(t *testing.T) {
	roster := ProtocolSchemes()
	if len(roster) != 23 {
		t.Fatalf("the roster has %d schemes, want 23: %v", len(roster), roster)
	}
	for _, in := range []string{"SPHINCS+-SHA2-128s-simple", "SPHINCS+-SHAKE-128s-simple", "Falcon-padded-512", "MAYO-2"} {
		if !ProtocolSchemeAllowed(in) {
			t.Errorf("%s is not on the roster", in)
		}
	}
	for _, out := range []string{"SPHINCS+-SHA2-128f-simple", "SPHINCS+-SHA2-192s-simple", "SPHINCS+-SHAKE-256s-simple",
		"cross-rsdp-128-balanced", "cross-rsdpg-128-small", "OV-Is"} {
		if !IsFixedLengthSignatureScheme(out) {
			t.Errorf("%s is not listed as fixed-length", out)
		}
		if ProtocolSchemeAllowed(out) {
			t.Errorf("%s is on the roster", out)
		}
	}
	for _, n := range []string{"SPHINCS+-SHA2-128s-simple", "SPHINCS+-SHAKE-128s-simple"} {
		pub, err := PubKeyLength(n)
		sig, err2 := SignatureLengthOf(n)
		if err != nil || err2 != nil || pub != 32 || sig != 7856 {
			t.Errorf("%s: key %d (%v), signature %d (%v); want 32 and 7856", n, pub, err, sig, err2)
		}
		b, err := GenerateBytesFromParams(n, 32, 64, 7856, false)
		if err != nil || !CanonicalVote(b) {
			t.Errorf("%s: its record is no canonical vote (%v)", n, err)
		}
	}
	if CanonicalVote(make([]byte, 33)) {
		t.Error("a 33-byte record passed as a vote")
	}
}

// heavyTests reports whether QWID_HEAVY_TESTS=1 asks for the heavy cases
// (never under -short).
func heavyTests() bool { return os.Getenv("QWID_HEAVY_TESTS") == "1" && !testing.Short() }

// TestFixedLengthListMatchesLiboqs pins the compiled list of fixed-length
// signature schemes (stage 3E section 5) against this liboqs build. The list
// is "fixed-length AND fits a header": every listed scheme is supported,
// enabled and declares the length SignatureLengthOf answers, the
// variable-length Falcon schemes are absent, and the list is sorted. The
// sweep that signs with every scheme - and with every liboqs scheme whose
// name fits a header, so that none fixed-length is missing - runs only with
// QWID_HEAVY_TESTS=1 (under a second since the list fits a header; the old
// sweep over every liboqs name, SPHINCS+ included, took about 26 s).
func TestFixedLengthListMatchesLiboqs(t *testing.T) {
	if got := len(FixedLengthSignatureSchemes); got != fixedLengthSchemeCount {
		t.Fatalf("the list has %d schemes, want %d", got, fixedLengthSchemeCount)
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
		s.Clean()
	}
	if !heavyTests() {
		t.Log("signing sweep skipped: only with QWID_HEAVY_TESTS=1")
		return
	}
	// Every enabled liboqs scheme whose name fits a header: listed iff every
	// one of 20 signatures has exactly length_signature bytes.
	for _, name := range EnabledSigs() {
		if len(name) > sigNameLength {
			if IsFixedLengthSignatureScheme(name) {
				t.Errorf("%s is listed but its name does not fit a header", name)
			}
			continue
		}
		fixed, err := signsAtExactLength(name, 20)
		if err != nil {
			t.Fatal(err)
		}
		if fixed != IsFixedLengthSignatureScheme(name) {
			t.Errorf("%s: signs at a fixed length %v, listed %v", name, fixed, IsFixedLengthSignatureScheme(name))
		}
	}
}

// signsAtExactLength signs n messages with a fresh key of the scheme and
// reports whether every signature has exactly length_signature bytes.
func signsAtExactLength(name string, n int) (bool, error) {
	var s Signature
	defer s.Clean()
	if err := s.Init(name, nil); err != nil {
		return false, fmt.Errorf("init %s: %w", name, err)
	}
	want := s.Details().MaxLengthSignature
	if _, err := s.GenerateKeyPair(); err != nil {
		return false, fmt.Errorf("keygen %s: %w", name, err)
	}
	for i := 0; i < n; i++ {
		sig, err := s.Sign([]byte(fmt.Sprintf("message %d of %s", i, name)))
		if err != nil {
			return false, fmt.Errorf("sign %s: %w", name, err)
		}
		if len(sig) != want {
			return false, nil
		}
	}
	return true, nil
}

// TestFixedLengthSchemesFitAHeader (ruling R9): a block header carries a
// scheme name in a 32-byte field, and GenerateBytesFromParams refuses a
// longer one - a listed name that does not fit could never be voted in or be
// a genesis default. Every listed name fits and encodes.
func TestFixedLengthSchemesFitAHeader(t *testing.T) {
	for _, name := range FixedLengthSignatureSchemes {
		if len(name) > sigNameLength {
			t.Errorf("%s is %d bytes, a header holds %d", name, len(name), sigNameLength)
			continue
		}
		b, err := GenerateBytesFromParams(name, 1, 1, 1, false)
		if err != nil {
			t.Errorf("%s does not encode: %v", name, err)
			continue
		}
		got, _, _, _, _, err := GenerateParamsEncryptionSchemesFromBytes(b)
		if err != nil || got != name {
			t.Errorf("%s decodes as %q (%v)", name, got, err)
		}
	}
}

// TestFixedLengthListMatchesReadme: README.md's table "Signature schemes a
// chain may use" lists exactly the compiled schemes (its first column).
func TestFixedLengthListMatchesReadme(t *testing.T) {
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	i := strings.Index(doc, "### Signature schemes a chain may use")
	if i < 0 {
		t.Fatal("README.md has no section \"Signature schemes a chain may use\"")
	}
	section := doc[i:]
	if j := strings.Index(section[1:], "\n#"); j >= 0 {
		section = section[:j+1]
	}
	var readme []string
	for _, line := range strings.Split(section, "\n") {
		if !strings.HasPrefix(line, "| ") {
			continue
		}
		name := strings.TrimSpace(strings.Split(line, "|")[1])
		if name == "Scheme" || strings.HasPrefix(name, "---") {
			continue
		}
		readme = append(readme, name)
	}
	sort.Strings(readme)
	if strings.Join(readme, ",") != strings.Join(ProtocolSchemes(), ",") {
		t.Fatalf("README.md lists %d schemes %v,\nthe code %d %v", len(readme), readme,
			len(ProtocolSchemes()), ProtocolSchemes())
	}
}

func TestEveryProtocolSchemeHasKnownAnswer(t *testing.T) {
	for _, name := range ProtocolSchemes() {
		if !HasKnownAnswer(name) {
			t.Errorf("missing vector for %s", name)
		}
	}
}
