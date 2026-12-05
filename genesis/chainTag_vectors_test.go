package genesis

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// The vectors document (docs/chain-tag-vectors.md) is what an independent
// wallet implementation checks itself against. This test parses every value
// out of it and recomputes it with the real code, so neither the document nor
// the code can drift alone. It lives in package genesis (internal test): the
// pinned config of chainTag_test.go is here, and genesis already imports
// blocks, wallet and transactionsDefinition, so no import cycle arises.

const vectorsDoc = "../docs/chain-tag-vectors.md"

var vectorLine = regexp.MustCompile(`(?m)^([a-z0-9_]+):[ \t]+([0-9a-f]+)[ \t]*$`)

func parseVectors(t *testing.T) (map[string][]byte, string) {
	t.Helper()
	raw, err := os.ReadFile(vectorsDoc)
	if err != nil {
		t.Fatalf("the vectors document is missing: %v", err)
	}
	doc := string(raw)
	vals := map[string][]byte{}
	for _, m := range vectorLine.FindAllStringSubmatch(doc, -1) {
		if _, dup := vals[m[1]]; dup {
			t.Fatalf("label %s appears twice in the document", m[1])
		}
		b, err := hex.DecodeString(m[2])
		if err != nil {
			t.Fatalf("label %s: %v", m[1], err)
		}
		vals[m[1]] = b
	}
	// The canonical JSON is the first ```json block.
	const open = "```json\n"
	i := strings.Index(doc, open)
	if i < 0 {
		t.Fatal("no ```json block in the document")
	}
	rest := doc[i+len(open):]
	j := strings.Index(rest, "\n```")
	if j < 0 {
		t.Fatal("unterminated ```json block")
	}
	return vals, rest[:j]
}

func h256(t *testing.T, parts ...[]byte) []byte {
	t.Helper()
	h, err := common.CalcHashToByte(bytes.Join(parts, nil))
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func lb(s string) []byte { return common.BytesToLenAndBytes([]byte(s)) }

func TestChainTagVectorsDocumentMatchesCode(t *testing.T) {
	vals, canonical := parseVectors(t)
	used := map[string]bool{}
	get := func(label string, n int) []byte {
		t.Helper()
		v, ok := vals[label]
		if !ok {
			t.Fatalf("label %s is missing from the document", label)
		}
		used[label] = true
		if n >= 0 && len(v) != n {
			t.Fatalf("label %s is %d bytes, want %d", label, len(v), n)
		}
		return v
	}
	same := func(label string, want []byte) {
		t.Helper()
		got := get(label, len(want))
		if !bytes.Equal(got, want) {
			t.Errorf("%s: document %x, code %x", label, got, want)
		}
	}

	// 1. Canonical JSON of the pinned config, exactly what the digest hashes.
	g := pinnedGenesis()
	g.Signature = ""
	marshalled, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	if canonical != string(marshalled) {
		t.Fatalf("the canonical JSON in the document is not the marshal of the pinned config:\ndoc:  %s\ncode: %s", canonical, marshalled)
	}

	// 2. Digest and ChainTag.
	digest, err := GenesisConfigDigest(pinnedGenesis())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(h256(t, marshalled), digest.GetBytes()) {
		t.Fatal("digest is not H(canonical JSON)")
	}
	same("genesis_config_digest", digest.GetBytes())
	tag, err := ChainTagOf(pinnedGenesis())
	if err != nil {
		t.Fatal(err)
	}
	same("chain_tag_preimage", append(lb("QWID-chain-v1"), digest.GetBytes()...))
	same("chain_tag", tag[:])
	common.SetChainTagForTest(t, tag)

	// 3. Signing messages: H( LB(kind) || ChainTag || hash ).
	for _, c := range []struct{ name, kind string }{
		{"tx", common.KindTx}, {"nonce", common.KindNonce}, {"header", common.KindHeader},
	} {
		hash := get("example_"+c.name+"_hash", 32)
		same(c.name+"_signing_preimage", bytes.Join([][]byte{lb(c.kind), tag[:], hash}, nil))
		msg, err := common.SigningMessage(c.kind, hash)
		if err != nil {
			t.Fatal(err)
		}
		same(c.name+"_signing_message", msg)
	}

	// The header message through the real header code: the example header
	// hash is H(bytes without the signature); a real header must give the
	// same construction.
	bh := blocks.BaseHeader{Height: 5, Difficulty: 3}
	hh := h256(t, bh.GetBytesWithoutSignature())
	wantHeader, err := common.SigningMessage(common.KindHeader, hh)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := bh.HeaderSigningMessage(); err != nil || !bytes.Equal(got, wantHeader) {
		t.Fatalf("HeaderSigningMessage drifted from SigningMessage(KindHeader, H(header bytes)): %x, %v", got, err)
	}

	// 4. Signed RPC request: hash = H(LB(line) || guard), message = tagged.
	req := get("example_rpc_request_and_guard", -1)
	same("rpc_request_hash", h256(t, req))
	rpcMsg, err := wallet.RPCSigningMessage(req)
	if err != nil {
		t.Fatal(err)
	}
	same("rpc_signing_message", rpcMsg)
	same("rpc_signing_preimage", bytes.Join([][]byte{lb(common.KindRPC), tag[:], h256(t, req)}, nil))
	if len(req) < 4+common.RPCGuardLength {
		t.Fatal("example RPC request too short to hold a guard")
	}

	// 5. Nonce second signature: H( LB("QWID-NONCE-SIG2-v1") || ChainTag || hash ),
	// hash = hash of the nonce with its second-signature field empty.
	core := get("example_nonce_core_hash", 32)
	same("second_signature_preimage", bytes.Join([][]byte{lb("QWID-NONCE-SIG2-v1"), tag[:], core}, nil))
	same("second_signature_message", h256(t, lb("QWID-NONCE-SIG2-v1"), tag[:], core))
	// The real function builds the same construction from a real nonce.
	opt := make([]byte, 8+32+16)
	opt = append(opt, lb("")...)
	opt = append(opt, lb("")...)
	nonce := transactionsDefinition.Transaction{}
	nonce.TxData.OptData = append(opt, lb("x")...)
	got, err := transactionsDefinition.NonceSecondSignatureMessage(nonce)
	if err != nil {
		t.Fatal(err)
	}
	probe := nonce
	probe.TxData.OptData = opt
	probe.TxData.OptData = append(append([]byte{}, opt...), lb("")...)
	if err := probe.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, h256(t, lb("QWID-NONCE-SIG2-v1"), tag[:], probe.Hash.GetBytes())) {
		t.Fatal("NonceSecondSignatureMessage drifted from H(LB(domain) || ChainTag || hash)")
	}

	// 6. Derived secrets, with an obviously fake seed.
	seed := get("example_fake_seed", 64)
	pub := bytes.Repeat([]byte{1}, 32)
	w := wallet.NewTestRecoveryWallet(seed, pub)
	main := w.MainAddress.GetBytes()
	same("example_main_address", main)
	var n0 [4]byte
	binary.BigEndian.PutUint32(n0[:], 0)
	same("recovery_secret_preimage", bytes.Join([][]byte{lb("qwid-recovery-secret"), tag[:], common.BytesToLenAndBytes(seed), main, n0[:]}, nil))
	s0, err := w.RecoverySecret(0)
	if err != nil {
		t.Fatal(err)
	}
	same("recovery_secret_n0", s0)
	same("randao_seed_preimage", bytes.Join([][]byte{lb("QWID-RANDAO-seed-v1"), tag[:], common.BytesToLenAndBytes(seed), common.GetByteInt64(10)}, nil))
	r10, err := w.RandaoSeed(10)
	if err != nil {
		t.Fatal(err)
	}
	same("randao_seed_height_10", r10)

	// A different network gives different values for the same example input.
	other := tag
	other[0] ^= 1
	common.SetChainTagForTest(t, other)
	if m, _ := common.SigningMessage(common.KindTx, get("example_tx_hash", 32)); bytes.Equal(m, get("tx_signing_message", 32)) {
		t.Fatal("the tx signing message does not depend on the ChainTag")
	}

	// Every labelled value of the document is checked; none is decoration.
	var stray []string
	for l := range vals {
		if !used[l] {
			stray = append(stray, l)
		}
	}
	sort.Strings(stray)
	if len(stray) > 0 {
		t.Fatalf("labels in the document that no check covers: %v", stray)
	}
}
