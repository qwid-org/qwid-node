package blocks

import (
	"reflect"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2C final fix wave, I-1: the end-of-block step through real block
// application. Three signed blocks P-1, P, P+1 go through CheckBaseBlock and
// CheckBlockAndTransferFunds - header signature, state root, RANDAO, the
// supply invariant, the transfers and endOfBlockMaintenance at its
// production call site - with operator A, operator B pending and due at the
// end of P, and a policy of X pending and due at the end of P.

// applyRealBlock is the live path of nonceService for bl on parent: the base
// check (lottery, hashes, body, RANDAO mix, merkle root), the application,
// and the stores that follow a successful one. It returns the block as
// applied and stored (application sets its BlockFee), the next one's parent.
func applyRealBlock(t *testing.T, bl, parent Block) (Block, error) {
	t.Helper()
	tree, err := CheckBaseBlock(bl, parent, true)
	if err != nil {
		return bl, err
	}
	defer tree.Destroy()
	if err := CheckBlockAndTransferFunds(&bl, parent, tree, true); err != nil {
		return bl, err
	}
	h := bl.GetHeader().Height
	if err := bl.StoreBlock(); err != nil {
		t.Fatal(err)
	}
	if err := account.StoreAccounts(h); err != nil {
		t.Fatal(err)
	}
	if err := account.StoreStakingAccounts(h); err != nil {
		t.Fatal(err)
	}
	if err := account.StoreDexAccounts(h); err != nil {
		t.Fatal(err)
	}
	if err := PersistEVMState(h); err != nil {
		t.Fatal(err)
	}
	return bl, nil
}

// realBlock is the block producer k makes at h on parent for delegated
// account 1: its transactions pooled (D0 and the main pool), the merkle root
// over them, the state root of the state we hold (after the parent), the
// supply the invariant demands, the RANDAO fields for (reveal, nextSeed), the
// nonce message and the header signature.
func realBlock(t *testing.T, k stageBKey, h int64, parent Block, reveal, nextSeed []byte, txs ...transactionsDefinition.Transaction) Block {
	t.Helper()
	hashes := pooled(t, txs...)
	raw := make([][]byte, 0, len(hashes))
	for _, x := range hashes {
		raw = append(raw, x.GetBytes())
	}
	tree, err := transactionsPool.BuildMerkleTree(h, raw, transactionsPool.GlobalMerkleTree.DB)
	if err != nil {
		t.Fatal(err)
	}
	root := common.GetHashFromBytes(tree.GetRootHash())
	tree.Destroy()
	stateRoot, err := ComputeStateRoot(parent.GetHeader().Height)
	if err != nil {
		t.Fatal(err)
	}
	// The controller's difficulty and the first second from parent's + 10
	// that wins at it (stage 3E section 4).
	d, err := NextDifficulty(parent, testTimesFor(parent))
	if err != nil {
		t.Fatal(err)
	}
	ts := minedSecond(t, parent, common.GetDelegatedAccountAddress(1), h, parent.GetBlockTimeStamp()+10, d)
	bl := Block{
		BaseBlock: BaseBlock{
			BaseHeader: BaseHeader{
				PreviousHash:     parent.BlockHash,
				Difficulty:       d,
				Height:           h,
				DelegatedAccount: common.GetDelegatedAccountAddress(1),
				OperatorAccount:  k.addr,
				RootMerkleTree:   root,
				Encryption1:      parent.GetHeader().Encryption1,
				Encryption2:      parent.GetHeader().Encryption2,
				StateRoot:        stateRoot,
			},
			BlockTimeStamp:   ts,
			RewardPercentage: 100,
			Supply:           parent.GetBlockSupply() + NoAttestationSettlement(parent).Minted,
			PriceOracle:      parent.BaseBlock.PriceOracle,
			PriceOracleData:  []byte{},
			RandOracleData:   []byte{},
			RandReveal:       reveal,
		},
		TransactionsHashes: hashes,
	}
	bl.BaseBlock.RandCommit, bl.BaseBlock.RandMix, bl.BaseBlock.RandOracle = RandaoFields(parent, h, reveal, nextSeed)
	body, err := bl.BaseBlock.CalcBodyHash()
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.BaseHeader.BodyHash = body
	bl.BaseBlock.BaseHeader.SignatureMessage = NonceMessage(bl.BaseBlock.BlockTimeStamp, bl.GetHeader().DelegatedAccount, parent, h)
	digest, err := bl.BaseBlock.BaseHeader.HeaderSigningMessage()
	if err != nil {
		t.Fatal(err)
	}
	sig, err := k.s.Sign(digest)
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.BaseHeader.Signature, _ = common.GetSignatureFromBytes(append([]byte{0}, sig...), k.addr)
	if bl.BaseBlock.BlockHeaderHash, err = bl.BaseBlock.BaseHeader.CalcHash(); err != nil {
		t.Fatal(err)
	}
	if bl.BlockHash, err = bl.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
	return bl
}

// rewindTo is the state part of the node's rewind (services.
// resetAccountsAndBlocksSyncLocked, which blocks cannot import): the
// snapshots of height, the EVM state at or below it, the blocks, key
// registrations, pending-pool entries, merkle trees and snapshots above it
// removed.
func rewindTo(t *testing.T, height, top int64) {
	t.Helper()
	if err := account.LoadAccounts(height); err != nil {
		t.Fatal(err)
	}
	if err := account.LoadStakingAccounts(height); err != nil {
		t.Fatal(err)
	}
	if err := account.LoadDexAccounts(height); err != nil {
		t.Fatal(err)
	}
	if err := CanRewindEVMState(height); err != nil {
		t.Fatal(err)
	}
	if err := RewindEVMState(height); err != nil {
		t.Fatal(err)
	}
	for i := top; i > height; i-- {
		if err := RemoveBlockFromDB(i); err != nil {
			t.Fatal(err)
		}
		if err := transactionsPool.RemoveMerkleTrieFromDB(i); err != nil {
			t.Fatal(err)
		}
		if err := account.RemoveAccountsFromDB(i); err != nil {
			t.Fatal(err)
		}
		if err := account.RemoveStakingAccountsFromDB(i); err != nil {
			t.Fatal(err)
		}
		if err := account.RemoveDexAccountsFromDB(i); err != nil {
			t.Fatal(err)
		}
	}
	UnregisterPubKeysAboveHeight(height, top)
	transactionsPool.UndoPendingPoolsAbove(height)
	account.SetLastStoredSnapshotHeights(height)
}

func stateRootNow(t *testing.T, h int64) common.Hash {
	t.Helper()
	r, err := ComputeStateRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestEndOfBlockStepThroughRealBlockApplication(t *testing.T) {
	logger.InitLogger()
	opA := registeredStageBKey(t) // opens the test database
	opB := anotherRegisteredKey(t)
	x := anotherRegisteredKey(t)
	savedTree := transactionsPool.GlobalMerkleTree
	transactionsPool.InitPermanentTrie()
	t.Cleanup(func() { transactionsPool.GlobalMerkleTree = savedTree })
	InitStateDB()
	freshMainPool(t)
	withFreshHeldPools(t)

	const p = int64(100_000)
	d, w := common.OperatorChangeDelayBlocks, common.RecoveryCommitMaturityBlocks
	min := common.MinStakingForNode
	recipient := testAddress(0xD7)

	// State as of block P-2: A operates account 1, B out-stakes it with a
	// change recorded at P-D+1 (due at the end of P); X has a policy
	// recorded at P-W+1 (in force from the end of P).
	initTestAccounts()
	initTestStaking()
	setBalance(x.addr, 1_000_000_000_000)
	trader := anotherRegisteredKey(t) // trades on the DEX after P+1 (fix round 1, I2)
	setBalance(trader.addr, 1_000_000_000_000)
	if err := account.Stake(opA.addr.GetBytes(), min, 40, 1, 1, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(40)
	account.ResetOperatorTriggers()
	if err := account.Stake(opB.addr.GetBytes(), 2*min, p-d+1, 2, 1, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(p - d + 1)
	account.ResetOperatorTriggers()
	wantStoredOperators(t, "before P-1", opA.addr, opB.addr, p-d+1)
	const delay = 17280
	if err := account.SetPendingPolicy(x.addr.ByteValue, delay, 0, nil, p-w+1); err != nil {
		t.Fatal(err)
	}

	// The parent P-2: stored, the current schemes in force, its supply the
	// state's (no fee carried).
	staked, rewarded := GetSupplyInStakedAccounts()
	grand := parentAt(t, p-2)
	grand.BaseBlock.Supply = GetSupplyInAccounts() + staked + rewarded
	grand.BaseBlock.BaseHeader.Difficulty = common.MinDifficulty
	grand.BaseBlock.BlockTimeStamp = common.GetCurrentTimeStampInSecond() - 600
	grand.BaseBlock.RandMix = common.GetHashFromBytes([]byte(strings.Repeat("m", 32)))
	grand.BaseBlock.PriceOracleData, grand.BaseBlock.RandOracleData = []byte{}, []byte{}
	var err error
	if grand.BlockHash, err = grand.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
	storeWithAnchors(t, &grand)
	for _, store := range []func(int64) error{account.StoreAccounts, account.StoreStakingAccounts, account.StoreDexAccounts, PersistEVMState} {
		if err := store(p - 2); err != nil {
			t.Fatal(err)
		}
	}

	// P-1: A's, committing to seed 1.
	bPrev, err := applyRealBlock(t, realBlock(t, opA, p-1, grand, nil, seedOf(1)), grand)
	if err != nil {
		t.Fatalf("block P-1 by A refused: %v", err)
	}
	if _, h := account.GetRandCommit(1); h != p-1 {
		t.Fatalf("after P-1 the account's commitment is from %d, want %d", h, p-1)
	}
	rootPrev := stateRootNow(t, p-1)

	// P: A's, revealing seed 1; X's transfer is plain - the policy is not in
	// force for P's transfers.
	plain := signedTx(t, x, recipient, 5_000, p-1, 1)
	sealedP := realBlock(t, opA, p, bPrev, seedOf(1), seedOf(2), plain)
	bP, err := applyRealBlock(t, sealedP, bPrev)
	if err != nil {
		t.Fatalf("block P by A refused: %v", err)
	}
	if got := balanceOf(t, recipient); got != 5_000 {
		t.Fatalf("after P the recipient holds %d, want the plain transfer's 5000", got)
	}
	if transactionsPool.PoolTxEscrow.HasTransaction(plain.Hash.GetBytes()) {
		t.Fatal("P's transfer was held")
	}
	wantStoredOperators(t, "after P", opB.addr, common.Address{}, 0)
	if c, h := account.GetRandCommit(1); h != 0 || c != ([common.HashLength]byte{}) {
		t.Fatalf("after P the account still holds a commitment from %d", h)
	}
	if acc := accountNow(t, x.addr); acc.TransactionDelay != delay || acc.HasPendingPolicy() {
		t.Fatalf("after P: X's delay %d, pending %v; want the policy in force", acc.TransactionDelay, acc.HasPendingPolicy())
	}
	rootP := stateRootNow(t, p)

	// P+1: A's is refused, B's - no reveal - is accepted; X's transfer is
	// held (it pays the hold fee).
	held := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: x.addr, SendingTime: 1, Nonce: 2},
		TxData:  transactionsDefinition.TxData{Recipient: recipient, Amount: 7_000},
		Height:  p, GasPrice: 1, GasUsage: 100000,
	}
	if err := transactionsDefinition.ApplyHoldFee(&held, common.HoldFee(delay)); err != nil {
		t.Fatal(err)
	}
	x.sign(t, &held)
	if _, err := applyRealBlock(t, realBlock(t, opA, p+1, bP, nil, seedOf(3)), bP); err == nil ||
		!strings.Contains(err.Error(), "not an eligible") {
		t.Fatalf("block P+1 by the old operator A: %v, want the producer refused", err)
	}
	if got := stateRootNow(t, p); got != rootP {
		t.Fatal("the refused block changed the state")
	}
	sealedNext := realBlock(t, opB, p+1, bP, nil, seedOf(4), held)
	if _, err := applyRealBlock(t, sealedNext, bP); err != nil {
		t.Fatalf("block P+1 by the new operator B refused: %v", err)
	}
	if got := balanceOf(t, recipient); got != 5_000 {
		t.Fatalf("after P+1 the recipient holds %d: the transfer was not held", got)
	}
	if !transactionsPool.PoolTxEscrow.HasTransaction(held.Hash.GetBytes()) {
		t.Fatal("P+1's transfer is not in the escrow pool")
	}
	rootNext := stateRootNow(t, p+1)

	// Rewind to P-1 and apply P and P+1 again: the same state roots.
	rewindTo(t, p-1, p+1)
	if got := stateRootNow(t, p-1); got != rootPrev {
		t.Fatal("the rewind to P-1 left another state root than block P-1 did")
	}
	if _, err := applyRealBlock(t, sealedP, bPrev); err != nil {
		t.Fatalf("block P re-applied after the rewind refused: %v", err)
	}
	if got := stateRootNow(t, p); got != rootP {
		t.Fatal("block P re-applied gives another state root")
	}
	bNext, err := applyRealBlock(t, sealedNext, bP)
	if err != nil {
		t.Fatalf("block P+1 re-applied after the rewind refused: %v", err)
	}
	if got := stateRootNow(t, p+1); got != rootNext {
		t.Fatal("block P+1 re-applied gives another state root")
	}
	if balanceOf(t, recipient) != 5_000 || !transactionsPool.PoolTxEscrow.HasTransaction(held.Hash.GetBytes()) {
		t.Fatal("after the re-application P+1's transfer is not held")
	}

	// Fix round 1, I2: B's next blocks carry a real DEX trade - a token
	// deploy, a mint call, liquidity, a buy and a sell, each executed - and a
	// rewind to P+1 and their re-application give the same state root, EVM
	// root, pool and balances.
	trade := applyDexTrade(t, opB, trader, bNext, seedOf(4), 5)
	want := trade.outcome(t, trader.addr)
	trade.reapply(t)
	if got := trade.outcome(t, trader.addr); !reflect.DeepEqual(got, want) {
		t.Fatalf("the re-applied DEX trade differs:\n got %+v\nwant %+v", got, want)
	}
}
