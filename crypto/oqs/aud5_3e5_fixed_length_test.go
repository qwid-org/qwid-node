package oqs

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// fixedLengthSchemeCount is the size of the compiled list: the 54
// fixed-length schemes of liboqs 0.13.0 less the 21 whose name does not fit a
// block header's scheme-name field (stage 3E section 5, ruling R9).
const fixedLengthSchemeCount = 33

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
// scheme name in a 20-byte field, and GenerateBytesFromParams refuses a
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
