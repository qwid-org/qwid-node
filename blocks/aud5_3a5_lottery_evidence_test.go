package blocks

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// AUD5-3A-5 (DELTA-03): a header a node acts on before validating its block
// - linked into a branch, arming the verified-ahead record - counts for its
// lottery only the attestations and fresh nonces this node authenticated.
// CheckLottery, consensus code, still counts them by structure.

const (
	evidenceParentHeight = int64(200)
	evidenceStakeHeight  = int64(100)
	evidenceDifficulty   = int32(1000)
	evidenceBonusD       = int64(3)
)

// evidenceSetup: k is registered, attests for accounts 200..204 and operates
// validator accounts 2..4; the staking snapshot of the parent's height holds
// that state. The parent is a block at evidenceParentHeight.
func evidenceSetup(t *testing.T) (stageBKey, Block, *account.StakingSnapshot) {
	t.Helper()
	logger.InitLogger()
	withAttestationsEnabled(t)
	withBonusDenominator(t, evidenceBonusD)
	k, _ := headerTestSetup(t)
	initTestStaking()
	t.Cleanup(initTestStaking)
	for id := 200; id <= 204; id++ {
		if err := account.Stake(k.addr.GetBytes(), common.MinStakingForAttester, evidenceStakeHeight, 1, id, true); err != nil {
			t.Fatal(err)
		}
	}
	for id := 2; id <= 4; id++ {
		if err := account.Stake(k.addr.GetBytes(), common.MinStakingForNode, evidenceStakeHeight, 1, id, true); err != nil {
			t.Fatal(err)
		}
	}
	account.RecordTouchedOperatorCandidates(evidenceStakeHeight)
	if err := account.StoreStakingAccounts(evidenceParentHeight); err != nil {
		t.Fatal(err)
	}
	snap, err := account.ReadStakingSnapshotAt(evidenceParentHeight)
	if err != nil {
		t.Fatal(err)
	}
	parent := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: evidenceParentHeight}, BlockTimeStamp: 1_700_000_000, Supply: 1_000_000_000_000}}
	parent.BlockHash, _ = parent.CalcBlockHash()
	resealParents[parent.BlockHash] = parent
	if !snap.IsAttester(200, k.addr, evidenceParentHeight+1) || !snap.IsTop128StakingNode(2, k.addr, evidenceParentHeight+1) {
		t.Fatal("setup: k is not the snapshot's attester of 200 and operator of 2")
	}
	return k, parent, snap
}

// evidenceBlock is k's block on parent stamped with the first second whose
// ticket wins with exactly need bonus items (with need-1 it loses).
func evidenceBlock(t *testing.T, k stageBKey, parent Block, need int64) Block {
	t.Helper()
	bl := signedTestBlock(t, k, evidenceParentHeight+1, parent, common.Hash{})
	bl.BaseBlock.BaseHeader.Difficulty = evidenceDifficulty
	del := bl.GetHeader().DelegatedAccount
	for s := parent.GetBlockTimeStamp() + 1; s < parent.GetBlockTimeStamp()+2_000_000; s++ {
		ticket := lotteryHash(NonceMessage(s, del, parent, evidenceParentHeight+1))
		if validProofWithAttestations(ticket, evidenceDifficulty, need) &&
			(need == 0 || !validProofWithAttestations(ticket, evidenceDifficulty, need-1)) {
			bl.BaseBlock.BlockTimeStamp = s
			return bl
		}
	}
	t.Fatalf("no second whose ticket wins with exactly %d bonus items", need)
	return bl
}

// forgedNonce is a fresh nonce for account id that claims k as its sender but
// carries a signature nobody made.
func forgedNonce(t *testing.T, k stageBKey, id uint8, parent Block) []byte {
	t.Helper()
	tx := nonceTxFor(id, evidenceParentHeight+1, 0, 0)
	copy(tx.TxData.OptData[8:8+common.HashLength], parent.BlockHash.GetBytes())
	tx.TxParam = transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1}
	k.signNonce(t, tx)
	sig := append([]byte(nil), tx.Signature.GetBytes()...)
	for i := 1; i < len(sig); i++ {
		sig[i] ^= 0x5A
	}
	forged, err := common.GetSignatureFromBytes(sig, k.addr)
	if err != nil {
		t.Fatal(err)
	}
	tx.Signature = forged
	return tx.GetBytes()
}

func genuineNonce(t *testing.T, k stageBKey, id uint8, parent Block) []byte {
	t.Helper()
	return attestationFor(t, k, id, evidenceParentHeight+1, parent.BlockHash)
}

func TestEvidenceIgnoresUnsignedAttestations(t *testing.T) {
	k, parent, snap := evidenceSetup(t)
	bl := evidenceBlock(t, k, parent, 3)
	bl.BaseBlock.Attestations = [][]byte{forgedNonce(t, k, 200, parent), forgedNonce(t, k, 201, parent), forgedNonce(t, k, 202, parent)}
	bl = resealTestBlock(t, k, bl)
	if err := CheckLottery(bl, parent); err != nil {
		t.Fatalf("setup: CheckLottery (consensus, by structure) refuses the padded block: %v", err)
	}
	if err := CheckLotteryEvidence(bl, parent, snap, evidenceParentHeight); err == nil {
		t.Fatal("three unsigned attestations won the lottery evidence")
	}
}

func TestEvidenceIgnoresForgedFreshNonce(t *testing.T) {
	k, parent, snap := evidenceSetup(t)
	bl := evidenceBlock(t, k, parent, 3)
	bl.BaseBlock.Attestations = [][]byte{genuineNonce(t, k, 200, parent), genuineNonce(t, k, 201, parent)}
	bl.BaseBlock.OracleProofs = [][]byte{forgedNonce(t, k, 2, parent)}
	bl = resealTestBlock(t, k, bl)
	if err := CheckLottery(bl, parent); err != nil {
		t.Fatalf("setup: CheckLottery refuses: %v", err)
	}
	if err := CheckLotteryEvidence(bl, parent, snap, evidenceParentHeight); err == nil {
		t.Fatal("a forged fresh nonce completed the bonus")
	}
	// The same block with the validator's genuine nonce wins.
	bl.BaseBlock.OracleProofs = [][]byte{genuineNonce(t, k, 2, parent)}
	bl = resealTestBlock(t, k, bl)
	if err := CheckLotteryEvidence(bl, parent, snap, evidenceParentHeight); err != nil {
		t.Fatalf("a genuine fresh nonce did not count: %v", err)
	}
}

func TestEvidenceCountsAuthenticBonus(t *testing.T) {
	k, parent, snap := evidenceSetup(t)
	bl := evidenceBlock(t, k, parent, 3)
	bl.BaseBlock.Attestations = [][]byte{genuineNonce(t, k, 200, parent), genuineNonce(t, k, 201, parent), genuineNonce(t, k, 202, parent)}
	bl = resealTestBlock(t, k, bl)
	before, totalsBefore := EvidenceAuthenticationsForTest(), account.SnapshotTotalsComputedForTest()
	if err := CheckLotteryEvidence(bl, parent, snap, evidenceParentHeight); err != nil {
		t.Fatalf("three authentic, authorised attestations did not count: %v", err)
	}
	if got := EvidenceAuthenticationsForTest() - before; got != 3 {
		t.Fatalf("%d signature checks, want 3", got)
	}
	// Fix round 1 (M-1): the snapshot's delegated totals are computed once
	// per call, not once per account judged.
	if got := account.SnapshotTotalsComputedForTest() - totalsBefore; got != 1 {
		t.Fatalf("the snapshot's totals were computed %d times for one header, want 1", got)
	}
	// Authentic but not authorised: k is no attester of 205, and a nonce in
	// OracleProofs for an attester-only account is no validator's.
	bl.BaseBlock.Attestations = [][]byte{genuineNonce(t, k, 200, parent), genuineNonce(t, k, 201, parent), genuineNonce(t, k, 205, parent)}
	bl.BaseBlock.OracleProofs = [][]byte{genuineNonce(t, k, 203, parent)}
	bl = resealTestBlock(t, k, bl)
	if err := CheckLottery(bl, parent); err != nil {
		t.Fatalf("setup: CheckLottery refuses: %v", err)
	}
	if err := CheckLotteryEvidence(bl, parent, snap, evidenceParentHeight); err == nil {
		t.Fatal("unauthorised signers counted")
	}
	// No snapshot: nothing can be authorised, nothing counts - no error of
	// any other kind.
	bl.BaseBlock.Attestations = [][]byte{genuineNonce(t, k, 200, parent), genuineNonce(t, k, 201, parent), genuineNonce(t, k, 202, parent)}
	bl.BaseBlock.OracleProofs = nil
	bl = resealTestBlock(t, k, bl)
	if err := CheckLotteryEvidence(bl, parent, nil, evidenceParentHeight); err == nil {
		t.Fatal("the bonus counted without a staking snapshot")
	}
}

func TestEvidenceWithoutBonusAuthenticatesNothing(t *testing.T) {
	k, parent, snap := evidenceSetup(t)
	bl := evidenceBlock(t, k, parent, 0)
	bl.BaseBlock.Attestations = [][]byte{
		genuineNonce(t, k, 200, parent), genuineNonce(t, k, 201, parent), forgedNonce(t, k, 202, parent),
		genuineNonce(t, k, 203, parent), forgedNonce(t, k, 204, parent),
	}
	bl = resealTestBlock(t, k, bl)
	before := EvidenceAuthenticationsForTest()
	if err := CheckLotteryEvidence(bl, parent, snap, evidenceParentHeight); err != nil {
		t.Fatalf("a header winning without the bonus was refused: %v", err)
	}
	if got := EvidenceAuthenticationsForTest() - before; got != 0 {
		t.Fatalf("%d signature checks for a header that needs no bonus", got)
	}
}

func TestEvidenceRefusesAlteredBody(t *testing.T) {
	k, parent, snap := evidenceSetup(t)
	bl := evidenceBlock(t, k, parent, 3)
	bl.BaseBlock.Attestations = [][]byte{genuineNonce(t, k, 200, parent), genuineNonce(t, k, 201, parent), genuineNonce(t, k, 202, parent)}
	bl = resealTestBlock(t, k, bl)
	if err := CheckLotteryEvidence(bl, parent, snap, evidenceParentHeight); err != nil {
		t.Fatalf("setup: the sealed block fails: %v", err)
	}
	bl.BaseBlock.Attestations = bl.BaseBlock.Attestations[:2]
	err := CheckLotteryEvidence(bl, parent, snap, evidenceParentHeight)
	if err == nil || !strings.Contains(err.Error(), "body hash") {
		t.Fatalf("an altered attestation list gave %v, want a body-hash refusal", err)
	}
	// Even a header that wins without the bonus is refused with an altered body.
	plain := evidenceBlock(t, k, parent, 0)
	plain.BaseBlock.Attestations = [][]byte{genuineNonce(t, k, 200, parent)}
	plain = resealTestBlock(t, k, plain)
	plain.BaseBlock.Attestations = nil
	if err := CheckLotteryEvidence(plain, parent, snap, evidenceParentHeight); err == nil || !strings.Contains(err.Error(), "body hash") {
		t.Fatalf("an altered body of a bonus-free header gave %v, want a body-hash refusal", err)
	}
}
