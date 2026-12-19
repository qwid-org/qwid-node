package genesis

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
)

// Stage 3E section 11 (DOCS-03, DOCS-01): the binary's protocol constants
// enter GenesisConfigDigest, so two builds that judge blocks differently give
// two ChainTags. The list is assembled here, in genesis: common cannot import
// params, core/evm or blocks (they import common), genesis imports them all.

// TestProtocolConstantsCanonical: the list is sorted bytewise, names each
// constant once, is printable ASCII, and its digest is the formula of
// common.ProtocolConstantsDigestOf.
func TestProtocolConstantsCanonical(t *testing.T) {
	lines := ProtocolConstants()
	if len(lines) == 0 {
		t.Fatal("empty list")
	}
	if !sort.StringsAreSorted(lines) {
		t.Fatal("the list is not sorted bytewise")
	}
	seen := map[string]bool{}
	for _, l := range lines {
		name, value, ok := strings.Cut(l, "=")
		if !ok || name == "" {
			t.Fatalf("line %q is not name=value", l)
		}
		if seen[name] {
			t.Fatalf("%s named twice", name)
		}
		seen[name] = true
		for i := 0; i < len(l); i++ {
			if l[i] < 0x20 || l[i] > 0x7e {
				t.Fatalf("line %q has byte %#x", l, l[i])
			}
		}
		if value == "" {
			t.Errorf("%s has no value", name)
		}
	}
	want, err := common.ProtocolConstantsDigestOf(lines)
	if err != nil {
		t.Fatal(err)
	}
	if ProtocolConstantsDigest() != want {
		t.Fatal("ProtocolConstantsDigest is not the digest of ProtocolConstants")
	}
}

// TestProtocolConstantsValues pins the values the design lists, read from the
// lines (so a constant changed in the code shows here as well as in the
// pinned ChainTag).
func TestProtocolConstantsValues(t *testing.T) {
	got := map[string]string{}
	for _, l := range ProtocolConstants() {
		n, v, _ := strings.Cut(l, "=")
		got[n] = v
	}
	enc := func(c *oqs.ConfigEnc) string {
		b, err := oqs.GenerateBytesFromParams(c.SigName, c.PubKeyLength, c.PrivateKeyLength, c.SignatureLength, c.IsPaused)
		if err != nil {
			t.Fatal(err)
		}
		if len(b) != 45 {
			t.Fatalf("scheme config is %d bytes, want 45", len(b))
		}
		return hex.EncodeToString(b)
	}
	want := map[string]string{
		"ProtocolVersion":                "3G-3",
		"EVMRules":                       "merge+berlin-acl+eip3860+eip6780+modexp-3e+ecrecover-fails+bn256-geth-1.17.11+dex-transfer-result",
		"MaxBlockTimeInterval":           "2000",
		"MaxBlockForwardInTime":          "15",
		"MinNumberOfBlocksInStake":       "36",
		"MaxActiveStakingNodes":          "128",
		"MaxTransactionsPerBlock":        "5000",
		"MaxTransactionInPool":           "50000",
		"DifficultyWindow":               "4",
		"DifficultyGain":                 "4",
		"DifficultyMaxStep":              "120",
		"MinDifficulty":                  "500",
		"MaxDifficulty":                  "12800",
		"AttestationBonusResolution":     "1000",
		"MaxAttestationBudgetBytes":      "524288",
		"MaxOracleProofBudgetBytes":      "4194304",
		"MaxOracleProofSize":             "1048576",
		"MaxOracleProofs":                "255",
		"MaxOracleProofBytes":            "16777216",
		"MaxGasUsagePerBlock":            "150000000",
		"DexTokenCallGas":                "210000",
		"ImplicitViewGas":                "50000",
		"TokenViewsPerDeploy":            "3",
		"DexViewsPerOrder":               "2",
		"MaxTokenTextBytes":              "64",
		"MaxTokenDecimals":               "18",
		"TokenSelectors":                 "06fdde03,313ce567,6afd307b,70a08231,95d89b41",
		"QwidOracleGas":                  "100",
		"MaxCodeSize":                    "24576",
		"MaxInitCodeSize":                "49152",
		"InitCodeWordGas":                "2",
		"ModExpMinGas":                   "500",
		"ModExpSmallComplexity":          "16",
		"ModExpLongExponentMultiplier":   "16",
		"MaxModExpLen":                   "1024",
		"EcrecoverGas":                   "3000",
		"HeldTxFeePerWeek":               "100000000",
		"MaxTransactionAgeBlocks":        "8640",
		"RandaoCommitExpiry":             "8640",
		"MaxActiveLocks":                 "8",
		"MaxForeignLocks":                "7",
		"LockExpiryCleanupPerBlock":      "64",
		"MaxLockBlocks":                  "15768000",
		"OperatorChangeDelayBlocks":      "8640",
		"MaxKeysPerIdentity":             "32",
		"MaxOraclesHeightDistance":       "64",
		"PolicyCancelMarker":             hex.EncodeToString([]byte("QWID_POLICY_CANCEL_V1")),
		"RecoveryCommitMaturityBlocks":   "60480",
		"SecondFactorKeyAgeBlocks":       "60480",
		"RecoveryBindDelayBlocks":        "360",
		"RecoveryBindExpiryBlocks":       "120960",
		"RecoveryBindWindowBlocks":       "231",
		"SchemeChangeSpacingBlocks":      "60480",
		"MaxPrimaryPubKeyHandshakeBytes": "15095",
		"MaxPrimarySchemeHandshakeBytes": "15215",
		"DefaultScheme1":                 enc(oqs.NewConfigEnc1()),
		"DefaultScheme2":                 enc(oqs.NewConfigEnc2()),
		"FixedLengthSignatureSchemes":    strings.Join(oqs.ProtocolSchemes(), ","),
	}
	for n, v := range want {
		if got[n] != v {
			t.Errorf("%s=%q, want %q", n, got[n], v)
		}
	}
	if n := len(strings.Split(got["FixedLengthSignatureSchemes"], ",")); n != 23 {
		t.Errorf("FixedLengthSignatureSchemes holds %d names, want 23", n)
	}
	domains := strings.Split(got["SigningDomains"], ",")
	if !sort.StringsAreSorted(domains) {
		t.Errorf("SigningDomains not sorted: %v", domains)
	}
	for _, d := range []string{
		common.KindTx, common.KindNonce, common.KindHeader, common.KindRPC, common.KindP2P,
		"QWID-opening-partner-v1", "QWID-NONCE-SIG2-v1", "QWID-key-pop-v1", "QWID-key-v2", "QWID-identity-v2", "qwid-address-open",
		"QWID-RANDAO-seed-v1", "qwid-recovery-secret", "QWID-NONCE-v1", "QWID-chain-v1",
	} {
		if !containsString(domains, d) {
			t.Errorf("SigningDomains lacks %q: %v", d, domains)
		}
	}
	for n := range got {
		if _, ok := want[n]; !ok && n != "SigningDomains" {
			t.Logf("listed beyond the design's values: %s=%s", n, got[n])
		}
	}
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// TestGenesisDigestIsV2: GenesisConfigDigest = H( LB("QWID-genesis-v2") ||
// H(canonical JSON, signature blanked) || ProtocolConstantsDigest ).
func TestGenesisDigestIsV2(t *testing.T) {
	g := pinnedGenesis()
	d, err := GenesisConfigDigest(g)
	if err != nil {
		t.Fatal(err)
	}
	g.Signature = ""
	js, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	pd := ProtocolConstantsDigest()
	want := h256(t, lb("QWID-genesis-v2"), h256(t, js), pd[:])
	if !bytes.Equal(d.GetBytes(), want) {
		t.Fatalf("digest %x, want %x", d.GetBytes(), want)
	}
}

// TestGenesisDigestChangesWithAConstant: one constant of another value -
// another binary - gives another digest and ChainTag for the same config.
func TestGenesisDigestChangesWithAConstant(t *testing.T) {
	g, err := Load(fixture3E)
	if err != nil {
		t.Fatal(err)
	}
	// The seam replaces the base (legacy) list; the v2 list is that list plus
	// its own lines (TestKeys12ConstantsInBothRuleSets), so judge the
	// fixture's legacy form.
	g.ConsensusRules = ""
	before, err := GenesisConfigDigest(g)
	if err != nil {
		t.Fatal(err)
	}
	lines := ProtocolConstants()
	for i, l := range lines {
		if strings.HasPrefix(l, "MaxTransactionsPerBlock=") {
			lines[i] = "MaxTransactionsPerBlock=5001"
		}
	}
	setProtocolConstantsForTest(t, lines)
	after, err := GenesisConfigDigest(g)
	if err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Fatal("a constant of another value left the genesis digest unchanged")
	}
	if !strings.Contains(strings.Join(ProtocolConstants(), "\n"), "MaxTransactionsPerBlock=5001") {
		t.Fatal("the seam did not take")
	}
}

// removedGenesisKeys are the dead genesis fields of stage 3E (rollout table):
// a config carrying any of them is refused, not silently ignored.
var removedGenesisKeys = []string{
	"difficulty_multiplier", "difficulty_change", "max_transactions_per_block",
	"max_transaction_in_pool", "attestation_bonus_denominator",
}

// TestGenesisHasNoTxCountOrPoolSize (section 11, DOCS-01; ruling R1): the
// block, pool and block-gas sizes are compiled; Load, ChainTagFromFile and
// DecodeConfig refuse a config carrying one of the removed keys, naming it
// and the procedure; the fixture (without them) loads.
func TestGenesisHasNoTxCountOrPoolSize(t *testing.T) {
	logger.InitLogger()
	raw, err := os.ReadFile(fixture3E)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range removedGenesisKeys {
		if _, ok := m[k]; ok {
			t.Fatalf("the fixture still carries %s", k)
		}
	}
	for _, k := range removedGenesisKeys {
		withKey := map[string]json.RawMessage{}
		for n, v := range m {
			withKey[n] = v
		}
		withKey[k] = json.RawMessage("10")
		b, err := json.Marshal(withKey)
		if err != nil {
			t.Fatal(err)
		}
		path := writeGenesisFile(t, b)
		check := func(what string, err error) {
			t.Helper()
			if err == nil || !strings.Contains(err.Error(), k) || !strings.Contains(err.Error(), "docs/genesis-procedure.md") {
				t.Errorf("%s of a config carrying %s: %v, want a refusal naming it and docs/genesis-procedure.md", what, k, err)
			}
			if err != nil && !errors.Is(err, ErrRemovedGenesisField) {
				t.Errorf("%s: %v is not ErrRemovedGenesisField", what, err)
			}
		}
		_, err = Load(path)
		check("Load", err)
		_, err = ChainTagFromFile(path)
		check("ChainTagFromFile", err)
		_, err = DecodeConfig(b)
		check("DecodeConfig", err)
	}
	g, err := Load(fixture3E)
	if err != nil {
		t.Fatalf("the fixture was refused: %v", err)
	}
	if err := applyGenesisParams(g); err != nil {
		t.Fatal(err)
	}
	if common.MaxTransactionsPerBlock != 5000 || common.MaxTransactionInPool != 50000 || common.MaxGasUsagePerBlock != 150000000 {
		t.Fatalf("sizes %d %d %d after applyGenesisParams", common.MaxTransactionsPerBlock,
			common.MaxTransactionInPool, common.MaxGasUsagePerBlock)
	}
}

// TestStartChainTagNamesProtocolDigest: a stored block 0 of another digest is
// refused with a message saying that the binary's protocol constants or the
// genesis.json differ, naming this binary's protocol digest.
func TestStartChainTagNamesProtocolDigest(t *testing.T) {
	g := pinnedGenesis()
	other := common.GetHashFromBytes(bytes.Repeat([]byte{0x5a}, 32))
	_, err := chainTagAtStart(g, storedDigest(other))
	if err == nil {
		t.Fatal("a stored block 0 of another digest was accepted")
	}
	pd := ProtocolConstantsDigest()
	for _, want := range []string{"protocol constants", hex.EncodeToString(pd[:])} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal lacks %q: %v", want, err)
		}
	}
}

// TestGenesisDefaultPrimaryHandshakeBound (ruling R10): the genesis default
// primary scheme obeys the two handshake bounds a voted primary obeys (the
// same function, blocks.PrimaryHandshakeBoundRefusal); the secondary has none.
func TestGenesisDefaultPrimaryHandshakeBound(t *testing.T) {
	for _, c := range []struct {
		primary, secondary string
		refused            bool
	}{
		{"OV-Is", "MAYO-2", true},                 // public key 412,160 > 15,131
		{"cross-rsdp-128-fast", "MAYO-2", true},   // 77 + 18,432 > 15,251
		{"cross-rsdp-128-small", "MAYO-2", false}, // 77 + 12,432
		{"Falcon-padded-512", "OV-Is", true},      // OV excluded in either slot
		{"Falcon-padded-512", "MAYO-2", false},    // the defaults
	} {
		err := genesisSchemesRefusal(c.primary, c.secondary)
		if c.refused != (err != nil) {
			t.Errorf("%s / %s: %v, want refused=%v", c.primary, c.secondary, err, c.refused)
			continue
		}
		if err != nil && !strings.Contains(err.Error(), "protocol roster") && !strings.Contains(err.Error(), "P2P handshake") {
			t.Errorf("%s / %s: %v does not name the handshake bound", c.primary, c.secondary, err)
		}
	}
	p1, p2 := genesisSigNames()
	if err := genesisSchemesRefusal(p1, p2); err != nil {
		t.Fatalf("the compiled defaults are refused: %v", err)
	}
}

// setProtocolConstantsForTest stands in another binary: the list is replaced
// by lines (sorted, then digested) until the test ends.
func setProtocolConstantsForTest(t testing.TB, lines []string) {
	t.Helper()
	savedLines, savedDigest := protocolLines, protocolDigest
	l := append([]string(nil), lines...)
	sort.Strings(l)
	d, err := common.ProtocolConstantsDigestOf(l)
	if err != nil {
		t.Fatal(err)
	}
	protocolLines, protocolDigest = l, d
	t.Cleanup(func() { protocolLines, protocolDigest = savedLines, savedDigest })
}
