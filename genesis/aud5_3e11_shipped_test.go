package genesis

import (
	"bytes"
	"encoding/hex"
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/blake2b"
	"github.com/qwid-org/qwid-node/logger"
)

const shippedGenesis = "config/genesis.json"

// TestShippedGenesisIs3E: the shipped genesis.json is a signed config of the
// stage 3E shape - it decodes without a removed field, its parameters apply,
// its ChainTag computes and its signatures verify as a node verifies them.
// The shipped file is the owner's SIGNED config of the same shape, signed again
// for each protocol version and each new genesis (docs/genesis-procedure.md):
// the test skips while the file is signed under an earlier protocol digest (or
// is a pre-3E config, which this version refuses) and runs in full once the
// owner signs it with this build.
func TestShippedGenesisIs3E(t *testing.T) {
	logger.InitLogger()
	raw, err := os.ReadFile(shippedGenesis)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(`"difficulty_multiplier"`)) {
		t.Skip("shipped genesis.json is a pre-3E config; the owner's signed config of the 3E shape replaces it (docs/genesis-procedure.md)")
	}
	g, err := DecodeConfig(raw)
	if err != nil {
		t.Fatalf("the shipped genesis.json does not decode: %v", err)
	}
	if namesAccountsBefore3G1(g) {
		t.Skipf("the shipped genesis.json names its staking accounts by the key ids of before protocol 3G-1 (an address is now the identity of key ids that name their scheme); "+
			"live again once the owner writes the new addresses (go run ./cmd/genesisTool keys) and signs it for this binary (docs/genesis-procedure.md), protocol %s",
			common.ProtocolVersion)
	}
	if err := applyGenesisParams(g); err != nil {
		t.Fatalf("the shipped genesis.json's parameters are refused: %v", err)
	}
	tag, err := ChainTagOf(g)
	if err != nil {
		t.Fatal(err)
	}
	common.SetChainTagForTest(t, tag)
	op, _, err := deriveGenesisIdentities(g)
	if err != nil {
		t.Fatal(err)
	}
	if g.Signature == "" {
		t.Fatal("the shipped genesis.json is not signed")
	}
	if err := verifyAsNode(g, op); err != nil {
		if signedUnderProtocol(t, g, op, shippedProtocolDigestHex) {
			t.Skipf("the shipped genesis.json is signed for the protocol digest %s of protocol 3G-1 (the audit 2026-12-15 rules - the pause key quorum, operator keys by scheme name, commitment changes by the current key - bumped ProtocolVersion to %s); "+
				"live again once the owner re-signs it for this binary (go run ./cmd/genesisTool sign, docs/genesis-procedure.md)",
				shippedProtocolDigestHex, common.ProtocolVersion)
		}
		t.Fatalf("the shipped genesis.json's signatures do not verify: %v", err)
	}
}

// previousProtocolDigestHex is genesis.ProtocolConstantsDigest() of protocol
// 3F-2, the one the prover fixtures were made under (the Rust prover pins it
// too, ethereum/sale/prover/header/src/genesis.rs). Only to recognise them;
// drop it with the skips that use it once the owner re-signs for this
// protocol.
const previousProtocolDigestHex = "e19299010804ec06a6e1a1ec78d3298c6a8f6ddca72fc437a035ffe98888a77a"

// shippedProtocolDigestHex is genesis.ProtocolConstantsDigest() of protocol
// 3G-1 (consensus_rules v2), the one the shipped genesis.json is signed under. Only to recognise
// it; drop it with the skip once the owner re-signs for this protocol.
const shippedProtocolDigestHex = "91e789d9057f37a2d240cf0f46d4dd9edf61e14964031185e531836ec4a42ae3"

// withProtocolDigest runs f with the protocol digest set to d.
func withProtocolDigest(t *testing.T, d [32]byte, f func()) {
	t.Helper()
	saved := protocolDigest
	defer func() { protocolDigest = saved }()
	protocolDigest = d
	f()
}

func previousProtocolDigest(t *testing.T) [32]byte {
	t.Helper()
	return protocolDigestFromHex(t, previousProtocolDigestHex)
}

func protocolDigestFromHex(t *testing.T, h string) [32]byte {
	t.Helper()
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != 32 {
		t.Fatalf("protocol digest %q: %v", h, err)
	}
	return [32]byte(b)
}

// signedUnderProtocol: g's signatures verify as the node verifies them when
// this binary's protocol digest is replaced by digestHex - a config signed
// before the bump, not a bad one.
func signedUnderProtocol(t *testing.T, g Genesis, op genesisIdentity, digestHex string) (ok bool) {
	t.Helper()
	// A consensus_rules v2 config takes its digest from protocolDigestV2.
	savedV2 := protocolDigestV2
	defer func() { protocolDigestV2 = savedV2 }()
	if g.ConsensusRules == common.ConsensusRulesV2 {
		protocolDigestV2 = protocolDigestFromHex(t, digestHex)
	}
	withProtocolDigest(t, protocolDigestFromHex(t, digestHex), func() {
		tag, err := ChainTagOf(g)
		if err != nil {
			return
		}
		common.SetChainTagForTest(t, tag)
		ok = verifyAsNode(g, op) == nil
	})
	return ok
}

// namesAccountsBefore3G1: every staking account of g is the identity its two
// keys made BEFORE protocol 3G-1 - key id = BLAKE2b-160 of the key bytes,
// identity domain "QWID-identity-v1" - and none is the identity they make
// now. Only to recognise the owner's config signed for an earlier protocol.
func namesAccountsBefore3G1(g Genesis) bool {
	h160 := func(parts ...[]byte) []byte {
		h, err := blake2b.New160(nil)
		if err != nil {
			return nil
		}
		for _, p := range parts {
			h.Write(p)
		}
		return h.Sum(nil)
	}
	if len(g.StakedBalances) == 0 {
		return false
	}
	for _, s := range g.StakedBalances {
		k1, err1 := hex.DecodeString(s.PubKey)
		k2, err2 := hex.DecodeString(s.PubKey2)
		if err1 != nil || err2 != nil {
			return false
		}
		old := h160(common.BytesToLenAndBytes([]byte("QWID-identity-v1")), h160(k1), h160(k2))
		if hex.EncodeToString(old) != s.Account {
			return false
		}
	}
	return true
}
