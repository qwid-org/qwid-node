package blocks

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// signedTestBlock builds a fully valid block at height h on top of parent,
// produced by k: body hash, state root, header signature, header hash. It
// declares the difficulty the controller derives on parent (stage 3E section
// 4; anchors from testTimesFor) and is stamped at the first second from
// parent's + 10 that wins the lottery at it.
func signedTestBlock(t *testing.T, k stageBKey, h int64, parent Block, stateRoot common.Hash) Block {
	t.Helper()
	if h == 0 {
		return signedTestBlockAt(t, k, 0, parent, stateRoot, common.MinDifficulty, parent.GetBlockTimeStamp()+10)
	}
	d, err := NextDifficulty(parent, testTimesFor(parent))
	if err != nil {
		t.Fatal(err)
	}
	ts := minedSecond(t, parent, common.GetDelegatedAccountAddress(1), h, parent.GetBlockTimeStamp()+10, d)
	return signedTestBlockAt(t, k, h, parent, stateRoot, d, ts)
}

// signedTestBlockAt is signedTestBlock declaring difficulty d, stamped ts.
func signedTestBlockAt(t *testing.T, k stageBKey, h int64, parent Block, stateRoot common.Hash, d int32, ts int64) Block {
	t.Helper()
	enc1, _ := oqs.GenerateBytesFromParams(common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), common.IsPaused())
	enc2, _ := oqs.GenerateBytesFromParams(common.SigName2(), common.PubKeyLength2(), common.PrivateKeyLength2(), common.SignatureLength2(), common.IsPaused2())
	bl := Block{
		BaseBlock: BaseBlock{
			BaseHeader: BaseHeader{
				PreviousHash:     parent.BlockHash,
				Difficulty:       d,
				Height:           h,
				DelegatedAccount: common.GetDelegatedAccountAddress(1),
				OperatorAccount:  k.addr,
				RootMerkleTree:   common.EmptyHash(),
				Encryption1:      enc1,
				Encryption2:      enc2,
				StateRoot:        stateRoot,
			},
			BlockTimeStamp:   ts,
			RewardPercentage: 100,
			Supply:           parent.GetBlockSupply() + account.GetReward(parent.GetBlockSupply()),
			PriceOracleData:  []byte{},
			RandOracleData:   []byte{},
		},
		TransactionsHashes: []common.Hash{},
	}
	// A producer without a live commitment: no reveal, a fresh commitment.
	bl.BaseBlock.RandCommit, bl.BaseBlock.RandMix, bl.BaseBlock.RandOracle =
		RandaoFields(parent, h, nil, bytes.Repeat([]byte{0x77}, randaoSeedLength))
	body, err := bl.BaseBlock.CalcBodyHash()
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.BaseHeader.BodyHash = body
	msg := bl.BaseBlock.BaseHeader.GetBytesWithoutSignature()
	if h > 0 {
		bl.BaseBlock.BaseHeader.SignatureMessage = NonceMessage(bl.BaseBlock.BlockTimeStamp, bl.GetHeader().DelegatedAccount, parent, h)
	} else {
		bl.BaseBlock.BaseHeader.SignatureMessage = msg
	}
	digest, err := bl.BaseBlock.BaseHeader.HeaderSigningMessage()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := k.s.Sign(digest)
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.BaseHeader.Signature, _ = common.GetSignatureFromBytes(append([]byte{0}, raw...), k.addr)
	bl.BaseBlock.BlockHeaderHash, err = bl.BaseBlock.BaseHeader.CalcHash()
	if err != nil {
		t.Fatal(err)
	}
	bl.BlockHash, err = bl.CalcBlockHash()
	if err != nil {
		t.Fatal(err)
	}
	return bl
}

func headerTestSetup(t *testing.T) (stageBKey, Block) {
	t.Helper()
	k := registeredStageBKey(t)
	saved := transactionsPool.GlobalMerkleTree
	transactionsPool.InitPermanentTrie()
	t.Cleanup(func() { transactionsPool.GlobalMerkleTree = saved })
	// Our stored chain 0..9 (stage 3E section 4: the difficulty's anchors
	// are read from it), the parent at its top.
	parent := storeSpacedChain(t, 9, 1_700_000_000, 820)[9]
	resealParents[parent.BlockHash] = parent
	return k, parent
}

// The new header fields survive serialization.
func TestHeaderCarriesBodyHashAndStateRoot(t *testing.T) {
	k, parent := headerTestSetup(t)
	root := common.GetHashFromBytes(bytes.Repeat([]byte{0x5A}, 32))
	bl := signedTestBlock(t, k, 10, parent, root)
	got, err := Block{}.GetFromBytes(bl.GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	if got.GetHeader().StateRoot != root || got.GetHeader().BodyHash != bl.GetHeader().BodyHash {
		t.Fatal("BodyHash/StateRoot lost in serialization")
	}
}

func TestValidBlockPassesCheckBaseBlock(t *testing.T) {
	k, parent := headerTestSetup(t)
	bl := signedTestBlock(t, k, 10, parent, common.Hash{})
	if _, err := CheckBaseBlock(bl, parent, false); err != nil {
		t.Fatalf("a valid block was rejected: %v", err)
	}
}

// S3-03: proof-of-synergy is judged on BlockHeaderHash, which must be the
// header's real hash.
func TestCheckBaseBlockRejectsForgedHeaderHash(t *testing.T) {
	k, parent := headerTestSetup(t)
	bl := signedTestBlock(t, k, 10, parent, common.Hash{})
	bl.BaseBlock.BlockHeaderHash = common.Hash{} // wins any difficulty
	bl.BlockHash, _ = bl.CalcBlockHash()
	if _, err := CheckBaseBlock(bl, parent, false); err == nil {
		t.Fatal("a block with a forged BlockHeaderHash was accepted")
	}
}

// S3-04: the producer's signature covers the whole block - a relay that edits
// the body creates an invalid block, not another valid one.
func TestCheckBaseBlockRejectsEditedBody(t *testing.T) {
	k, parent := headerTestSetup(t)
	bl := signedTestBlock(t, k, 10, parent, common.Hash{})
	bl.BaseBlock.RewardPercentage = 500
	bl.BlockHash, _ = bl.CalcBlockHash()
	if _, err := CheckBaseBlock(bl, parent, false); err == nil {
		t.Fatal("a block whose body was edited after signing was accepted")
	}
}

// S3-05: the state root is a deterministic function of the state.
func TestStateRootIsDeterministicAndSensitive(t *testing.T) {
	withBalanceTestDB(t)
	InitStateDB()
	a, b := testAddress(0x01), testAddress(0x02)
	set := func(order []common.Address, balA int64) {
		m := map[[common.AddressLength]byte]account.Account{}
		for _, x := range order {
			bal := int64(7)
			if x == a {
				bal = balA
			}
			m[x.ByteValue] = account.Account{Address: x.ByteValue, Balance: bal}
		}
		account.ResetStateForTest()
		for _, a := range m {
			account.SetAccountForTest(a)
		}
	}
	set([]common.Address{a, b}, 100)
	r1, err := ComputeStateRoot()
	if err != nil {
		t.Fatal(err)
	}
	set([]common.Address{b, a}, 100)
	r2, _ := ComputeStateRoot()
	set([]common.Address{a, b}, 101)
	r3, _ := ComputeStateRoot()
	if r1 != r2 {
		t.Fatal("the state root depends on map order")
	}
	if r1 == r3 {
		t.Fatal("a balance change did not change the state root")
	}
}

// S3-05: a block whose state root is not ours is refused before it is applied.
func TestVerifyStateRootRejectsMismatch(t *testing.T) {
	withBalanceTestDB(t)
	InitStateDB()
	account.ResetStateForTest()
	ours, err := ComputeStateRoot()
	if err != nil {
		t.Fatal(err)
	}
	good := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 5, StateRoot: ours}}}
	bad := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 5, StateRoot: common.GetHashFromBytes(bytes.Repeat([]byte{1}, 32))}}}
	dir := t.TempDir()
	t.Setenv("QWID_STATE_DUMP_DIR", dir)
	if err := CheckParentStateRoot(bad); err == nil {
		t.Fatal("mismatch missing during precheck")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("precheck created diagnostics: %v, %v", files, err)
	}
	if err := VerifyStateRoot(good); err != nil {
		t.Fatalf("matching state root refused: %v", err)
	}
	if err := VerifyStateRoot(bad); err == nil {
		t.Fatal("a mismatching state root was accepted")
	}
}

// S3-07: a negative reward percentage is rejected up front, not after the
// block's transactions have been applied.
func TestCheckBaseBlockRejectsNegativeRewardPercentage(t *testing.T) {
	k, parent := headerTestSetup(t)
	bl := signedTestBlock(t, k, 10, parent, common.Hash{})
	bl.BaseBlock.RewardPercentage = -1
	bl = resealTestBlock(t, k, bl)
	if _, err := CheckBaseBlock(bl, parent, false); err == nil {
		t.Fatal("negative reward percentage accepted")
	}
}

// resealTestBlock recomputes body hash, signature and hashes after an edit.
// resealParents lets resealTestBlock rebuild the nonce of a block whose
// timestamp a test changed; headerTestSetup registers its parent.
var resealParents = map[common.Hash]Block{}

func resealTestBlock(t *testing.T, k stageBKey, bl Block) Block {
	t.Helper()
	body, err := bl.BaseBlock.CalcBodyHash()
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.BaseHeader.BodyHash = body
	msg := bl.BaseBlock.BaseHeader.GetBytesWithoutSignature()
	digest, err := bl.BaseBlock.BaseHeader.HeaderSigningMessage()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := k.s.Sign(digest)
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.BaseHeader.Signature, _ = common.GetSignatureFromBytes(append([]byte{0}, raw...), k.addr)
	if bl.GetHeader().Height == 0 {
		bl.BaseBlock.BaseHeader.SignatureMessage = msg
	} else if parent, ok := resealParents[bl.GetHeader().PreviousHash]; ok {
		bl.BaseBlock.BaseHeader.SignatureMessage = NonceMessage(bl.BaseBlock.BlockTimeStamp, bl.GetHeader().DelegatedAccount, parent, bl.GetHeader().Height)
	}
	bl.BaseBlock.BlockHeaderHash, _ = bl.BaseBlock.BaseHeader.CalcHash()
	bl.BlockHash, _ = bl.CalcBlockHash()
	return bl
}

// Regression (chain stalled at height 0): the body hash covers the oracle
// proofs, so they must survive serialization at EVERY height - the wire
// format used to drop them below an activation height, and every early block
// failed its own body hash at the receiver.
func TestBodyHashSurvivesWireRoundTripWithProofsAtLowHeight(t *testing.T) {
	k, parent := headerTestSetup(t)
	bl := signedTestBlock(t, k, 1, parent, common.Hash{})
	bl.BaseBlock.OracleProofs = [][]byte{{1, 2, 3}, {4, 5}}
	bl = resealTestBlock(t, k, bl)
	got, err := Block{}.GetFromBytes(bl.GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	body, err := got.BaseBlock.CalcBodyHash()
	if err != nil {
		t.Fatal(err)
	}
	if body != got.GetHeader().BodyHash {
		t.Fatal("a received block no longer matches its signed body hash")
	}
}

// Regression: genesis has no parent, so its difficulty cannot be derived
// from one. InitGenesis checks the genesis block against itself; that must
// not trip the parent-difficulty rule.
func TestGenesisPassesCheckBaseBlockAgainstItself(t *testing.T) {
	k, parent := headerTestSetup(t)
	g := signedTestBlock(t, k, 0, parent, common.Hash{})
	// Difficulty 1 against itself with interval 0 would "expect" 1+change.
	if _, err := CheckBaseBlock(g, g, false); err != nil {
		t.Fatalf("genesis rejected: %v", err)
	}
}

func TestBaseBlockEnforcesOracleAndHashListChecks(t *testing.T) {
	k, parent := headerTestSetup(t)
	block := signedTestBlock(t, k, 10, parent, common.Hash{})
	for _, tc := range []struct {
		name, reason string
		edit         func(*Block)
	}{
		{"oracle", "oracle proof authentication", func(b *Block) { b.BaseBlock.PriceOracleData = []byte{1}; *b = resealTestBlock(t, k, *b) }},
		{"duplicate", "more than once", func(b *Block) { b.TransactionsHashes = []common.Hash{{1}, {1}} }},
		{"count", "above the maximum", func(b *Block) { b.TransactionsHashes = make([]common.Hash, common.MaxTransactionsPerBlock+1) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := block
			tc.edit(&b)
			_, err := CheckBaseBlock(b, parent, false)
			if err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("expected %q, got %v", tc.reason, err)
			}
		})
	}
}
