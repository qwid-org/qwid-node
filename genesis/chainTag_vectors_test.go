package genesis

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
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

// updateChainTagVectors regenerates docs/chain-tag-vectors.md from the code -
// the ChainTag and protocol-constants section and every derived vector - and
// logs the new pinned digest and tag for TestChainTagOfPinnedConfig (stage 3E
// section 11: a deliberate change of a protocol constant or of the Genesis
// struct). Run it alone and with -v:
//
//	go test ./genesis -run TestChainTagVectorsDocumentMatchesCode -update-chain-tag-vectors -v
var updateChainTagVectors = flag.Bool("update-chain-tag-vectors", false,
	"rewrite docs/chain-tag-vectors.md from the code and print the pinned digest and ChainTag")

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
	return vals, fencedBlock(t, doc, "json")
}

// fencedBlock is the content of the first ```<kind> block of doc.
func fencedBlock(t *testing.T, doc, kind string) string {
	t.Helper()
	open := "```" + kind + "\n"
	i := strings.Index(doc, open)
	if i < 0 {
		t.Fatalf("no ```%s block in the document", kind)
	}
	rest := doc[i+len(open):]
	j := strings.Index(rest, "\n```")
	if j < 0 {
		t.Fatalf("unterminated ```%s block", kind)
	}
	return rest[:j]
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
	var recorded map[string][]byte
	if *updateChainTagVectors {
		writeChainTagSection(t)
		recorded = map[string][]byte{}
	}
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
		if recorded != nil {
			get(label, -1)
			recorded[label] = append([]byte(nil), want...)
			return
		}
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

	// 2. Protocol constants, digest (v2) and ChainTag.
	if got := fencedBlock(t, string(mustReadVectorsDoc(t)), "text"); got != strings.Join(ProtocolConstants(), "\n") {
		t.Fatalf("the protocol constants in the document are not this binary's:\ndoc:\n%s\ncode:\n%s",
			got, strings.Join(ProtocolConstants(), "\n"))
	}
	pd := ProtocolConstantsDigest()
	same("protocol_constants_digest", pd[:])
	digest, err := GenesisConfigDigest(pinnedGenesis())
	if err != nil {
		t.Fatal(err)
	}
	jsonHash := h256(t, marshalled)
	same("genesis_config_json_hash", jsonHash)
	digestPre := bytes.Join([][]byte{lb("QWID-genesis-v2"), jsonHash, pd[:]}, nil)
	same("genesis_config_digest_preimage", digestPre)
	if !bytes.Equal(h256(t, digestPre), digest.GetBytes()) {
		t.Fatal("digest is not H(LB(\"QWID-genesis-v2\") || H(canonical JSON) || protocol digest)")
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
	probe.TxData.OptData = append(append([]byte{}, opt...), lb("")...)
	if err := probe.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, h256(t, lb("QWID-NONCE-SIG2-v1"), tag[:], probe.Hash.GetBytes())) {
		t.Fatal("NonceSecondSignatureMessage drifted from H(LB(domain) || ChainTag || hash)")
	}

	// 5b. Real signatures under the document's construction: a transaction
	// signed with SignTx and a nonce signed with SignNonce verify against
	// H(LB(kind) || ChainTag || hash) for their own kind and not for the other
	// - a wrong kind in signTagged or in verify fails here.
	sw := vectorTestWallet(t)
	pub := sw.Account1.PublicKey.GetBytes()
	docMsg := func(kind string, hash []byte) []byte { return h256(t, lb(kind), tag[:], hash) }
	verifies := func(msg []byte, sig common.Signature) bool {
		return wallet.Verify(msg, sig.GetBytes(), pub, common.SigName(), common.SigName2(), false, false)
	}
	signedTx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sw.MainAddress, SendingTime: 1, Nonce: 1},
		TxData:  transactionsDefinition.TxData{Recipient: sw.MainAddress, Amount: 1},
		Height:  1, GasPrice: 1, GasUsage: 100000,
	}
	if err := signedTx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	if err := signedTx.SignTx(sw, true); err != nil {
		t.Fatal(err)
	}
	signedNonce := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sw.MainAddress, SendingTime: 1},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(1), OptData: opt},
		Height:  1,
	}
	if err := signedNonce.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	if err := signedNonce.SignNonce(sw, true); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name       string
		tx         transactionsDefinition.Transaction
		own, other string
	}{
		{"SignTx", signedTx, common.KindTx, common.KindNonce},
		{"SignNonce", signedNonce, common.KindNonce, common.KindTx},
	} {
		h := c.tx.Hash.GetBytes()
		if !verifies(docMsg(c.own, h), c.tx.Signature) {
			t.Errorf("%s: the signature does not verify against the document's %s message", c.name, c.own)
		}
		if verifies(docMsg(c.other, h), c.tx.Signature) {
			t.Errorf("%s: the signature verifies against the %s message too", c.name, c.other)
		}
		if verifies(h, c.tx.Signature) {
			t.Errorf("%s: the signature verifies against the bare hash", c.name)
		}
	}
	// And the verifiers judge by role: Verify takes the SignTx signature and
	// VerifyNonce the SignNonce one, neither the other's (the wallet's keys
	// registered, so the signatures are checked against them).
	withTempRegistry(t)
	defer account.SnapshotStateForTest()()
	for _, k := range []common.PubKey{sw.Account1.PublicKey, sw.Account2.PublicKey} {
		k.MainAddress = sw.MainAddress
		if err := blocks.StorePubKey(k); err != nil {
			t.Fatal(err)
		}
		if err := blocks.StorePubKeyInPatriciaTrie(k, common.SigName(), common.SigName2()); err != nil {
			t.Fatal(err)
		}
	}
	names := func() (string, string, bool, bool) { return common.SigName(), common.SigName2(), false, false }
	if !signedTx.Verify(names()) {
		t.Error("Verify refuses a transaction signed with SignTx")
	}
	if !signedNonce.VerifyNonce(names()) {
		t.Error("VerifyNonce refuses a nonce signed with SignNonce")
	}
	nonceSignedAsTx := signedNonce
	if err := nonceSignedAsTx.SignTx(sw, true); err != nil {
		t.Fatal(err)
	}
	if nonceSignedAsTx.VerifyNonce(names()) {
		t.Error("VerifyNonce accepts a nonce signed with the transaction kind")
	}
	txSignedAsNonce := signedTx
	if err := txSignedAsNonce.SignNonce(sw, true); err != nil {
		t.Fatal(err)
	}
	if txSignedAsNonce.Verify(names()) {
		t.Error("Verify accepts a transaction signed with the nonce kind")
	}

	// 5c. Address opening: H( LB("qwid-address-open") || LB(identity) ||
	// LB(newKey) || LB(next) || LB(spare) || LB(ChainTag) ).
	in := get("example_address_open_inputs", 4*common.AddressLength)
	var addrs [4]common.Address
	for i := range addrs {
		if err := addrs[i].Init(in[i*common.AddressLength : (i+1)*common.AddressLength]); err != nil {
			t.Fatal(err)
		}
	}
	openPre := lb("qwid-address-open")
	for i := range addrs {
		openPre = append(openPre, common.BytesToLenAndBytes(addrs[i].GetBytes())...)
	}
	openPre = append(openPre, common.BytesToLenAndBytes(tag[:])...)
	same("address_open_preimage", openPre)
	openMsg, err := common.AddressOpenMessage(addrs[0], addrs[1], addrs[2], addrs[3])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(openMsg, h256(t, openPre)) {
		t.Fatal("AddressOpenMessage drifted from H(address_open_preimage)")
	}
	same("address_open_message", openMsg)

	// 5d. Stage 2B: identity address, opening, address reveal, possession
	// proof, registration record and break entry (docs section "Identities
	// and key registration").
	checkKeyVectors(t, tag, get, same)

	// 6. Derived secrets, with an obviously fake seed.
	seed := get("example_fake_seed", 64)
	w := wallet.NewTestRecoveryWallet(seed, bytes.Repeat([]byte{1}, 32))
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

	if recorded != nil {
		rewriteVectorValues(t, recorded)
		t.Logf("docs/chain-tag-vectors.md regenerated; paste into genesis/chainTag_test.go:\n"+
			"\tpinnedDigestHex   = %q\n\tpinnedChainTagHex = %q", hex.EncodeToString(digest.GetBytes()),
			hex.EncodeToString(recorded["chain_tag"]))
		return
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

// vectorTestWallet is a wallet with a freshly generated primary key, for the
// real-signature checks of the vectors test.
func vectorTestWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("vector-test-password")
	acc, err := wallet.GenerateNewAccount(w, common.SigName())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account1 = acc
	acc2, err := wallet.GenerateNewAccount(w, common.SigName2())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account2 = acc2
	w.SetIdentityFromAccounts()
	return &w
}

func mustReadVectorsDoc(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(vectorsDoc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// writeChainTagSection (-update-chain-tag-vectors) rewrites the document's
// "## ChainTag" section - up to "## Signing messages" - from the code: the
// digest rule, the canonical JSON of the pinned config, the protocol
// constants of this binary and the vectors derived from them.
func writeChainTagSection(t *testing.T) {
	t.Helper()
	doc := string(mustReadVectorsDoc(t))
	const head, next = "## ChainTag\n", "## Signing messages\n"
	i, j := strings.Index(doc, head), strings.Index(doc, next)
	if i < 0 || j < i {
		t.Fatalf("the document has no %q section before %q", strings.TrimSpace(head), strings.TrimSpace(next))
	}
	g := pinnedGenesis()
	g.Signature = ""
	marshalled, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	pd := ProtocolConstantsDigest()
	jsonHash := h256(t, marshalled)
	digestPre := bytes.Join([][]byte{lb("QWID-genesis-v2"), jsonHash, pd[:]}, nil)
	digest, err := GenesisConfigDigest(pinnedGenesis())
	if err != nil {
		t.Fatal(err)
	}
	tag, err := ChainTagOf(pinnedGenesis())
	if err != nil {
		t.Fatal(err)
	}
	section := chainTagSectionText(string(marshalled), strings.Join(ProtocolConstants(), "\n"), map[string]string{
		"protocol_constants_digest":      hex.EncodeToString(pd[:]),
		"genesis_config_json_hash":       hex.EncodeToString(jsonHash),
		"genesis_config_digest_preimage": hex.EncodeToString(digestPre),
		"genesis_config_digest":          hex.EncodeToString(digest.GetBytes()),
		"chain_tag_preimage":             hex.EncodeToString(append(lb("QWID-chain-v1"), digest.GetBytes()...)),
		"chain_tag":                      hex.EncodeToString(tag[:]),
	})
	if err := os.WriteFile(vectorsDoc, []byte(doc[:i]+section+doc[j:]), 0o644); err != nil {
		t.Fatal(err)
	}
}

// chainTagSectionText is the generated "## ChainTag" section.
func chainTagSectionText(canonicalJSON, protocolLines string, v map[string]string) string {
	return "## ChainTag\n\n" +
		"```\n" +
		"ProtocolConstantsDigest = H( LB(\"QWID-protocol-v1\") || u32BE(n) || LB(line_1) || ... || LB(line_n) )\n" +
		"GenesisConfigDigest     = H( LB(\"QWID-genesis-v2\") || H(canonical JSON of the genesis config, \"signature\" set to \"\") || ProtocolConstantsDigest )\n" +
		"ChainTag                = H( LB(\"QWID-chain-v1\") || GenesisConfigDigest )     (32 bytes)\n" +
		"```\n\n" +
		"GenesisConfigDigest covers the config AND the binary's protocol constants (stage 3E): two builds\n" +
		"whose compiled consensus values differ give two ChainTags for one genesis.json, so operators compare\n" +
		"tags made with the same release binary (`go run ./cmd/genesisTool tag -genesis <file>` prints the tag\n" +
		"and the protocol digest).\n\n" +
		"The canonical JSON is Go's `encoding/json` marshal of the `genesis.Genesis`\n" +
		"struct (field order of the struct, `omitempty` fields absent when empty,\n" +
		"`[]byte` as base64, `<`, `>`, `&` escaped as `\\u003c`, `\\u003e`, `\\u0026`) with the\n" +
		"top-level `signature` field blanked. The digest covers this RE-MARSHAL, not the raw\n" +
		"bytes of the `genesis.json` file: whitespace and key order do not change it. A config\n" +
		"carrying a field stage 3E removed (`difficulty_multiplier`, `difficulty_change`,\n" +
		"`max_transactions_per_block`, `max_transaction_in_pool`, `attestation_bonus_denominator`)\n" +
		"is refused, not hashed. A tool that does not run Go must reproduce the marshal exactly (float\n" +
		"fields use Go's shortest representation; `2e-8` below is `reward_ratio`). The pinned config\n" +
		"below is the one pinned by `TestChainTagOfPinnedConfig`; its marshal, on one line, is:\n\n" +
		"```json\n" + canonicalJSON + "\n```\n\n" +
		"### Protocol constants\n\n" +
		"The compiled consensus values of the binary (`genesis.ProtocolConstants`), one line\n" +
		"`<name>=<value>` each, printable ASCII, sorted bytewise: integers in decimal, strings verbatim,\n" +
		"lists comma-joined in sorted order, scheme configs as the lowercase hex of their 33-byte header\n" +
		"encoding. `n` is the number of lines, `u32BE` a 4-byte big-endian integer. This binary's list:\n\n" +
		"```text\n" + protocolLines + "\n```\n\n" +
		"Changing a constant on purpose changes this list, the digests and every tagged vector below:\n" +
		"regenerate the document with\n" +
		"`go test ./genesis -run TestChainTagVectorsDocumentMatchesCode -update-chain-tag-vectors -v`\n" +
		"and paste the logged digest and tag into `genesis/chainTag_test.go`.\n\n" +
		"protocol_constants_digest: " + v["protocol_constants_digest"] + "\n" +
		"genesis_config_json_hash: " + v["genesis_config_json_hash"] + "\n" +
		"genesis_config_digest_preimage: " + v["genesis_config_digest_preimage"] + "\n" +
		"genesis_config_digest: " + v["genesis_config_digest"] + "\n" +
		"chain_tag_preimage: " + v["chain_tag_preimage"] + "\n" +
		"chain_tag: " + v["chain_tag"] + "\n\n"
}

// rewriteVectorValues (-update-chain-tag-vectors) replaces the value of each
// recorded "label: hex" line of the document.
func rewriteVectorValues(t *testing.T, recorded map[string][]byte) {
	t.Helper()
	doc := string(mustReadVectorsDoc(t))
	for label, v := range recorded {
		re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(label) + `:[ \t]+[0-9a-f]+[ \t]*$`)
		if n := len(re.FindAllStringIndex(doc, -1)); n != 1 {
			t.Fatalf("label %s appears %d times in the document", label, n)
		}
		doc = re.ReplaceAllLiteralString(doc, label+": "+hex.EncodeToString(v))
	}
	if err := os.WriteFile(vectorsDoc, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
}
