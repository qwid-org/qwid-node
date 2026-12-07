package blocks

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// AUD5-3A-5 (DELTA-03), stage 3E section 1.5: a header a node acts on before
// validating its block - linked into a branch, arming the verified-ahead
// record - counts for its lottery only the attester stake this node
// authenticated on its staking snapshot at the parent. CheckLottery, the
// precheck, allows a block with attestations the full bonus.

const (
	evidenceParentHeight = int64(200)
	evidenceStakeHeight  = int64(100)
	evidenceDifficulty   = int32(1000)
)

// evidenceAttesterStake is each of the attester accounts 200..204's stake:
// below the node minimum (so none is a validator), so that the validator
// account 2 (the node minimum) and the five attesters give E_all = 6 x the
// node minimum - 5 and a counting attestation about a sixth of the bonus.
func evidenceAttesterStake() int64 { return common.MinStakingForNode - 1 }

// evidenceSetup: k holds only its primary key (its attestations count),
// attests for accounts 200..204 and operates validator account 2; the staking
// snapshot of the parent's height holds that state. The parent is a block at
// evidenceParentHeight with the current schemes.
func evidenceSetup(t *testing.T) (stageBKey, Block, *account.StakingSnapshot) {
	t.Helper()
	logger.InitLogger()
	withAttestationsEnabled(t)
	k := primaryOnlyStageBKey(t)
	saved := transactionsPool.GlobalMerkleTree
	transactionsPool.InitPermanentTrie()
	t.Cleanup(func() { transactionsPool.GlobalMerkleTree = saved })
	initTestStaking()
	t.Cleanup(initTestStaking)
	for id := 200; id <= 204; id++ {
		if err := account.Stake(k.addr.GetBytes(), evidenceAttesterStake(), evidenceStakeHeight, 1, id, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := account.Stake(k.addr.GetBytes(), common.MinStakingForNode, evidenceStakeHeight, 1, 2, true); err != nil {
		t.Fatal(err)
	}
	account.RecordTouchedOperatorCandidates(evidenceStakeHeight)
	if err := account.StoreStakingAccounts(evidenceParentHeight); err != nil {
		t.Fatal(err)
	}
	snap, err := account.ReadStakingSnapshotAt(evidenceParentHeight)
	if err != nil {
		t.Fatal(err)
	}
	parent := parentAt(t, evidenceParentHeight)
	parent.BaseBlock.BlockTimeStamp = 1_700_000_000
	parent.BlockHash, _ = parent.CalcBlockHash()
	resealParents[parent.BlockHash] = parent
	if !snap.IsAttester(200, k.addr, evidenceParentHeight+1) || !snap.IsTop128StakingNode(2, k.addr, evidenceParentHeight+1) {
		t.Fatal("setup: k is not the snapshot's attester of 200 and operator of 2")
	}
	return k, parent, snap
}

// evidenceBonus is the bonus n counting attestations of the setup give.
func evidenceBonus(snap *account.StakingSnapshot, n int64) int64 {
	if n <= 0 {
		return 0
	}
	return attestationBonus(n*evidenceAttesterStake(), snap.ViewAt(evidenceParentHeight+1).EAll())
}

// evidenceBlock is k's block on parent stamped with the first second whose
// ticket wins with the bonus of exactly need counting attestations (with
// need-1 it loses).
func evidenceBlock(t *testing.T, k stageBKey, parent Block, snap *account.StakingSnapshot, need int64) Block {
	t.Helper()
	bl := signedTestBlock(t, k, evidenceParentHeight+1, parent, common.Hash{})
	bl.BaseBlock.BaseHeader.Difficulty = evidenceDifficulty
	del := bl.GetHeader().DelegatedAccount
	with, less := evidenceBonus(snap, need), evidenceBonus(snap, need-1)
	for s := parent.GetBlockTimeStamp() + 1; s < parent.GetBlockTimeStamp()+2_000_000; s++ {
		ticket := lotteryHash(NonceMessage(s, del, parent, evidenceParentHeight+1))
		if validProofWithBonus(ticket, evidenceDifficulty, with) &&
			(need == 0 || !validProofWithBonus(ticket, evidenceDifficulty, less)) {
			bl.BaseBlock.BlockTimeStamp = s
			return bl
		}
	}
	t.Fatalf("no second whose ticket wins with exactly %d counting attestations", need)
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
	bl := evidenceBlock(t, k, parent, snap, 3)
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
	bl := evidenceBlock(t, k, parent, snap, 3)
	bl.BaseBlock.Attestations = [][]byte{genuineNonce(t, k, 200, parent), genuineNonce(t, k, 201, parent), forgedNonce(t, k, 202, parent)}
	bl = resealTestBlock(t, k, bl)
	if err := CheckLottery(bl, parent); err != nil {
		t.Fatalf("setup: CheckLottery refuses: %v", err)
	}
	if err := CheckLotteryEvidence(bl, parent, snap, evidenceParentHeight); err == nil {
		t.Fatal("a forged attestation completed the bonus")
	}
	// The same block with the attester's genuine nonce wins.
	bl.BaseBlock.Attestations[2] = genuineNonce(t, k, 202, parent)
	bl = resealTestBlock(t, k, bl)
	if err := CheckLotteryEvidence(bl, parent, snap, evidenceParentHeight); err != nil {
		t.Fatalf("a genuine attestation did not count: %v", err)
	}
}

func TestEvidenceCountsAuthenticBonus(t *testing.T) {
	k, parent, snap := evidenceSetup(t)
	bl := evidenceBlock(t, k, parent, snap, 3)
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
	// Authentic but not authorised: k is no attester of 205; and a nonce in
	// OracleProofs counts for nothing.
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
	bl := evidenceBlock(t, k, parent, snap, 0)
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
	bl := evidenceBlock(t, k, parent, snap, 3)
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
	plain := evidenceBlock(t, k, parent, snap, 0)
	plain.BaseBlock.Attestations = [][]byte{genuineNonce(t, k, 200, parent)}
	plain = resealTestBlock(t, k, plain)
	plain.BaseBlock.Attestations = nil
	if err := CheckLotteryEvidence(plain, parent, snap, evidenceParentHeight); err == nil || !strings.Contains(err.Error(), "body hash") {
		t.Fatalf("an altered body of a bonus-free header gave %v, want a body-hash refusal", err)
	}
}
