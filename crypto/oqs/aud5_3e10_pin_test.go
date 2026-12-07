package oqs

import (
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"testing"
)

// Stage 3E section 6 (CRYPTOIMPL-04): the liboqs version gate. Below the pin
// refuses; the pin with a suffix or a newer release warns and leaves the
// decision to the known answers; an unreadable version refuses.
func TestVersionGate(t *testing.T) {
	cases := []struct {
		v        string
		wantErr  bool
		wantWarn bool
	}{
		{"0.12.9", true, false},
		{"0.12.0", true, false},
		{"0.13.0", false, false},
		{"0.13.0-dev", false, true},
		{"0.13.0-rc1", false, true},
		{"0.13.1", false, true},
		{"0.14.0", false, true},
		{"1.0.0", false, true},
		{"garbage", true, false},
		{"", true, false},
		{"0.13", true, false},
		{"0.9.2", true, false},
		{"v0.13.0", true, false},
		{"0.14.0-rc1", false, true},
	}
	for _, c := range cases {
		w, err := CheckLiboqsVersion(c.v)
		if (err != nil) != c.wantErr {
			t.Errorf("%q: error %v, want error %v", c.v, err, c.wantErr)
		}
		if (w != "") != c.wantWarn {
			t.Errorf("%q: warning %q, want a warning %v", c.v, w, c.wantWarn)
		}
		if c.wantWarn && (!strings.Contains(w, c.v) || !strings.Contains(w, PinnedRelease)) {
			t.Errorf("%q: the warning %q does not name both versions", c.v, w)
		}
	}
	if _, err := CheckLiboqsVersion("0.12.9"); err == nil || err.Error() != "liboqs 0.12.9 is older than the pinned 0.13.0" {
		t.Errorf("below the pin: %v", err)
	}
}

// Every stored vector verifies on this liboqs, at the scheme's exact public
// key and signature lengths; every scheme a chain can run (the fixed-length
// list, names of at most 20 bytes, OV excluded) has one; nothing else does.
func TestKATVectorsVerify(t *testing.T) {
	table, err := knownAnswerTable()
	if err != nil {
		t.Fatal(err)
	}
	if len(table) == 0 {
		t.Fatal("kat.json holds no vector")
	}
	for _, name := range katEligibleSchemes(t) {
		if !HasKnownAnswer(name) {
			t.Errorf("%s has no known answer", name)
		}
	}
	// Each vector pins the scheme's consensus lengths (stage 3E section 5).
	for name, v := range table {
		sigLen, err := SignatureLengthOf(name)
		if err != nil || len(v.sig) != sigLen {
			t.Errorf("%s: vector signature %d bytes, SignatureLengthOf %d (%v)", name, len(v.sig), sigLen, err)
		}
		pubLen, err := PubKeyLength(name)
		if err != nil || len(v.pub) != pubLen {
			t.Errorf("%s: vector public key %d bytes, PubKeyLength %d (%v)", name, len(v.pub), pubLen, err)
		}
	}
	var names []string
	for name := range table {
		names = append(names, name)
		if !IsFixedLengthSignatureScheme(name) {
			t.Errorf("kat.json holds %s, which is not a fixed-length scheme", name)
		}
		if strings.HasPrefix(name, "OV-") {
			t.Errorf("kat.json holds the OV variant %s", name)
		}
	}
	sort.Strings(names)
	ResetKnownAnswersForTest()
	t.Cleanup(ResetKnownAnswersForTest)
	if err := EnsureKnownAnswer(names...); err != nil {
		t.Fatal(err)
	}
	if HasKnownAnswer("OV-Is") || HasKnownAnswer("Falcon-512") || HasKnownAnswer("") {
		t.Error("HasKnownAnswer answers true for a scheme without a vector")
	}
}

// A one-bit change of a stored signature fails verification, at its first,
// middle and last byte; a stored vector whose signature is the flipped one is
// refused by EnsureKnownAnswer naming the scheme, with the operator's step.
func TestFlippedKATSignatureFails(t *testing.T) {
	table, err := knownAnswerTable()
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range table {
		for _, at := range []int{0, len(v.sig) / 2, len(v.sig) - 1} {
			if verifyKnownAnswer(name, v.pub, v.msg, flipBit(v.sig, at)) {
				t.Errorf("%s: the signature with a bit of byte %d flipped verifies", name, at)
			}
		}
		restore := FailKnownAnswerForTest(name)
		err := EnsureKnownAnswer(name)
		restore()
		if err == nil || err.Error() != "this liboqs does not implement "+name+" as the pinned release does - install liboqs 0.13.0 and restart" {
			t.Errorf("%s: a tampered vector gave %v", name, err)
		}
	}
}

// The known answer checks the algorithm, not only the sizes: a signature that
// does not belong to the message (as one by another scheme of equal sizes,
// MAYO round 1 against round 2, would not) is refused naming the scheme.
func TestKATDetectsWrongAlgorithm(t *testing.T) {
	table, err := knownAnswerTable()
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range table {
		other := append([]byte("another message: "), v.msg...)
		restore := overrideKnownAnswer(name, knownAnswer{pub: v.pub, msg: other, sig: v.sig})
		err := EnsureKnownAnswer(name)
		restore()
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: a signature of another message gave %v", name, err)
		}
	}
	// Lengths are pinned too: a vector whose key is not the scheme's length
	// is refused, never passed.
	v := table["MAYO-2"]
	restore := overrideKnownAnswer("MAYO-2", knownAnswer{pub: v.pub[1:], msg: v.msg, sig: v.sig})
	defer restore()
	if err := EnsureKnownAnswer("MAYO-2"); err == nil {
		t.Error("a vector of another public-key length passed")
	}
}

// Ruling R11: the check is memoised per process and scheme. A second ask does
// not verify again, a failure stays the answer and becomes the sticky
// refusal, and the failure hook runs once.
func TestKnownAnswerMemoised(t *testing.T) {
	ResetKnownAnswersForTest()
	t.Cleanup(ResetKnownAnswersForTest)
	before := KnownAnswerVerificationsForTest()
	if err := EnsureKnownAnswer("MAYO-2", "MAYO-2"); err != nil {
		t.Fatal(err)
	}
	if err := EnsureKnownAnswer("MAYO-2"); err != nil {
		t.Fatal(err)
	}
	if got := KnownAnswerVerificationsForTest() - before; got != 1 {
		t.Fatalf("MAYO-2 verified %d times, want once", got)
	}
	if KnownAnswerRefusal() != nil {
		t.Fatal("a refusal with nothing failed")
	}

	restore := FailKnownAnswerForTest("ML-DSA-44")
	t.Cleanup(restore)
	var stops int
	old := katOnFailure.Load()
	f := func(error) { stops++ }
	katOnFailure.Store(&f)
	t.Cleanup(func() { katOnFailure.Store(old) })
	before = KnownAnswerVerificationsForTest()
	first := EnsureKnownAnswer("ML-DSA-44")
	second := EnsureKnownAnswer("ML-DSA-44")
	if first == nil || second == nil || first.Error() != second.Error() {
		t.Fatalf("a failure did not stay the answer: %v, %v", first, second)
	}
	if got := KnownAnswerVerificationsForTest() - before; got != 1 {
		t.Fatalf("the failing vector was verified %d times, want once", got)
	}
	if stops != 1 {
		t.Fatalf("the failure hook ran %d times, want once", stops)
	}
	var kae *KnownAnswerError
	if r := KnownAnswerRefusal(); !errors.As(r, &kae) || kae.Scheme != "ML-DSA-44" {
		t.Fatalf("sticky refusal %v", r)
	}
	// Another scheme still passes, the refusal stays the first failure's.
	if err := EnsureKnownAnswer("MAYO-2"); err != nil {
		t.Fatal(err)
	}
	if !errors.As(KnownAnswerRefusal(), &kae) || kae.Scheme != "ML-DSA-44" {
		t.Fatal("the refusal moved")
	}
}

// A scheme without a vector passes with a warning (the producer does not
// propose it); EnsureKnownAnswer counts its calls for the install test.
func TestSchemeWithoutVectorPasses(t *testing.T) {
	before := KnownAnswerChecksForTest()
	if err := EnsureKnownAnswer("OV-Is"); err != nil {
		t.Fatalf("a scheme without a vector: %v", err)
	}
	if KnownAnswerChecksForTest() != before+1 {
		t.Error("EnsureKnownAnswer was not counted")
	}
	if KnownAnswerRefusal() != nil {
		t.Error("a scheme without a vector set the refusal")
	}
}

func flipBit(b []byte, at int) []byte {
	out := append([]byte(nil), b...)
	out[at] ^= 1
	return out
}

func TestKATFileIsCanonicalHex(t *testing.T) {
	f, err := decodeKATFile(katJSON)
	if err != nil {
		t.Fatal(err)
	}
	if !sort.SliceIsSorted(f.Vectors, func(i, j int) bool { return f.Vectors[i].Scheme < f.Vectors[j].Scheme }) {
		t.Error("kat.json is not sorted by scheme")
	}
	for _, v := range f.Vectors {
		for _, h := range []string{v.PubHex, v.MsgHex, v.SigHex} {
			if b, err := hex.DecodeString(h); err != nil || hex.EncodeToString(b) != h {
				t.Errorf("%s: field is not lower-case hex", v.Scheme)
			}
		}
	}
}
