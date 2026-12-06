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
// block-0 encryption bytes of config/genesis_internal_tests.json.
func internalTestsGenesisHeader(t *testing.T) (string, string) {
	t.Helper()
	b, err := os.ReadFile("config/genesis_internal_tests.json")
	if err != nil {
		t.Fatal(err)
	}
	var g Genesis
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	// The shipped config predates the stage 2B identity rules (its operator
	// has one key), so its identities cannot be derived: the header is built
	// with a fixed operator and the merkle root of its transactions' bodies
	// under that operator. Only the scheme bytes depend on this round.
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

// The genesis header's scheme bytes, as of before GOV-04 fix round 1, for
// config/genesis_internal_tests.json (header built with a fixed operator,
// see internalTestsGenesisHeader): Falcon-padded-512 live, MAYO-2 with its
// pause byte 1 (derived from the live primary).
const (
	internalTestsHeaderHash = "d76533b44f97d96bcd4812339673d9a5fa3d2a9a16d792843d42b8ae7f0d4bbb"
	internalTestsHeaderEnc  = "46616c636f6e2d7061646465642d35313200000081030000010500009a020000004d41594f2d3200000000000000000000000000003013000018000000ba00000001"
)

// GOV-04 fix round 1: genesis's header schemes come from genesisSigNames,
// the source its key checks use, never the process configuration - and the
// bytes are those genesis always had, whatever the process runs.
func TestGOV04GenesisHeaderIndependentOfProcessConfig(t *testing.T) {
	check := func(when string) {
		t.Helper()
		h, enc := internalTestsGenesisHeader(t)
		if h != internalTestsHeaderHash || enc != internalTestsHeaderEnc {
			t.Fatalf("%s: genesis header %s / %s, want %s / %s", when, h, enc, internalTestsHeaderHash, internalTestsHeaderEnc)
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

// Equal public-key lengths in the two slots would make slot 2 unregistrable
// (a key's slot is told by its length): genesis refuses such defaults.
func TestGOV04GenesisRefusesSchemesOfOneKeyLength(t *testing.T) {
	if err := genesisSchemesRefusal("Falcon-padded-512", "Falcon-512"); err == nil {
		t.Fatal("genesis schemes of one public-key length were accepted")
	}
	n1, n2 := genesisSigNames()
	if err := genesisSchemesRefusal(n1, n2); err != nil {
		t.Fatalf("the compiled defaults were refused: %v", err)
	}
}
