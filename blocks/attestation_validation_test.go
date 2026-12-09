package blocks

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// attestationBlock is a child of a parent at height 99 whose hash is
// parentHash, produced for delegated account 1, carrying atts.
func attestationBlock(t *testing.T, atts ...[]byte) (Block, Block) {
	t.Helper()
	parent := parentAt(t, 99)
	parent.BlockHash = common.Hash{0x11}
	blk := childOf(parent)
	blk.BaseBlock.BaseHeader.PreviousHash = parent.BlockHash
	blk.BaseBlock.BaseHeader.DelegatedAccount = common.GetDelegatedAccountAddress(1)
	blk.BaseBlock.BaseHeader.Encryption1 = parent.BaseBlock.BaseHeader.Encryption1
	blk.BaseBlock.BaseHeader.Encryption2 = parent.BaseBlock.BaseHeader.Encryption2
	blk.BaseBlock.Attestations = atts
	return blk, parent
}

func TestAuthenticateAttestationsAcceptsAFreshSignedNonce(t *testing.T) {
	logger.InitLogger()
	withAttestationsEnabled(t)
	k := registeredStageBKey(t)
	blk, parent := attestationBlock(t, attestationFor(t, k, 5, 100, common.Hash{0x11}))
	if err := AuthenticateAttestations(blk, parent, parent.GetHeader().Height); err != nil {
		t.Fatalf("a fresh, signed attestation was refused: %v", err)
	}
}

func TestAuthenticateAttestationsRefusals(t *testing.T) {
	logger.InitLogger()
	withAttestationsEnabled(t)
	k := registeredStageBKey(t)
	good := attestationFor(t, k, 5, 100, common.Hash{0x11})
	forged := append([]byte{}, good...)
	forged[len(forged)-30] ^= 0xff // inside the signature
	cases := map[string]struct {
		atts [][]byte
		want string
	}{
		"another height":   {[][]byte{attestationFor(t, k, 5, 99, common.Hash{0x11})}, "not a nonce for height"},
		"another parent":   {[][]byte{attestationFor(t, k, 5, 100, common.Hash{0x22})}, "not a nonce for height"},
		"the same account": {[][]byte{good, attestationFor(t, k, 5, 100, common.Hash{0x11})}, "repeats"},
		"the producer's":   {[][]byte{attestationFor(t, k, 1, 100, common.Hash{0x11})}, "producer's own"},
		"a bad signature":  {[][]byte{forged}, "signature"},
		"not a nonce":      {[][]byte{{1, 2, 3}}, "decode"},
	}
	for name, c := range cases {
		blk, parent := attestationBlock(t, c.atts...)
		err := AuthenticateAttestations(blk, parent, parent.GetHeader().Height)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("an attestation with %s: err = %v, want one mentioning %q", name, err, c.want)
		}
	}
}

func TestAttestationsOverTheBudgetAreRefused(t *testing.T) {
	logger.InitLogger()
	withAttestationsEnabled(t)
	saved := common.MaxAttestationBudgetBytes
	common.MaxAttestationBudgetBytes = 100
	t.Cleanup(func() { common.MaxAttestationBudgetBytes = saved })
	k := registeredStageBKey(t)
	blk, parent := attestationBlock(t, attestationFor(t, k, 5, 100, common.Hash{0x11}))
	if err := AuthenticateAttestations(blk, parent, parent.GetHeader().Height); err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("attestations over the budget: err = %v, want a budget error", err)
	}
}

func TestAttestationsAreRefusedWhileSwitchedOff(t *testing.T) {
	logger.InitLogger()
	k := registeredStageBKey(t)
	common.AttestationSlots = 127
	att := attestationFor(t, k, 5, 100, common.Hash{0x11})
	common.AttestationSlots = 0
	blk, parent := attestationBlock(t, att)
	if err := AuthenticateAttestations(blk, parent, parent.GetHeader().Height); err == nil {
		t.Fatal("a block carried attestations while they are switched off")
	}
}

// The signer must be the attester of the account it names, in the parent's
// staking state.
func TestAuthorizeAttestationSigners(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	withAttestationsEnabled(t)
	k := registeredStageBKey(t)
	initTestStaking()
	if err := account.Stake(k.addr.ByteValue, 5, common.MinStakingForAttester, 50, 1, true); err != nil {
		t.Fatal(err)
	}
	account.RecordTouchedOperatorCandidates(50)
	if err := AuthorizeAttestationSigners(account.LiveView(100), [][]byte{attestationFor(t, k, 5, 100, common.Hash{0x11})}); err != nil {
		t.Fatalf("the attester of account 5 was refused: %v", err)
	}
	if err := AuthorizeAttestationSigners(account.LiveView(100), [][]byte{attestationFor(t, k, 6, 100, common.Hash{0x11})}); err == nil {
		t.Fatal("an attestation for an account the signer does not operate was accepted")
	}
}

// CheckBaseBlock runs the attestation rules: a block carrying an invalid
// attestation is invalid, a valid one is not.
func TestCheckBaseBlockAuthenticatesTheAttestations(t *testing.T) {
	logger.InitLogger()
	withAttestationsEnabled(t)
	k, parent := headerTestSetup(t)
	bl := signedTestBlock(t, k, 10, parent, common.Hash{})
	bl.BaseBlock.Attestations = [][]byte{attestationFor(t, k, 5, 10, parent.BlockHash)}
	bl = resealTestBlock(t, k, bl)
	if _, err := CheckBaseBlock(bl, parent, false); err != nil {
		t.Fatalf("a block with a valid attestation was refused: %v", err)
	}
	bad := bl
	bad.BaseBlock.Attestations = [][]byte{attestationFor(t, k, 5, 9, parent.BlockHash)}
	bad = resealTestBlock(t, k, bad)
	if _, err := CheckBaseBlock(bad, parent, false); err == nil || !strings.Contains(err.Error(), "attestation") {
		t.Fatalf("a block with a stale attestation: err = %v, want an attestation error", err)
	}
}
