package syncServices

import (
	"bytes"
	"slices"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Audit 2026-12-04 H2: the pre-rewind gate. A peer's block that differs from
// ours used to rewind the node once it was hashed as declared, signed by some
// registered key, linked to our parent and won its lottery at the difficulty
// it declared itself - so any account with one registered key could make every
// node it served delete its recent blocks, ~22 at a time. A rewind now needs a
// competing block that is valid on our parent (CheckBaseBlock) from a producer
// eligible in our parent's staking snapshot, on a branch stronger than ours.

// h2Key is a registered operator key.
type h2Key struct {
	s  oqs.Signature
	op common.Address
}

func newH2Key(t *testing.T) *h2Key {
	t.Helper()
	k := &h2Key{}
	if err := k.s.Init(common.SigName(), nil); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	pub, err := k.s.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	if k.op, err = common.PubKeyToAddress(pub, true); err != nil {
		t.Fatal(err)
	}
	var pk common.PubKey
	if err := pk.Init(pub, k.op); err != nil {
		t.Fatal(err)
	}
	pk.MainAddress = k.op
	if err := blocks.StorePubKey(pk); err != nil {
		t.Fatal(err)
	}
	if err := blocks.StorePubKeyInPatriciaTrie(pk, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	return k
}

const h2Supply = int64(1_000_000_000_000_000)

// h2Epoch is a fixed second in the past the h2 chains are stamped from: the
// lottery tickets of every fork block (second, delegated account, parent's
// RANDAO mix, height) are then the same in every run, so a fixture that
// needs a winning second finds the same one each time.
const h2Epoch = int64(1_700_000_000)

// h2OurStamp is the second our chain's block at height h is stamped with:
// ten seconds apart, long before any fork block (h2Stamp).
func h2OurStamp(h int64) int64 {
	return h2Epoch + 10*h
}

// h2OurDifficulty is what our chain's blocks declare (they are stored, never
// verified): the controller keeps it while blocks are ten seconds apart.
const h2OurDifficulty = int32(820)

// storeH2Chain stores our chain 0..top: unsigned blocks stamped ten seconds
// apart (h2OurStamp) at difficulty h2OurDifficulty, with accounts and staking snapshots at every height in which producer
// operates delegated account 1 with the node minimum, staked at height 1.
func storeH2Chain(t *testing.T, top int64, producer *h2Key) []blocks.Block {
	t.Helper()
	for i := 0; i < 256; i++ {
		account.StakingAccounts[i] = account.StakingAccountsType{
			AllStakingAccounts: map[[common.AddressLength]byte]account.StakingAccount{},
		}
	}
	staked := int64(0)
	if producer != nil {
		staked = common.MinStakingForNode
		var op, del [common.AddressLength]byte
		copy(op[:], producer.op.GetBytes())
		delAddr := common.GetDelegatedAccountAddress(1)
		copy(del[:], delAddr.GetBytes())
		account.StakingAccounts[1].AllStakingAccounts[op] = account.StakingAccount{
			StakedBalance:      staked,
			DelegatedAccount:   del,
			Address:            op,
			OperationalAccount: true,
			LastStakeHeight:    1,
			StakingDetails:     map[int64][]account.StakingDetail{1: {{Amount: staked, LastUpdated: 1}}},
		}
		// Stage 2C: the stake of height 1 recorded it as the operator.
		account.RecordOperatorCandidate(1, 1)
	}
	holder := [common.AddressLength]byte{1, 2, 3}
	account.Accounts = account.AccountsType{AllAccounts: map[[common.AddressLength]byte]account.Account{
		holder: {Address: holder, Balance: h2Supply - staked},
	}}
	blocks.InitStateDB()
	account.DexAccounts = account.DexAccountsType{AllDexAccounts: map[[common.AddressLength]byte]account.DexAccount{}}
	chain := make([]blocks.Block, 0, top+1)
	prev := common.EmptyHash()
	for h := int64(0); h <= top; h++ {
		if err := account.StoreAccounts(h); err != nil {
			t.Fatal(err)
		}
		if err := account.StoreStakingAccounts(h); err != nil {
			t.Fatal(err)
		}
		// Stage 2D: every height a persist point.
		if err := account.StoreDexAccounts(h); err != nil {
			t.Fatal(err)
		}
		if err := blocks.PersistEVMState(h); err != nil {
			t.Fatal(err)
		}
		bl := unsignedTestBlock(t, h, prev, h2Supply, 0)
		// Stage 3E section 4: the anchors of a fork block's difficulty.
		bl.BaseBlock.BlockTimeStamp = h2OurStamp(h)
		bl.BaseBlock.BaseHeader.Difficulty = h2OurDifficulty
		var err error
		if bl.BlockHash, err = bl.CalcBlockHash(); err != nil {
			t.Fatal(err)
		}
		if err := bl.StoreBlock(); err != nil {
			t.Fatal(err)
		}
		chain = append(chain, bl)
		prev = bl.BlockHash
	}
	return chain
}

// withH2Chain prepares our chain at height 60 with producer staked, and
// restores the globals the sync handler mutates.
func withH2Chain(t *testing.T, producer func() *h2Key) ([]blocks.Block, *h2Key) {
	t.Helper()
	withTempDB(t)
	blocks.InitStateDB()
	withPubKeyTrie(t)
	savedTrie := transactionsPool.GlobalMerkleTree
	transactionsPool.InitPermanentTrie()
	t.Cleanup(func() { transactionsPool.GlobalMerkleTree = savedTrie })
	k := producer()
	chain := storeH2Chain(t, 60, k)
	savedH, savedMax, savedShift := common.GetHeight(), common.GetHeightMax(), common.ShiftToPastInReset
	t.Cleanup(func() {
		common.SetHeight(savedH)
		common.SetHeightMax(savedMax)
		common.ShiftToPastInReset = savedShift
	})
	common.SetHeight(60)
	common.SetHeightMax(70)
	common.ShiftToPastInReset = 1
	clearHeaderRequests(requestedPeer)
	lastForkHeaderRequestMutex.Lock()
	delete(lastForkHeaderRequest, requestedPeer)
	lastForkHeaderRequestMutex.Unlock()
	return chain, k
}

// h2Stamp is the earliest second fork blocks at height h are stamped with:
// in the past, ten seconds apart, and always later than our chain's
// (h2OurStamp), so at equal height our blocks win the order
// (BetterAtEqualHeight). A block takes the first second from it (and after
// its parent's) that wins its lottery.
func h2Stamp(h int64) int64 {
	return h2Epoch + 100_000 + 10*h
}

// h2Built holds every fork block h2Block built, by hash: the branch's
// difficulty anchors above our stored chain.
var (
	h2BuiltMutex sync.Mutex
	h2Built      = map[common.Hash]blocks.Block{}
)

// h2Times is the time source of a block on parent: parent's branch as far as
// h2Built knows it, then our stored chain below it (stage 3E section 4.2).
func h2Times(parent blocks.Block) blocks.TimeSource {
	h2BuiltMutex.Lock()
	defer h2BuiltMutex.Unlock()
	var run []blocks.Block
	for b := parent; ; {
		if hash, err := blocks.LoadHashOfBlock(b.GetHeader().Height); err == nil && bytes.Equal(hash, b.BlockHash.GetBytes()) {
			slices.Reverse(run)
			return blocks.ChainTimes(run, blocks.StoredTimes(b))
		}
		run = append(run, b)
		up, ok := h2Built[b.GetHeader().PreviousHash]
		if !ok {
			if stored, err := blocks.LoadBlock(b.GetHeader().Height - 1); err == nil && stored.BlockHash == b.GetHeader().PreviousHash {
				up = stored
			} else {
				slices.Reverse(run)
				return blocks.ChainTimes(run, nil)
			}
		}
		b = up
	}
}

// h2Block is a block on parent, produced by k for delegated account 1, that
// is valid on parent in every respect that needs no state: the difficulty
// the controller derives on parent's branch (h2Times), a winning nonce,
// body and header hashes, RANDAO mix and scheme slots. difficultyDelta skews
// the declared difficulty (the lottery is won at the declared one).
func h2Block(t *testing.T, k *h2Key, parent blocks.Block, difficultyDelta int32) blocks.Block {
	t.Helper()
	return h2BlockWithTxs(t, k, parent, difficultyDelta, []common.Hash{})
}

// h2BlockWithTxs is h2Block listing txs, with the merkle root signed over them.
func h2BlockWithTxs(t *testing.T, k *h2Key, parent blocks.Block, difficultyDelta int32, txs []common.Hash) blocks.Block {
	t.Helper()
	h := parent.GetHeader().Height + 1
	d, err := blocks.NextDifficulty(parent, h2Times(parent))
	if err != nil {
		t.Fatalf("fixture: the difficulty of block %d: %v", h, err)
	}
	d += difficultyDelta
	delegated := common.GetDelegatedAccountAddress(1)
	from := max(h2Stamp(h), parent.GetBlockTimeStamp()+1)
	ts, won := blocks.WinningSecond(parent, delegated, h, from, from+1_000_000, 0, d)
	if !won {
		t.Fatalf("fixture: no winning second for block %d at difficulty %d", h, d)
	}
	enc1, err := oqs.GenerateBytesFromParams(common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), common.IsPaused())
	if err != nil {
		t.Fatal(err)
	}
	enc2, err := oqs.GenerateBytesFromParams(common.SigName2(), common.PubKeyLength2(), common.PrivateKeyLength2(), common.SignatureLength2(), common.IsPaused2())
	if err != nil {
		t.Fatal(err)
	}
	bl := blocks.Block{
		BaseBlock: blocks.BaseBlock{
			BaseHeader: blocks.BaseHeader{
				PreviousHash:     parent.BlockHash,
				Difficulty:       d,
				Height:           h,
				DelegatedAccount: delegated,
				OperatorAccount:  k.op,
				RootMerkleTree:   common.GetHashFromBytes(merkleRoot(txs)),
				Encryption1:      enc1,
				Encryption2:      enc2,
			},
			BlockTimeStamp:  ts,
			Supply:          parent.GetBlockSupply(),
			PriceOracleData: []byte{},
			RandOracleData:  []byte{},
		},
		TransactionsHashes: txs,
	}
	seed := make([]byte, 32)
	seed[0], seed[1] = byte(h), byte(h>>8)
	bl.BaseBlock.RandCommit, bl.BaseBlock.RandMix, bl.BaseBlock.RandOracle = blocks.RandaoFields(parent, h, nil, seed)
	bl.BaseBlock.BaseHeader.SignatureMessage = blocks.NonceMessage(ts, delegated, parent, h)
	sealH2Block(t, k, &bl)
	return bl
}

// sealH2Block recomputes bl's body hash, header signature (by k), header hash
// and block hash, after its body was built or changed.
func sealH2Block(t *testing.T, k *h2Key, bl *blocks.Block) {
	t.Helper()
	body, err := bl.BaseBlock.CalcBodyHash()
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.BaseHeader.BodyHash = body
	digest, err := bl.BaseBlock.BaseHeader.HeaderSigningMessage()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := k.s.Sign(digest)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := common.GetSignatureFromBytes(append([]byte{0}, raw...), k.op)
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.BaseHeader.Signature = sig
	header := bl.GetHeader()
	hh, err := header.CalcHash()
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.BlockHeaderHash = hh
	hash, err := bl.CalcBlockHash()
	if err != nil {
		t.Fatal(err)
	}
	bl.BlockHash = hash
	h2BuiltMutex.Lock()
	h2Built[hash] = *bl
	h2BuiltMutex.Unlock()
}

// h2Branch builds n blocks by k on parent; the first may skew its difficulty.
func h2Branch(t *testing.T, k *h2Key, parent blocks.Block, n int, firstDelta int32) []blocks.Block {
	t.Helper()
	out := make([]blocks.Block, 0, n)
	for i := 0; i < n; i++ {
		d := int32(0)
		if i == 0 {
			d = firstDelta
		}
		bl := h2Block(t, k, parent, d)
		out = append(out, bl)
		parent = bl
	}
	return out
}

func heightsFrom(first int64, n int) []int64 {
	out := make([]int64, n)
	for i := range out {
		out[i] = first + int64(i)
	}
	return out
}

// The fixture itself: a block h2Block builds is valid on its parent.
func TestH2FixtureBlockIsValidOnItsParent(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	bl := h2Block(t, k, chain[58], 0)
	trie, err := blocks.CheckBaseBlock(bl, chain[58], false)
	trie.Destroy()
	if err != nil {
		t.Fatalf("fixture block fails CheckBaseBlock: %v", err)
	}
}

// (a) A longer branch whose first block declares a difficulty other than the
// one that follows from our parent - its lottery "won" only at that declared
// difficulty - must not rewind us, and neither must a block from a key that
// is not an eligible producer.
func TestH2InvalidDifficultyCandidateDoesNotRewind(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	branch := h2Branch(t, k, chain[58], 4, 7) // 59..62, longer than ours
	recordHeaderRequest(requestedPeer, 50, 70)

	OnMessage(requestedPeer, shMessage(heightsFrom(59, 4), branch))

	assertChainIntact(t, 60)
}

func TestH2NonProducerCandidateDoesNotRewind(t *testing.T) {
	var stranger *h2Key
	chain, _ := withH2Chain(t, func() *h2Key {
		stranger = newH2Key(t) // registered, but holds no stake
		return newH2Key(t)
	})
	branch := h2Branch(t, stranger, chain[58], 4, 0)
	recordHeaderRequest(requestedPeer, 50, 70)

	OnMessage(requestedPeer, shMessage(heightsFrom(59, 4), branch))

	assertChainIntact(t, 60)
}

// (b) A branch whose first block is valid and eligible but which is not
// stronger than ours must not rewind us: it reaches only our height and our
// block wins the equal-height order (earlier second).
func TestH2WeakerBranchDoesNotRewind(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	branch := h2Branch(t, k, chain[58], 2, 0) // 59, 60: as long as ours
	junk := unsignedTestBlock(t, 61, branch[1].BlockHash, 1, 0)
	recordHeaderRequest(requestedPeer, 50, 70)

	OnMessage(requestedPeer, shMessage(heightsFrom(59, 3), append(branch, junk)))

	assertChainIntact(t, 60)
}

// (b) The answer to a fork request lies at or below our height by design; it
// alone proves no stronger branch.
func TestH2ForkAnswerWithoutEvidenceDoesNotRewind(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	branch := h2Branch(t, k, chain[58], 2, 0)
	recordForkHeaderRequest(requestedPeer, 57, 60)

	OnMessage(requestedPeer, shMessage(heightsFrom(57, 4), []blocks.Block{chain[57], chain[58], branch[0], branch[1]}))

	assertChainIntact(t, 60)
}

// Fix round 1: the headers above the fork block must come from eligible
// producers too. Here the fork block is valid and eligible, but the blocks
// that make its branch "longer" are signed by a registered key with no stake
// - with Sybil keys over every delegated id anyone could build them.
func TestH2IneligibleSuffixHeadersDoNotRewind(t *testing.T) {
	var stranger *h2Key
	chain, k := withH2Chain(t, func() *h2Key {
		stranger = newH2Key(t)
		return newH2Key(t)
	})
	fork := h2Block(t, k, chain[58], 0)
	b60 := h2Block(t, stranger, fork, 0)
	b61 := h2Block(t, stranger, b60, 0)
	recordHeaderRequest(requestedPeer, 50, 70)

	OnMessage(requestedPeer, shMessage(heightsFrom(59, 3), []blocks.Block{fork, b60, b61}))

	assertChainIntact(t, 60)
}

// withForkDepthCap lowers common.MaxForkRewindDepth for one test.
func withForkDepthCap(t *testing.T, depth int64) {
	t.Helper()
	saved := common.MaxForkRewindDepth
	common.MaxForkRewindDepth = depth
	t.Cleanup(func() { common.MaxForkRewindDepth = saved })
}

// Fix round 1: a fork whose common ancestor lies deeper than
// MaxForkRewindDepth below our tip is not adopted, even from a valid, eligible,
// longer branch.
func TestH2ForkDeeperThanTheCapDoesNotRewind(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	withForkDepthCap(t, 5)
	branch := h2Branch(t, k, chain[49], 12, 0) // 50..61, ancestor 49: 11 below our 60
	recordHeaderRequest(requestedPeer, 40, 70)

	OnMessage(requestedPeer, shMessage(heightsFrom(50, 12), branch))

	assertChainIntact(t, 60)
}

// ... nor is the fork walk followed past the cap.
func TestH2ForkWalkStopsAtTheCap(t *testing.T) {
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	withForkDepthCap(t, 5)
	branch := h2Branch(t, k, chain[49], 12, 0) // 50..61
	recordHeaderRequest(requestedPeer, 50, 70)
	out := withSyncSendChannel(t)

	OnMessage(requestedPeer, shMessage(heightsFrom(59, 3), branch[9:]))

	var from, to int64
	select {
	case sent := <-out:
		_, amsg := message.CheckValidMessage(sent[4:])
		from = common.GetInt64FromByte(amsg.GetTransactionsBytes()[[2]byte{'B', 'H'}][0])
		to = common.GetInt64FromByte(amsg.GetTransactionsBytes()[[2]byte{'E', 'H'}][0])
	default:
		t.Fatal("no fork header request was sent for a fork that may lie within the cap")
	}
	if from < 55 {
		t.Fatalf("fork request starts at %d, below the cap's floor 55", from)
	}
	lastForkHeaderRequestMutex.Lock()
	delete(lastForkHeaderRequest, requestedPeer)
	lastForkHeaderRequestMutex.Unlock()

	OnMessage(requestedPeer, shMessage(heightsFrom(from, int(to-from+1)), branch[from-50:to-49]))

	assertChainIntact(t, 60)
	select {
	case sent := <-out:
		t.Fatalf("the fork walk went on past the cap: %q", sent)
	default:
	}
}
