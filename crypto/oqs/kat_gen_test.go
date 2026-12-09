package oqs

// Known answers of the signature schemes (stage 3E section 6, CRYPTOIMPL-05).
// The file testdata/kat.json is generated here, from this host's liboqs, and
// only under -update-oqs-kat:
//
//	unset GOROOT; /usr/local/go/bin/go test ./crypto/oqs -run TestGenerateKAT -update-oqs-kat
//
// Run it on a host whose liboqs is exactly the pinned release (PinnedRelease,
// CI's pin): every node checks the schemes in force against this file at
// start, so regenerating it decides which liboqs builds the network accepts.
// On any other version it refuses unless -oqs-kat-unpinned names the source
// the build was made from (recorded in the file's "source" field), e.g. a
// pre-release tree whose src/sig equals the release's.

import (
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"strings"
	"testing"
)

var updateOQSKAT = flag.Bool("update-oqs-kat", false,
	"regenerate testdata/kat.json from this host's liboqs; run only on liboqs exactly "+PinnedRelease)

var unpinnedKATSource = flag.String("oqs-kat-unpinned", "",
	"allow -update-oqs-kat on a liboqs that is not exactly "+PinnedRelease+"; the value (the source tree, e.g. a commit whose src/sig equals the release's) is recorded in kat.json")

const katPath = "testdata/kat.json"

// maxKATPubKeyBytes: schemes with a larger public key get no vector (the OV
// variants), so the embedded file stays small.
const maxKATPubKeyBytes = 64 << 10

// katEligibleSchemes are the schemes kat.json must hold a vector for: those of
// FixedLengthSignatureSchemes whose name fits a block header's scheme field
// (sigNameLength, 20 bytes - the only ones a chain can ever run), whose public
// key is at most 64 KiB, the OV variants excluded.
func katEligibleSchemes(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, name := range FixedLengthSignatureSchemes {
		if len(name) > sigNameLength || strings.HasPrefix(name, "OV-") {
			continue
		}
		var s Signature
		if err := s.Init(name, nil); err != nil {
			t.Fatalf("liboqs has no %s: %v", name, err)
		}
		pub := s.Details().LengthPublicKey
		s.Clean()
		if pub > maxKATPubKeyBytes {
			continue
		}
		out = append(out, name)
	}
	return out
}

func TestGenerateKAT(t *testing.T) {
	if !*updateOQSKAT {
		t.Skip("run with -update-oqs-kat to regenerate " + katPath)
	}
	v := OQSVersion()
	file := katFile{Liboqs: v}
	if v != PinnedRelease {
		if *unpinnedKATSource == "" {
			t.Fatalf("liboqs %s is not the pinned release %s: generate on %s, or name the source with -oqs-kat-unpinned", v, PinnedRelease, PinnedRelease)
		}
		file.Source = *unpinnedKATSource
		t.Logf("WARNING: generating known answers on liboqs %s, not the pinned release %s (source: %s)", v, PinnedRelease, file.Source)
	}
	for _, name := range katEligibleSchemes(t) { // sorted: the list is
		var s Signature
		if err := s.Init(name, nil); err != nil {
			t.Fatal(err)
		}
		pub, err := s.GenerateKeyPair()
		if err != nil {
			t.Fatal(err)
		}
		msg := []byte("QWID known answer v1: " + name)
		sig, err := s.Sign(msg)
		if err != nil {
			t.Fatal(err)
		}
		if len(sig) != s.Details().MaxLengthSignature {
			t.Fatalf("%s signed %d bytes, not its fixed %d", name, len(sig), s.Details().MaxLengthSignature)
		}
		s.Clean()
		digest, err := keygenDigest(name)
		if err != nil {
			t.Fatal(err)
		}
		file.Vectors = append(file.Vectors, katVector{
			KeygenDigest: digest,
			Scheme:       name,
			PubHex:       hex.EncodeToString(pub),
			MsgHex:       hex.EncodeToString(msg),
			SigHex:       hex.EncodeToString(sig),
		})
	}
	b, err := json.MarshalIndent(file, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(katPath, append(b, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %d known answers of liboqs %s to %s", len(file.Vectors), v, katPath)
}
