package genesis

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// internalTestsGenesisHeader is the unsigned genesis header hash and
// block-0 encryption bytes of the genesis test fixture (fixture3E).
func internalTestsGenesisHeader(t *testing.T) (string, string) {
	t.Helper()
	b, err := os.ReadFile(fixture3E)
	if err != nil {
		t.Fatal(err)
	}
	var g Genesis
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	// The header is built with a fixed operator and the merkle root of the
	// config's transactions' bodies under that operator, so the test needs no
	// wallet. Only the scheme bytes depend on this round.
	op := common.Address{}
	hashes := [][]byte{}
	for i, genTx := range g.Transactions {
		recipient, err := genesisRecipient(genTx)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := buildGenesisTransaction(op, recipient, genTx, int64(i), g.Timestamp)
		if err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, tx.Hash.GetBytes())
	}
	root, err := genesisMerkleRoot(hashes)
	if err != nil {
		t.Fatal(err)
	}
	bb, err := genesisBaseBlock(g, op, root)
	if err != nil {
		t.Fatal(err)
	}
	h, err := bb.BaseHeader.CalcHash()
	if err != nil {
		t.Fatal(err)
	}
	return h.GetHex(), hex.EncodeToString(append(append([]byte{}, bb.BaseHeader.Encryption1...), bb.BaseHeader.Encryption2...))
}

// The genesis header's scheme bytes, as of before GOV-04 fix round 1:
// Falcon-padded-512 live, MAYO-2 with its pause byte 1 (derived from the live
// primary). They do not depend on the config file. The header HASH does (date,
// transactions), so it is not a constant: the shipped config is replaced at
// every restart of the network, and the test compares the hash of a fresh
// process with the hash under another process configuration.
const (
	internalTestsHeaderEnc = "46616c636f6e2d7061646465642d35313200000000000000000000000000000081030000010500009a020000004d41594f2d3200000000000000000000000000000000000000000000000000003013000018000000ba00000001"
)

// GOV-04 fix round 1: genesis's header schemes come from genesisSigNames,
// the source its key checks use, never the process configuration - and the
// bytes are those genesis always had, whatever the process runs.
func TestGOV04GenesisHeaderIndependentOfProcessConfig(t *testing.T) {
	wantHash, _ := internalTestsGenesisHeader(t)
	check := func(when string) {
		t.Helper()
		h, enc := internalTestsGenesisHeader(t)
		if h != wantHash || enc != internalTestsHeaderEnc {
			t.Fatalf("%s: genesis header %s / %s, want %s / %s", when, h, enc, wantHash, internalTestsHeaderEnc)
		}
	}
	check("fresh process")
	other, err := oqs.GenerateEncConfig("Falcon-1024")
	if err != nil {
		t.Skipf("liboqs has no Falcon-1024: %v", err)
	}
	p, pl, ppriv, psig, pp := common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), common.IsPaused()
	t.Cleanup(func() { common.SetEncryption(p, pl, ppriv, psig, pp, true) })
	common.SetEncryption(other.SigName, other.PubKeyLength, other.PrivateKeyLength, other.SignatureLength, true, true)
	check("process on another, paused primary")
}

// A key's slot is told by its scheme's name: genesis refuses one scheme in
// both slots, and accepts two schemes of one key length (protocol 3G-1) - a
// chain may start on hash-based signatures alone.
func TestGOV04GenesisRefusesOneSchemeInBothSlots(t *testing.T) {
	if err := genesisSchemesRefusal("ML-DSA-44", "ML-DSA-44"); err == nil {
		t.Fatal("one scheme in both genesis slots was accepted")
	}
	if err := genesisSchemesRefusal("Dilithium2", "ML-DSA-44"); err != nil {
		t.Fatalf("two schemes of one key length were refused: %v", err)
	}
	if err := genesisSchemesRefusal("SPHINCS+-SHA2-128s-simple", "SPHINCS+-SHAKE-128s-simple"); err != nil {
		t.Fatalf("the two SPHINCS+ 128s variants were refused as genesis schemes: %v", err)
	}
	n1, n2 := genesisSigNames()
	if err := genesisSchemesRefusal(n1, n2); err != nil {
		t.Fatalf("the compiled defaults were refused: %v", err)
	}
}
