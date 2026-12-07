package oqs

import (
	"encoding/hex"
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
	if err := CheckKnownAnswers(names...); err != nil {
		t.Fatal(err)
	}
	if HasKnownAnswer("OV-Is") || HasKnownAnswer("Falcon-512") || HasKnownAnswer("") {
		t.Error("HasKnownAnswer answers true for a scheme without a vector")
	}
}

// A one-bit change of a stored signature fails verification, at its first,
// middle and last byte; a table whose stored signature is the flipped one is
// refused by CheckKnownAnswers naming the scheme.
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
		tampered := map[string]knownAnswer{name: {pub: v.pub, msg: v.msg, sig: flipBit(v.sig, len(v.sig)/2)}}
		err := checkKnownAnswersIn(tampered, name)
		if err == nil || err.Error() != "this liboqs does not implement "+name+" as the pinned release does - install liboqs 0.13.0" {
			t.Errorf("%s: a tampered table gave %v", name, err)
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
		swapped := map[string]knownAnswer{name: {pub: v.pub, msg: other, sig: v.sig}}
		err := checkKnownAnswersIn(swapped, name)
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: a signature of another message gave %v", name, err)
		}
	}
	// Lengths are pinned too: a vector whose key is not the scheme's length
	// is refused, never passed.
	v := table["MAYO-2"]
	short := map[string]knownAnswer{"MAYO-2": {pub: v.pub[1:], msg: v.msg, sig: v.sig}}
	if err := checkKnownAnswersIn(short, "MAYO-2"); err == nil {
		t.Error("a vector of another public-key length passed")
	}
}

// A scheme without a vector passes with a warning (the producer does not
// propose it); CheckKnownAnswers counts its calls for the install test.
func TestSchemeWithoutVectorPasses(t *testing.T) {
	before := KnownAnswerChecksForTest()
	if err := CheckKnownAnswers("OV-Is"); err != nil {
		t.Fatalf("a scheme without a vector: %v", err)
	}
	if KnownAnswerChecksForTest() != before+1 {
		t.Error("CheckKnownAnswers was not counted")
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
